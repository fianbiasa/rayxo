package pyapp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"rayxo/agent/internal/accountcmd"
	"rayxo/agent/internal/appstate"
)

const (
	// requirementsFile lists the account's packages, in the app's folder.
	requirementsFile = "requirements.txt"
	// createTimeout bounds making the virtualenv.
	createTimeout = 5 * time.Minute
	// installTimeout bounds installing the packages: a long requirements.txt
	// can take a while on a slow mirror.
	installTimeout = 20 * time.Minute
)

var (
	// ansiPattern matches the colour codes pip writes around its errors.
	ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	// buildFailure is pip's word for a package it had to build from source
	// and could not: the server has no C compiler (the installer leaves out
	// build-essential).
	buildFailure = regexp.MustCompile(`(?i)failed (to build|building wheel)`)
)

// Venv makes the app's virtualenv (.venv in its folder) when it has none yet
// and installs into it the packages of the folder's requirements.txt, when
// there is one, with gunicorn (and uvicorn's worker for an ASGI app). Both run
// as the account, in its slice: pip runs packages' own build steps, which must
// never run as root. Running it again installs only what is missing, such as a
// package the account added to requirements.txt; it upgrades nothing that is
// already there.
func (m *Manager) Venv(ctx context.Context, app App) error {
	if m.cfg.Commands == nil {
		return errors.New("pyapp: no way to run programs as the account")
	}

	folder := strings.TrimPrefix(strings.TrimPrefix(app.WorkDir, app.Home), "/")
	if !isRealDir(app.Home, app.WorkDir) {
		return errorf("the folder %s does not exist", folder)
	}

	venv := venvPath(app)

	if info, err := os.Lstat(venv); err == nil && !info.IsDir() {
		return errorf("%s/%s is not a folder; remove it first", folder, VenvDir)
	}

	if !exists(filepath.Join(venv, "pyvenv.cfg")) || !exists(filepath.Join(venv, "bin", "python3")) {
		if err := m.asAccount(ctx, app, "python3 -m venv", createTimeout, m.cfg.Python, "-m", "venv", venv); err != nil {
			return err
		}
	}

	args := []string{
		"-m", "pip", "install",
		"--disable-pip-version-check", "--no-input", "--progress-bar", "off", "--prefer-binary",
	}

	if exists(filepath.Join(app.WorkDir, requirementsFile)) {
		args = append(args, "--requirement", requirementsFile)
	}

	args = append(args, serverPackages[app.Type]...)

	if err := m.asAccount(ctx, app, "pip install", installTimeout, filepath.Join(venv, "bin", "python3"), args...); err != nil {
		return err
	}

	return m.checkVenv(app)
}

// asAccount runs program as the app's account in its folder and turns a
// failure into a message the account can act on.
func (m *Manager) asAccount(ctx context.Context, app App, name string, timeout time.Duration, program string, args ...string) error {
	result, err := m.cfg.Commands.Run(ctx, accountcmd.Command{
		User:    app.User,
		UID:     app.UID,
		GID:     app.GID,
		Home:    app.Home,
		Dir:     app.WorkDir,
		Program: program,
		Args:    args,
		Timeout: timeout,
	})
	if errors.Is(err, accountcmd.ErrTimeout) {
		return errorf("%s took too long and was stopped", name)
	}

	if err != nil {
		return fmt.Errorf("%s as %s: %w", name, app.User, err)
	}

	if result.ExitCode != 0 {
		return commandFailure(name, result)
	}

	return nil
}

// commandFailure is the error of a program that exited with an error: its
// last meaningful lines, and a hint when pip could not build a package from
// source.
func commandFailure(name string, result accountcmd.Result) *Error {
	output := ansiPattern.ReplaceAllString(string(result.Stderr)+"\n"+string(result.Stdout), "")

	lines := strings.Split(output, "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.TrimSpace(line) == "" })

	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}

	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
	}

	message := appstate.Clean(strings.Join(lines, " "))

	var err *Error
	if message == "" {
		err = errorf("%s failed with exit code %d", name, result.ExitCode)
	} else {
		err = errorf("%s failed: %s", name, message)
	}

	if buildFailure.MatchString(output) {
		err.Message += " (this server has no C compiler, so pip can only install packages that come ready-built; " +
			"choose a pure-Python one, such as PyMySQL instead of mysqlclient)"
	}

	return err
}
