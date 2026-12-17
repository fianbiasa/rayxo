package pyapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/accountcmd"
)

// fakeCommands stands in for running programs as the account: it records each
// command and acts like python3 -m venv and pip install would, unless answer
// says otherwise.
type fakeCommands struct {
	t        *testing.T
	commands []accountcmd.Command
	answer   func(cmd accountcmd.Command) (accountcmd.Result, error)
}

func (f *fakeCommands) Run(_ context.Context, cmd accountcmd.Command) (accountcmd.Result, error) {
	f.commands = append(f.commands, cmd)

	if f.answer != nil {
		if result, err := f.answer(cmd); err != nil || result.ExitCode != 0 {
			return result, err
		}
	}

	switch {
	case slices.Equal(cmd.Args[:2], []string{"-m", "venv"}):
		makeVenv(f.t, filepath.Dir(cmd.Args[2]))
	case slices.Equal(cmd.Args[:3], []string{"-m", "pip", "install"}):
		site := filepath.Join(cmd.Dir, VenvDir, "lib", "python3.12", "site-packages")
		for _, pkg := range cmd.Args[3:] {
			if !strings.HasPrefix(pkg, "-") && pkg != requirementsFile && pkg != "off" {
				if err := os.MkdirAll(filepath.Join(site, strings.ReplaceAll(pkg, "-", "_")), 0o755); err != nil {
					f.t.Fatal(err)
				}
			}
		}
	}

	return accountcmd.Result{}, nil
}

func newVenvManager(t *testing.T, kind string) (*Manager, *fakeCommands, App) {
	t.Helper()

	m, _, _ := newManager(t)
	commands := &fakeCommands{t: t}
	m.cfg.Commands = commands

	return m, commands, newApp(t, m, kind)
}

func TestVenvMakesTheVirtualenvAndInstallsThePackages(t *testing.T) {
	m, commands, app := newVenvManager(t, TypeWSGI)

	if err := os.WriteFile(filepath.Join(app.WorkDir, requirementsFile), []byte("flask\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := m.Venv(context.Background(), app); err != nil {
		t.Fatalf("Venv: %v", err)
	}

	if len(commands.commands) != 2 {
		t.Fatalf("ran %d commands, want 2: %+v", len(commands.commands), commands.commands)
	}

	venv := filepath.Join(app.WorkDir, VenvDir)
	create, install := commands.commands[0], commands.commands[1]

	if create.Program != "/usr/bin/python3" || strings.Join(create.Args, " ") != "-m venv "+venv || create.Timeout != createTimeout {
		t.Errorf("create = %s %v (timeout %v)", create.Program, create.Args, create.Timeout)
	}

	wantInstall := "-m pip install --disable-pip-version-check --no-input --progress-bar off --prefer-binary --requirement requirements.txt gunicorn"
	if install.Program != venv+"/bin/python3" || strings.Join(install.Args, " ") != wantInstall || install.Timeout != installTimeout {
		t.Errorf("install = %s %v (timeout %v)", install.Program, install.Args, install.Timeout)
	}

	// Both run as the account, in the app's folder.
	for _, cmd := range commands.commands {
		if cmd.User != "budi" || cmd.UID != app.UID || cmd.GID != app.GID || cmd.Home != app.Home || cmd.Dir != app.WorkDir {
			t.Errorf("command runs as %s (%d:%d) in %s, want budi in the app's folder", cmd.User, cmd.UID, cmd.GID, cmd.Dir)
		}
	}
}

func TestVenvOfAnASGIAppInstallsUvicornsWorker(t *testing.T) {
	m, commands, app := newVenvManager(t, TypeASGI)

	if err := m.Venv(context.Background(), app); err != nil {
		t.Fatalf("Venv: %v", err)
	}

	// No requirements.txt: only the server's own packages.
	args := strings.Join(commands.commands[len(commands.commands)-1].Args, " ")
	if !strings.HasSuffix(args, "--prefer-binary gunicorn uvicorn-worker") || strings.Contains(args, "--requirement") {
		t.Errorf("install args = %s", args)
	}
}

func TestVenvKeepsAnExistingVirtualenv(t *testing.T) {
	m, commands, app := newVenvManager(t, TypeWSGI)
	makeVenv(t, app.WorkDir)

	if err := m.Venv(context.Background(), app); err != nil {
		t.Fatalf("Venv: %v", err)
	}

	if len(commands.commands) != 1 || commands.commands[0].Args[1] != "pip" {
		t.Errorf("an existing virtualenv should only get its packages installed, ran %+v", commands.commands)
	}
}

func TestVenvReportsWhatPipSaid(t *testing.T) {
	m, commands, app := newVenvManager(t, TypeWSGI)
	commands.answer = func(cmd accountcmd.Command) (accountcmd.Result, error) {
		if cmd.Args[1] != "pip" {
			return accountcmd.Result{}, nil
		}

		return accountcmd.Result{
			ExitCode: 1,
			Stderr: []byte("  error: command 'x86_64-linux-gnu-gcc' failed: No such file or directory\n" +
				"\x1b[31m  ERROR: Failed building wheel for mysqlclient\x1b[0m\n\n" +
				"Failed to build mysqlclient\n" +
				"ERROR: Failed to build installable wheels for some pyproject.toml based projects (mysqlclient)\n"),
		}, nil
	}

	err := m.Venv(context.Background(), app)

	var appErr *Error
	if !errors.As(err, &appErr) {
		t.Fatalf("Venv = %v, want an error the account can read", err)
	}

	for _, want := range []string{
		"pip install failed: ERROR: Failed building wheel for mysqlclient Failed to build mysqlclient ERROR: Failed to build installable wheels",
		"this server has no C compiler",
		"PyMySQL instead of mysqlclient",
	} {
		if !strings.Contains(appErr.Message, want) {
			t.Errorf("message %q lacks %q", appErr.Message, want)
		}
	}

	if strings.Contains(appErr.Message, "\x1b") {
		t.Errorf("message keeps colour codes: %q", appErr.Message)
	}
}

func TestVenvReportsAFailureWithoutOutput(t *testing.T) {
	m, commands, app := newVenvManager(t, TypeWSGI)
	commands.answer = func(accountcmd.Command) (accountcmd.Result, error) {
		return accountcmd.Result{ExitCode: 2}, nil
	}

	var appErr *Error
	if err := m.Venv(context.Background(), app); !errors.As(err, &appErr) || appErr.Message != "python3 -m venv failed with exit code 2" {
		t.Fatalf("Venv = %v", err)
	}
}

func TestVenvReportsATimeout(t *testing.T) {
	m, commands, app := newVenvManager(t, TypeWSGI)
	makeVenv(t, app.WorkDir)
	commands.answer = func(accountcmd.Command) (accountcmd.Result, error) {
		return accountcmd.Result{}, accountcmd.ErrTimeout
	}

	var appErr *Error
	if err := m.Venv(context.Background(), app); !errors.As(err, &appErr) || appErr.Message != "pip install took too long and was stopped" {
		t.Fatalf("Venv = %v", err)
	}
}

func TestVenvKeepsOtherFailuresFromTheAccount(t *testing.T) {
	m, commands, app := newVenvManager(t, TypeWSGI)
	commands.answer = func(accountcmd.Command) (accountcmd.Result, error) {
		return accountcmd.Result{}, errors.New("systemd-run: connection refused")
	}

	err := m.Venv(context.Background(), app)

	var appErr *Error
	if err == nil || errors.As(err, &appErr) {
		t.Fatalf("Venv = %v, want an error that is not shown to the account", err)
	}
}

func TestVenvNeedsTheFolder(t *testing.T) {
	m, commands, app := newVenvManager(t, TypeWSGI)
	app.WorkDir = filepath.Join(app.Home, "domains", "missing.example", "public_html")

	var appErr *Error
	if err := m.Venv(context.Background(), app); !errors.As(err, &appErr) || appErr.Message != "the folder domains/missing.example/public_html does not exist" {
		t.Fatalf("Venv = %v", err)
	}

	if len(commands.commands) != 0 {
		t.Errorf("nothing should run without the folder, ran %+v", commands.commands)
	}
}

func TestVenvRefusesAFileInTheVirtualenvsPlace(t *testing.T) {
	m, commands, app := newVenvManager(t, TypeWSGI)

	if err := os.WriteFile(filepath.Join(app.WorkDir, VenvDir), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	var appErr *Error
	if err := m.Venv(context.Background(), app); !errors.As(err, &appErr) || !strings.Contains(appErr.Message, "/.venv is not a folder") {
		t.Fatalf("Venv = %v", err)
	}

	if len(commands.commands) != 0 {
		t.Errorf("nothing should run, ran %+v", commands.commands)
	}
}
