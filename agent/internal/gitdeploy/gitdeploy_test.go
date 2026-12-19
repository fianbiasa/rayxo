package gitdeploy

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
)

const defaultPage = `<!doctype html><html><body><h1>example.com is ready</h1><p>This website is set up and working.</p></body></html>`

// fakeCommands records the programs a manager runs as the account and
// answers each with reply.
type fakeCommands struct {
	runs  []accountcmd.Command
	reply func(cmd accountcmd.Command) (accountcmd.Result, error)
}

func (f *fakeCommands) Run(_ context.Context, cmd accountcmd.Command) (accountcmd.Result, error) {
	f.runs = append(f.runs, cmd)

	if f.reply == nil {
		return accountcmd.Result{}, nil
	}

	return f.reply(cmd)
}

// gitArgs are the arguments of each git run, without the protocol options
// every run starts with.
func (f *fakeCommands) gitArgs() []string {
	var runs []string

	for _, run := range f.runs {
		if run.Program == gitProgram {
			runs = append(runs, strings.Join(run.Args[len(gitConfig):], " "))
		}
	}

	return runs
}

// fakeFiles is a home of folders and files, changed as the files helper
// would change it.
type fakeFiles struct {
	dirs    map[string]bool
	content map[string]string
	ops     []string
}

func newFakeFiles() *fakeFiles {
	return &fakeFiles{dirs: map[string]bool{"domains": true, "domains/example.com": true}, content: map[string]string{}}
}

func (f *fakeFiles) Run(_ context.Context, account files.Account, op string, params any, _ *os.File, result any) error {
	if account.Home != "/home/budi" || account.UID != 1001 {
		return errors.New("wrong account")
	}

	f.ops = append(f.ops, op)

	switch p := params.(type) {
	case files.PathParams:
		switch op {
		case files.OpList:
			if !f.dirs[p.Path] {
				return &files.Error{Reason: files.ReasonNotFound, Message: "not found"}
			}

			listing := files.Listing{Path: p.Path}

			for dir := range f.dirs {
				if parent, name, ok := cut(dir); ok && parent == p.Path {
					listing.Entries = append(listing.Entries, files.Entry{Name: name, Type: files.TypeDirectory})
				}
			}

			for file := range f.content {
				if parent, name, ok := cut(file); ok && parent == p.Path {
					listing.Entries = append(listing.Entries, files.Entry{Name: name, Type: files.TypeFile, Size: int64(len(f.content[file]))})
				}
			}

			return assign(result, listing)
		case files.OpMkdir:
			if f.dirs[p.Path] {
				return &files.Error{Reason: files.ReasonExists, Message: "exists"}
			}

			f.dirs[p.Path] = true

			return nil
		case files.OpRead:
			content, ok := f.content[p.Path]
			if !ok {
				return &files.Error{Reason: files.ReasonNotFound, Message: "not found"}
			}

			return assign(result, files.Content{Content: content, Size: int64(len(content))})
		}
	case files.PathsParams:
		if op == files.OpRemove {
			for _, removed := range p.Paths {
				delete(f.content, removed)
			}

			return assign(result, files.Outcome{Done: p.Paths})
		}
	}

	return errors.New("unexpected operation " + op)
}

func cut(p string) (parent, name string, ok bool) {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return "", "", false
	}

	return p[:i], p[i+1:], true
}

func assign(result, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, result)
}

func testRepo() Repository {
	return Repository{
		Account: Account{User: "budi", UID: 1001, GID: 1001, Home: "/home/budi"},
		Key:     "a1b2c3d4e5f6",
		URL:     "https://github.com/budi/site.git",
		Branch:  "main",
		Folder:  "domains/example.com/public_html",
	}
}

// gitReply answers git as a working server does: log prints a commit.
func gitReply(cmd accountcmd.Command) (accountcmd.Result, error) {
	if cmd.Program == gitProgram && slices.Contains(cmd.Args, "log") {
		return accountcmd.Result{Stdout: []byte("0123456789abcdef0123456789abcdef01234567\nAdd the home page\n")}, nil
	}

	return accountcmd.Result{}, nil
}

func newManager(commands *fakeCommands, home *fakeFiles) *Manager {
	return New(Config{Commands: commands, Files: home, Hostname: func() (string, error) { return "host.example.com", nil }})
}

func TestValidURL(t *testing.T) {
	valid := []string{
		"https://github.com/budi/site.git",
		"https://gitlab.example.com:8443/group/sub/site",
		"https://203.0.113.10/budi/site.git",
		"git@github.com:budi/site.git",
		"git@gitlab.com:group/sub/site.git",
		"deploy@git.example.com:~/repos/site.git",
		"ssh://git@git.example.com:2222/budi/site.git",
		"ssh://git.example.com/srv/git/site.git",
	}

	for _, u := range valid {
		if err := ValidURL(u); err != nil {
			t.Errorf("ValidURL(%q) = %v, want nil", u, err)
		}
	}

	invalid := []string{
		"",
		"-uhttps://github.com/budi/site.git",
		"--upload-pack=touch /tmp/x",
		"file:///etc/passwd",
		"/home/other/repo.git",
		"../other",
		"ext::sh -c touch% /tmp/pwned",
		"ext::sh",
		"http://github.com/budi/site.git",
		"git://github.com/budi/site.git",
		"https://budi:token@github.com/budi/site.git",
		"https://token@github.com/budi/site.git",
		"ssh://git:secret@github.com/budi/site.git",
		"https://github.com",
		"https://github.com/",
		"https://github.com/budi/site.git?ref=main",
		"https://github.com/budi/site.git#main",
		"https://git hub.com/budi/site.git",
		"https://github.com/budi/site .git",
		"https://-github.com/budi/site.git",
		"https://github.com:0/budi/site.git",
		"https://github.com:99999/budi/site.git",
		"https://github.com:/budi/site.git",
		"https://[::1]/budi/site.git",
		"github.com:budi/site.git",
		"git@github.com:-oProxyCommand=touch",
		"git@github.com:",
		"git@github.com:/",
		"git@-oProxyCommand=x:budi/site.git",
		"git@github.com/budi:site.git",
		"git@github.com:budi/site.git\n--upload-pack=x",
		"https://github.com/budi/\"site\".git",
		strings.Repeat("a", 495) + "@h:x",
	}

	for _, u := range invalid {
		if err := ValidURL(u); err == nil {
			t.Errorf("ValidURL(%q) = nil, want an error", u)
		}
	}
}

func TestUsesSSH(t *testing.T) {
	for u, want := range map[string]bool{
		"https://github.com/budi/site.git":      false,
		"HTTPS://github.com/budi/site.git":      false,
		"git@github.com:budi/site.git":          true,
		"ssh://git@github.com/budi/site.git":    true,
		"SSH://git@github.com:22/budi/site.git": true,
	} {
		if got := UsesSSH(u); got != want {
			t.Errorf("UsesSSH(%q) = %v, want %v", u, got, want)
		}
	}
}

func TestValidBranch(t *testing.T) {
	for _, branch := range []string{"main", "master", "release/1.2", "feature/new-home_page", "v2.x"} {
		if err := ValidBranch(branch); err != nil {
			t.Errorf("ValidBranch(%q) = %v, want nil", branch, err)
		}
	}

	for _, branch := range []string{
		"", "HEAD", "-main", "--upload-pack=x", "/main", "main/", ".hidden", "main.", "main.lock", "a/b.lock/c",
		"a..b", "a//b", "a/.b", "has space", "a~1", "a^", "a:b", "a?b", "a*b", "a[b", "a\\b", "a@{1}", strings.Repeat("b", 101),
	} {
		if err := ValidBranch(branch); err == nil {
			t.Errorf("ValidBranch(%q) = nil, want an error", branch)
		}
	}
}

func TestValidKeyCommandAndFolder(t *testing.T) {
	if ValidKey("a1b2c3d4e5f6") != nil || ValidKey("short") == nil || ValidKey("../../etc/x") == nil || ValidKey("ABCDEFGH12") == nil {
		t.Error("ValidKey accepts or refuses the wrong names")
	}

	if ValidCommand("composer install --no-dev\nphp artisan migrate --force") != nil {
		t.Error("ValidCommand refuses a command of two lines")
	}

	if ValidCommand(strings.Repeat("x", MaxCommand+1)) == nil || ValidCommand("echo \x00") == nil || ValidCommand("\xff") == nil {
		t.Error("ValidCommand accepts a command that is too long, holds a NUL byte or is not text")
	}

	if ValidFolder("domains/example.com/app") != nil {
		t.Error("ValidFolder refuses a folder inside domains/")
	}

	for _, folder := range []string{"", "domains", ".ssh", "mail", "domains/../.ssh", "domains/example.com/.git", "tmp/x", "/home/budi/domains/x"} {
		if ValidFolder(folder) == nil {
			t.Errorf("ValidFolder(%q) = nil, want an error", folder)
		}
	}
}

func TestDeployMakesAMissingFolderARepository(t *testing.T) {
	commands := &fakeCommands{reply: gitReply}
	home := newFakeFiles()
	repo := testRepo()
	repo.Folder = "domains/example.com/app/current"

	result, err := newManager(commands, home).Deploy(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}

	if !home.dirs["domains/example.com/app"] || !home.dirs["domains/example.com/app/current"] {
		t.Errorf("folders = %v, want the missing ones made", home.dirs)
	}

	want := []string{
		"init --quiet --initial-branch=main",
		"remote add -- origin https://github.com/budi/site.git",
		"fetch --prune --no-tags --quiet origin +refs/heads/main:refs/remotes/origin/main",
		"checkout --quiet --force -B main refs/remotes/origin/main",
		"log -1 --format=%H%n%s",
	}

	if got := commands.gitArgs(); !slices.Equal(got, want) {
		t.Errorf("git runs =\n%q\nwant\n%q", got, want)
	}

	if result.Commit != "0123456789abcdef0123456789abcdef01234567" || result.Subject != "Add the home page" {
		t.Errorf("result = %+v", result)
	}

	if !strings.Contains(result.Log, "HEAD is now at 0123456789ab Add the home page") {
		t.Errorf("log = %q, want the commit", result.Log)
	}
}

func TestEveryGitRunIsTheAccountsOwnAndGuarded(t *testing.T) {
	commands := &fakeCommands{reply: gitReply}

	if _, err := newManager(commands, newFakeFiles()).Deploy(context.Background(), testRepo()); err != nil {
		t.Fatal(err)
	}

	for _, run := range commands.runs {
		if run.User != "budi" || run.UID != 1001 || run.GID != 1001 || run.Home != "/home/budi" || run.Dir != "/home/budi/domains/example.com/public_html" {
			t.Errorf("run %v is not the account's own in the repository's folder", run)
		}

		if !slices.Equal(run.Args[:len(gitConfig)], gitConfig) {
			t.Errorf("run %v does not start with the protocol guards", run.Args)
		}

		wantSSH := "GIT_SSH_COMMAND=/usr/bin/ssh -F /dev/null -i /home/budi/.ssh/rayxo-deploy-a1b2c3d4e5f6 -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes" +
			" -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=/home/budi/.ssh/rayxo-deploy-a1b2c3d4e5f6.known_hosts -o ConnectTimeout=30"

		if !slices.Equal(run.Env, []string{"GIT_TERMINAL_PROMPT=0", wantSSH}) {
			t.Errorf("env = %q", run.Env)
		}

		if run.Timeout <= 0 {
			t.Errorf("run %v has no timeout", run.Args)
		}
	}
}

func TestDeployToAFolderWithTheDefaultPageRemovesItWhenTheBranchHasNone(t *testing.T) {
	home := newFakeFiles()
	home.dirs["domains/example.com/public_html"] = true
	home.dirs["domains/example.com/public_html/.well-known"] = true
	home.dirs["domains/example.com/public_html/cgi-bin"] = true
	home.content["domains/example.com/public_html/index.html"] = defaultPage

	commands := &fakeCommands{reply: gitReply}

	if _, err := newManager(commands, home).Deploy(context.Background(), testRepo()); err != nil {
		t.Fatal(err)
	}

	if _, ok := home.content["domains/example.com/public_html/index.html"]; ok {
		t.Error("the default index.html is still there")
	}

	if got := commands.gitArgs(); got[0] != "init --quiet --initial-branch=main" {
		t.Errorf("first git run = %q, want init", got[0])
	}
}

func TestDeployKeepsAnIndexTheBranchBrought(t *testing.T) {
	home := newFakeFiles()
	home.dirs["domains/example.com/public_html"] = true
	home.content["domains/example.com/public_html/index.html"] = defaultPage

	commands := &fakeCommands{reply: func(cmd accountcmd.Command) (accountcmd.Result, error) {
		// The checkout writes the branch's own index.html over the default
		// page.
		if slices.Contains(cmd.Args, "checkout") {
			home.content["domains/example.com/public_html/index.html"] = "<h1>Budi's site</h1>"
		}

		return gitReply(cmd)
	}}

	if _, err := newManager(commands, home).Deploy(context.Background(), testRepo()); err != nil {
		t.Fatal(err)
	}

	if home.content["domains/example.com/public_html/index.html"] != "<h1>Budi's site</h1>" {
		t.Error("the branch's index.html was removed")
	}
}

func TestDeployRefusesAFolderWithOtherFiles(t *testing.T) {
	home := newFakeFiles()
	home.dirs["domains/example.com/public_html"] = true
	home.content["domains/example.com/public_html/index.php"] = "<?php echo 'mine';"
	home.content["domains/example.com/public_html/index.html"] = "<h1>my own page</h1>"

	commands := &fakeCommands{reply: gitReply}

	_, err := newManager(commands, home).Deploy(context.Background(), testRepo())

	var failure *Error
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "is not empty") || !strings.Contains(failure.Message, "index.php") || !strings.Contains(failure.Message, "index.html") {
		t.Fatalf("err = %v, want the folder refused for its files", err)
	}

	if len(commands.runs) != 0 {
		t.Errorf("git ran %d times on a folder it must not touch", len(commands.runs))
	}
}

func TestDeployUpdatesARepositoryThatIsThere(t *testing.T) {
	home := newFakeFiles()
	home.dirs["domains/example.com/public_html"] = true
	home.dirs["domains/example.com/public_html/.git"] = true
	home.content["domains/example.com/public_html/index.php"] = "<?php echo 'deployed';"

	commands := &fakeCommands{reply: gitReply}

	if _, err := newManager(commands, home).Deploy(context.Background(), testRepo()); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"remote set-url -- origin https://github.com/budi/site.git",
		"fetch --prune --no-tags --quiet origin +refs/heads/main:refs/remotes/origin/main",
		"checkout --quiet --force -B main refs/remotes/origin/main",
		"log -1 --format=%H%n%s",
	}

	if got := commands.gitArgs(); !slices.Equal(got, want) {
		t.Errorf("git runs =\n%q\nwant\n%q", got, want)
	}
}

func TestDeployAddsTheOriginARepositoryLacks(t *testing.T) {
	home := newFakeFiles()
	home.dirs["domains/example.com/public_html"] = true
	home.dirs["domains/example.com/public_html/.git"] = true

	commands := &fakeCommands{reply: func(cmd accountcmd.Command) (accountcmd.Result, error) {
		if slices.Contains(cmd.Args, "set-url") {
			return accountcmd.Result{ExitCode: 2, Stderr: []byte("error: No such remote 'origin'\n")}, nil
		}

		return gitReply(cmd)
	}}

	if _, err := newManager(commands, home).Deploy(context.Background(), testRepo()); err != nil {
		t.Fatal(err)
	}

	if got := commands.gitArgs(); got[1] != "remote add -- origin https://github.com/budi/site.git" {
		t.Errorf("git runs = %q, want the origin added", got)
	}
}

func TestDeployExplainsWhatTheAccountCanFix(t *testing.T) {
	cases := []struct {
		name   string
		url    string
		stderr string
		want   string
	}{
		{"missing branch", "https://github.com/budi/site.git", "fatal: couldn't find remote ref refs/heads/main", "the branch main does not exist"},
		{"key not added", "git@github.com:budi/site.git", "git@github.com: Permission denied (publickey).\nfatal: Could not read from remote repository.", "add it to the repository as a deploy key"},
		{"private over https", "https://github.com/budi/site.git", "fatal: could not read Username for 'https://github.com': terminal prompts disabled", "use its SSH address with a deploy key"},
		{"no such repository", "https://github.com/budi/site.git", "remote: Repository not found.\nfatal: repository 'https://github.com/budi/site.git/' not found", "does not exist or is private"},
		{"host key changed", "git@github.com:budi/site.git", "@@@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @@@\nHost key verification failed.", "make a new deploy key"},
		{"unknown host", "https://git.example.invalid/budi/site.git", "fatal: unable to access 'https://git.example.invalid/budi/site.git/': Could not resolve host: git.example.invalid", "could not be found"},
		{"anything else", "https://github.com/budi/site.git", "error: RPC failed; curl 92\nfatal: early EOF", "fetching the branch failed: error: RPC failed; curl 92 fatal: early EOF"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			commands := &fakeCommands{reply: func(cmd accountcmd.Command) (accountcmd.Result, error) {
				if slices.Contains(cmd.Args, "fetch") {
					return accountcmd.Result{ExitCode: 128, Stderr: []byte(tc.stderr)}, nil
				}

				return gitReply(cmd)
			}}

			repo := testRepo()
			repo.URL = tc.url

			_, err := newManager(commands, newFakeFiles()).Deploy(context.Background(), repo)

			var failure *Error
			if !errors.As(err, &failure) || !strings.Contains(failure.Message, tc.want) {
				t.Fatalf("err = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

func TestDeployReportsAStepThatTookTooLong(t *testing.T) {
	commands := &fakeCommands{reply: func(cmd accountcmd.Command) (accountcmd.Result, error) {
		if slices.Contains(cmd.Args, "fetch") {
			return accountcmd.Result{}, accountcmd.ErrTimeout
		}

		return gitReply(cmd)
	}}

	_, err := newManager(commands, newFakeFiles()).Deploy(context.Background(), testRepo())

	var failure *Error
	if !errors.As(err, &failure) || failure.Message != "fetching the branch took too long and was stopped" {
		t.Fatalf("err = %v", err)
	}
}

func TestDeployRunsThePostDeployCommandAsTheAccount(t *testing.T) {
	commands := &fakeCommands{reply: func(cmd accountcmd.Command) (accountcmd.Result, error) {
		if cmd.Program == shellProgram {
			return accountcmd.Result{Stderr: []byte("Installing dependencies from lock file\nGenerating optimized autoload files\n")}, nil
		}

		return gitReply(cmd)
	}}

	repo := testRepo()
	repo.Command = "composer install --no-dev\nphp artisan migrate --force"

	result, err := newManager(commands, newFakeFiles()).Deploy(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}

	run := commands.runs[len(commands.runs)-1]

	if run.Program != shellProgram || run.Dir != "/home/budi/domains/example.com/public_html" || run.User != "budi" {
		t.Fatalf("last run = %+v, want the shell as the account in the folder", run)
	}

	if string(run.Stdin) != repo.Command {
		t.Errorf("stdin = %q, want the command", run.Stdin)
	}

	for _, arg := range run.Args {
		if strings.Contains(arg, "composer") {
			t.Errorf("the command is in the arguments (%q), where other accounts could read it", run.Args)
		}
	}

	if !slices.Equal(run.Args[:2], []string{"-e", "-c"}) {
		t.Errorf("args = %q, want the shell to stop at the first failing line", run.Args)
	}

	if !slices.Contains(run.Env, "DEPLOY_COMMIT=0123456789abcdef0123456789abcdef01234567") || !slices.Contains(run.Env, "DEPLOY_BRANCH=main") {
		t.Errorf("env = %q, want the commit and branch", run.Env)
	}

	if run.Timeout != commandTimeout {
		t.Errorf("timeout = %s, want %s", run.Timeout, commandTimeout)
	}

	if !strings.Contains(result.Log, "==> Running the post-deploy command\nInstalling dependencies from lock file\nGenerating optimized autoload files") {
		t.Errorf("log = %q, want the command's output", result.Log)
	}
}

func TestAFailedPostDeployCommandFailsTheDeployWithItsOutput(t *testing.T) {
	commands := &fakeCommands{reply: func(cmd accountcmd.Command) (accountcmd.Result, error) {
		if cmd.Program == shellProgram {
			return accountcmd.Result{ExitCode: 2, Stderr: []byte("Loading composer repositories\nYour requirements could not be resolved\n")}, nil
		}

		return gitReply(cmd)
	}}

	repo := testRepo()
	repo.Command = "composer install"

	_, err := newManager(commands, newFakeFiles()).Deploy(context.Background(), repo)

	var failure *Error
	if !errors.As(err, &failure) {
		t.Fatalf("err = %v, want a failure the account can read", err)
	}

	want := "the code was deployed (0123456789ab), but the post-deploy command failed with exit code 2:\nLoading composer repositories\nYour requirements could not be resolved"
	if failure.Message != want {
		t.Errorf("message = %q, want %q", failure.Message, want)
	}
}

func TestAPostDeployCommandThatTakesTooLongIsReported(t *testing.T) {
	commands := &fakeCommands{reply: func(cmd accountcmd.Command) (accountcmd.Result, error) {
		if cmd.Program == shellProgram {
			return accountcmd.Result{}, accountcmd.ErrTimeout
		}

		return gitReply(cmd)
	}}

	repo := testRepo()
	repo.Command = "npm run build"

	_, err := newManager(commands, newFakeFiles()).Deploy(context.Background(), repo)

	var failure *Error
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "took longer than 15 minutes") {
		t.Fatalf("err = %v", err)
	}
}

func TestDeployRefusesWhatIsNotValid(t *testing.T) {
	for name, change := range map[string]func(*Repository){
		"url":     func(r *Repository) { r.URL = "file:///etc" },
		"branch":  func(r *Repository) { r.Branch = "-x" },
		"folder":  func(r *Repository) { r.Folder = ".ssh" },
		"key":     func(r *Repository) { r.Key = "../x" },
		"home":    func(r *Repository) { r.Home = "/root" },
		"command": func(r *Repository) { r.Command = "a\x00b" },
	} {
		repo := testRepo()
		change(&repo)

		commands := &fakeCommands{reply: gitReply}

		if _, err := newManager(commands, newFakeFiles()).Deploy(context.Background(), repo); err == nil {
			t.Errorf("%s: Deploy accepted an invalid repository", name)
		}

		if len(commands.runs) != 0 {
			t.Errorf("%s: ran %d programs for an invalid repository", name, len(commands.runs))
		}
	}
}

func TestKeyMakesTheDeployKeyAsTheAccount(t *testing.T) {
	commands := &fakeCommands{reply: func(accountcmd.Command) (accountcmd.Result, error) {
		return accountcmd.Result{Stdout: []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMyPMcCVqWTDcLMrVhC2N5bjaDrHk5kZVnnok3LobQbn\n")}, nil
	}}

	key, err := newManager(commands, newFakeFiles()).Key(context.Background(), testRepo(), false)
	if err != nil {
		t.Fatal(err)
	}

	if key != "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMyPMcCVqWTDcLMrVhC2N5bjaDrHk5kZVnnok3LobQbn rayxo-deploy@host.example.com" {
		t.Errorf("key = %q", key)
	}

	run := commands.runs[0]

	if run.User != "budi" || run.UID != 1001 || run.Dir != "/home/budi" || run.Program != shellProgram {
		t.Errorf("run = %+v, want the shell as the account in its home", run)
	}

	wantEnv := []string{"KEY=/home/budi/.ssh/rayxo-deploy-a1b2c3d4e5f6", "COMMENT=rayxo-deploy@host.example.com", "REPLACE=0"}
	if !slices.Equal(run.Env, wantEnv) {
		t.Errorf("env = %q, want %q", run.Env, wantEnv)
	}

	script := run.Args[1]
	for _, want := range []string{"umask 077", `if [ ! -e "$KEY" ]`, "-t ed25519 -N ''", `-y -f "$KEY"`} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q:\n%s", want, script)
		}
	}
}

func TestKeyCanReplaceTheKey(t *testing.T) {
	commands := &fakeCommands{reply: func(accountcmd.Command) (accountcmd.Result, error) {
		return accountcmd.Result{Stdout: []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMyPMcCVqWTDcLMrVhC2N5bjaDrHk5kZVnnok3LobQbn rayxo-deploy@old\n")}, nil
	}}

	key, err := newManager(commands, newFakeFiles()).Key(context.Background(), testRepo(), true)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(commands.runs[0].Env, "REPLACE=1") || !strings.Contains(commands.runs[0].Args[1], `rm -f -- "$KEY" "$KEY.pub" "$KEY.known_hosts"`) {
		t.Errorf("run = %+v, want the old key removed first", commands.runs[0])
	}

	if key != "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMyPMcCVqWTDcLMrVhC2N5bjaDrHk5kZVnnok3LobQbn rayxo-deploy@old" {
		t.Errorf("key = %q, want the comment kept", key)
	}
}

func TestKeyRefusesWhatIsNotAPublicKey(t *testing.T) {
	for _, output := range []string{"", "root:x:0:0:root:/root:/bin/bash", "ssh-rsa AAAAB3NzaC1yc2E", "ssh-ed25519 not base64!", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC9xs2yw6b1mOF2FAn2lQ3x3BXGrb"} {
		commands := &fakeCommands{reply: func(accountcmd.Command) (accountcmd.Result, error) {
			return accountcmd.Result{Stdout: []byte(output)}, nil
		}}

		if _, err := newManager(commands, newFakeFiles()).Key(context.Background(), testRepo(), false); err == nil {
			t.Errorf("Key accepted %q as a public key", output)
		}
	}

	commands := &fakeCommands{reply: func(accountcmd.Command) (accountcmd.Result, error) {
		return accountcmd.Result{ExitCode: 255, Stderr: []byte("Load key \"/home/budi/.ssh/rayxo-deploy-a1b2c3d4e5f6\": invalid format\n")}, nil
	}}

	_, err := newManager(commands, newFakeFiles()).Key(context.Background(), testRepo(), false)

	var failure *Error
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "make a new one") {
		t.Errorf("err = %v, want the account told to make a new key", err)
	}
}

func TestRemoveDeletesTheKeyFilesOnly(t *testing.T) {
	commands := &fakeCommands{}

	if err := newManager(commands, newFakeFiles()).Remove(context.Background(), testRepo()); err != nil {
		t.Fatal(err)
	}

	run := commands.runs[0]
	want := []string{"-f", "--", "/home/budi/.ssh/rayxo-deploy-a1b2c3d4e5f6", "/home/budi/.ssh/rayxo-deploy-a1b2c3d4e5f6.pub", "/home/budi/.ssh/rayxo-deploy-a1b2c3d4e5f6.known_hosts"}

	if run.Program != rmProgram || !slices.Equal(run.Args, want) || run.User != "budi" {
		t.Errorf("run = %+v, want the key files removed as the account", run)
	}
}

func TestLogKeepsItsEnd(t *testing.T) {
	log := &logBuffer{limit: 40}

	log.section("Fetching")
	log.output([]byte(strings.Repeat("line\n", 20)))
	log.section("Done")

	got := log.String()

	if len(got) > 44 || !strings.HasPrefix(got, "…\n") || !strings.HasSuffix(got, "==> Done") {
		t.Errorf("log = %q, want its end", got)
	}
}
