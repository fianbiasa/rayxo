package apps

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/accountcmd"
	"rayxo/agent/internal/files"
	"rayxo/agent/internal/validate"
)

type reply struct {
	stdout string
	stderr string
	code   int
}

// fakeCommands plays Composer and artisan; a run is matched on its first
// argument after the script, such as "create-project" or "migrate".
type fakeCommands struct {
	runs    []accountcmd.Command
	replies map[string]reply
}

func (f *fakeCommands) Run(_ context.Context, cmd accountcmd.Command) (accountcmd.Result, error) {
	f.runs = append(f.runs, cmd)
	r := f.replies[cmd.Args[1]]

	return accountcmd.Result{Stdout: []byte(r.stdout), Stderr: []byte(r.stderr), ExitCode: r.code}, nil
}

func (f *fakeCommands) run(word string) (accountcmd.Command, bool) {
	for _, cmd := range f.runs {
		if cmd.Args[1] == word {
			return cmd, true
		}
	}

	return accountcmd.Command{}, false
}

// fakeFiles plays the files helper over an in-memory home.
type fakeFiles struct {
	listings map[string][]files.Entry
	contents map[string]string
	written  map[string]string
	removed  []string
}

func (f *fakeFiles) Run(_ context.Context, account files.Account, op string, params any, _ *os.File, result any) error {
	if account.Home != "/home/budi" || account.UID != 1001 {
		return errors.New("the files helper must run as the app's account")
	}

	switch op {
	case files.OpList:
		path := params.(files.PathParams).Path

		entries, ok := f.listings[path]
		if !ok {
			return &files.Error{Reason: files.ReasonNotFound, Message: path + " does not exist"}
		}

		return fill(result, files.Listing{Path: path, Entries: entries})
	case files.OpRead:
		path := params.(files.PathParams).Path

		return fill(result, files.Content{Content: f.contents[path], Version: "v1"})
	case files.OpWrite:
		write := params.(files.WriteParams)
		if write.Version != "v1" {
			return errors.New("wrote without the version read")
		}

		f.written[write.Path] = write.Content

		return fill(result, files.Content{})
	case files.OpRemove:
		f.removed = append(f.removed, params.(files.PathsParams).Paths...)

		return fill(result, files.Outcome{Done: params.(files.PathsParams).Paths, Failed: []files.Failure{}})
	}

	return errors.New("unexpected op " + op)
}

func fill(result any, value any) error {
	if result == nil {
		return nil
	}

	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, result)
}

// laravelEnv is the .env a new Laravel app starts with.
const laravelEnv = `APP_NAME=Laravel
APP_ENV=local
APP_KEY=base64:abc
APP_DEBUG=true
APP_URL=http://localhost

DB_CONNECTION=sqlite
# DB_HOST=127.0.0.1
# DB_PORT=3306
# DB_DATABASE=laravel
# DB_USERNAME=root
# DB_PASSWORD=
`

var budi = Account{User: "budi", UID: 1001, GID: 1001, Home: "/home/budi"}

func newFixture() (*fakeCommands, *fakeFiles, *Manager) {
	commands := &fakeCommands{replies: map[string]reply{
		"--version": {stdout: "Laravel Framework 13.2.0\n"},
	}}
	fs := &fakeFiles{
		listings: map[string][]files.Entry{"domains/example.com": {{Name: "public_html", Type: files.TypeDirectory}}},
		contents: map[string]string{"domains/example.com/laravel/.env": laravelEnv},
		written:  map[string]string{},
	}

	manager := New(Config{Commands: commands, Files: fs, PHPInstalled: func(string) bool { return true }})

	return commands, fs, manager
}

func installOptions() InstallOptions {
	return InstallOptions{
		Recipe:           RecipeLaravel,
		Folder:           "domains/example.com/laravel",
		PHPVersion:       "8.4",
		URL:              "https://example.com/",
		Database:         "budi_app1",
		DatabaseUser:     "budi_app1",
		DatabasePassword: "appSecret0123456789",
	}
}

func TestInstallMakesLaravelAsTheAccountAndSetsItUpForTheWeb(t *testing.T) {
	commands, fs, manager := newFixture()

	installed, err := manager.Install(context.Background(), budi, installOptions())
	if err != nil {
		t.Fatal(err)
	}

	if installed.Version != "13.2.0" {
		t.Fatalf("installed = %+v", installed)
	}

	create, ok := commands.run("create-project")
	if !ok || create.Program != "/usr/bin/php8.4" || create.Args[0] != "/usr/local/bin/composer" ||
		create.User != "budi" || create.UID != 1001 || create.Dir != "/home/budi/domains/example.com" ||
		!slices.Contains(create.Args, "laravel/laravel") || create.Args[len(create.Args)-1] != "/home/budi/domains/example.com/laravel" ||
		!slices.Contains(create.Args, "--no-dev") {
		t.Fatalf("create-project ran as %+v", create)
	}

	migrate, ok := commands.run("migrate")
	if !ok || migrate.Args[0] != "/home/budi/domains/example.com/laravel/artisan" || migrate.Dir != "/home/budi/domains/example.com/laravel" || !slices.Contains(migrate.Args, "--force") {
		t.Fatalf("migrate ran as %+v", migrate)
	}

	env := fs.written["domains/example.com/laravel/.env"]
	for _, want := range []string{
		"APP_ENV=production\n", "APP_DEBUG=false\n", "APP_URL=https://example.com\n",
		"DB_CONNECTION=mysql\n", "DB_HOST=localhost\n", "DB_DATABASE=budi_app1\n",
		"DB_USERNAME=budi_app1\n", "DB_PASSWORD=appSecret0123456789\n", "DB_SOCKET=/run/mysqld/mysqld.sock\n",
		"APP_KEY=base64:abc\n",
	} {
		if !strings.Contains(env, want) {
			t.Errorf(".env lacks %q:\n%s", want, env)
		}
	}

	if strings.Contains(env, "# DB_HOST") || strings.Count(env, "DB_PASSWORD=") != 1 {
		t.Errorf("the commented-out settings were not replaced:\n%s", env)
	}

	for _, run := range commands.runs {
		if strings.Contains(strings.Join(run.Args, " "), "appSecret") {
			t.Fatalf("the database password went into the arguments: %v", run.Args)
		}
	}

	if len(fs.removed) != 0 {
		t.Fatalf("removed %v after a good install", fs.removed)
	}
}

func TestInstallKeepsSQLiteWithoutADatabase(t *testing.T) {
	commands, fs, manager := newFixture()

	opts := installOptions()
	opts.Database, opts.DatabaseUser, opts.DatabasePassword = "", "", ""

	if _, err := manager.Install(context.Background(), budi, opts); err != nil {
		t.Fatal(err)
	}

	if _, ran := commands.run("migrate"); ran {
		t.Fatal("migrated without a database of its own")
	}

	if env := fs.written["domains/example.com/laravel/.env"]; !strings.Contains(env, "DB_CONNECTION=sqlite") || !strings.Contains(env, "APP_ENV=production") {
		t.Fatalf(".env = %s", env)
	}
}

func TestInstallRefusesAFolderThatIsNotEmpty(t *testing.T) {
	commands, fs, manager := newFixture()
	fs.listings["domains/example.com/laravel"] = []files.Entry{{Name: "notes.txt", Type: files.TypeFile}}

	_, err := manager.Install(context.Background(), budi, installOptions())

	var app *Error
	if !errors.As(err, &app) || !strings.Contains(app.Message, "not empty") {
		t.Fatalf("err = %v", err)
	}

	if len(commands.runs) != 0 || len(fs.removed) != 0 {
		t.Fatal("touched a folder that is not empty")
	}
}

func TestInstallNeedsTheDomainsFolder(t *testing.T) {
	_, fs, manager := newFixture()
	delete(fs.listings, "domains/example.com")

	_, err := manager.Install(context.Background(), budi, installOptions())

	var app *Error
	if !errors.As(err, &app) || !strings.Contains(app.Message, "domains/example.com") {
		t.Fatalf("err = %v", err)
	}
}

func TestInstallRemovesTheFolderWhenAStepFails(t *testing.T) {
	commands, fs, manager := newFixture()
	commands.replies["create-project"] = reply{stderr: "Loading composer repositories\n\n  Your requirements could not be resolved to an installable set of packages.\n", code: 2}

	_, err := manager.Install(context.Background(), budi, installOptions())

	var app *Error
	if !errors.As(err, &app) || !strings.Contains(app.Message, "could not be resolved") {
		t.Fatalf("err = %v", err)
	}

	if !slices.Equal(fs.removed, []string{"domains/example.com/laravel"}) {
		t.Fatalf("removed = %v", fs.removed)
	}
}

func TestInstallNeedsANewEnoughPHP(t *testing.T) {
	commands, _, manager := newFixture()

	opts := installOptions()
	opts.PHPVersion = "8.2"

	_, err := manager.Install(context.Background(), budi, opts)

	var app *Error
	if !errors.As(err, &app) || !strings.Contains(app.Message, "8.3") || len(commands.runs) != 0 {
		t.Fatalf("err = %v", err)
	}

	manager.cfg.PHPInstalled = func(string) bool { return false }

	if _, err := manager.Install(context.Background(), budi, installOptions()); !errors.As(err, &app) || !strings.Contains(app.Message, "not installed") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunsOn(t *testing.T) {
	for version, want := range map[string]bool{"8.3": true, "8.4": true, "8.10": true, "9.0": true, "8.2": false, "7.4": false} {
		if got := RunsOn(RecipeLaravel, version); got != want {
			t.Errorf("RunsOn(laravel, %s) = %v", version, got)
		}
	}

	if RunsOn("drupal", "8.4") {
		t.Error("an unknown recipe runs")
	}
}

func TestValidFolder(t *testing.T) {
	good := []string{"domains/example.com/laravel", "domains/sub.example.com/app-1"}
	bad := []string{
		"domains/example.com/public_html", "domains/example.com", "domains/example.com/a/b",
		"home/example.com/app", "domains/../app", "domains/example.com/.env", "domains/example.com/App",
	}

	for _, folder := range good {
		if !ValidFolder(folder, validate.Domain) {
			t.Errorf("%s refused", folder)
		}
	}

	for _, folder := range bad {
		if ValidFolder(folder, validate.Domain) {
			t.Errorf("%s accepted", folder)
		}
	}
}

func TestSetEnvAddsWhatIsMissing(t *testing.T) {
	got := setEnv("APP_NAME=Laravel", [][2]string{{"APP_ENV", "production"}, {"APP_NAME", "Toko"}})

	if got != "APP_NAME=Toko\nAPP_ENV=production\n" {
		t.Fatalf("got %q", got)
	}
}
