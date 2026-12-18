// Package gitdeploy deploys an account's website from a Git repository. Git,
// ssh-keygen and the account's post-deploy command all run as the account,
// in its slice (accountcmd): git runs hooks and filters a repository may
// configure, and the post-deploy command is the account's own, so neither may
// ever run as root. Folders are looked at and changed through the files
// helper, as the account too, so a link the account put in the way cannot
// make the agent read or remove anything outside the home.
//
// A deploy makes the folder match the branch: on the first one the folder is
// made a repository (it may be missing, empty, or hold only what RAYXO puts
// in a new website), later ones fetch the branch and check it out by force.
// Files the repository does not track, such as .env or uploads, stay.
//
// The guards around git: only HTTPS and SSH (protocol.allow=never with an
// exception for each), never a prompt (GIT_TERMINAL_PROMPT=0, BatchMode),
// a deploy key and known hosts of the repository's own (GIT_SSH_COMMAND),
// the account's and the system's ssh_config ignored, and URLs that cannot
// be read as an option.
package gitdeploy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"rayxo/agent/internal/accountcmd"
	"rayxo/agent/internal/files"
	"rayxo/agent/internal/sshkey"
	"rayxo/agent/internal/validate"
	"rayxo/agent/internal/webserver"
)

const (
	gitProgram       = "/usr/bin/git"
	sshProgram       = "/usr/bin/ssh"
	sshKeygenProgram = "/usr/bin/ssh-keygen"
	shellProgram     = "/bin/sh"
	rmProgram        = "/bin/rm"

	// keyPrefix names a repository's deploy key in the home: the private key,
	// <key>.pub and <key>.known_hosts.
	keyPrefix = ".ssh/rayxo-deploy-"

	// fetchTimeout bounds downloading the branch; gitTimeout every other git
	// step; commandTimeout the post-deploy command, such as composer install
	// or an npm build; keyTimeout making the deploy key.
	fetchTimeout   = 10 * time.Minute
	gitTimeout     = 3 * time.Minute
	commandTimeout = 15 * time.Minute
	keyTimeout     = time.Minute

	// MaxCommand is the longest post-deploy command, in bytes.
	MaxCommand = 4000

	// maxURL is the longest repository address; maxBranch the longest branch
	// name.
	maxURL    = 500
	maxBranch = 100

	// maxLog is how much of the end of a deploy's output the result keeps;
	// maxFailure how much of the end of a failed step's output its error
	// keeps.
	maxLog     = 32 << 10
	maxFailure = 1500
)

// Account is the hosting account a repository belongs to.
type Account struct {
	User string
	UID  int
	GID  int
	Home string
}

func (a Account) files() files.Account {
	return files.Account{UID: a.UID, GID: a.GID, Home: a.Home}
}

// Repository is one Git repository an account deploys from.
type Repository struct {
	Account

	// Key names the repository's deploy key: ~/.ssh/rayxo-deploy-<Key>. The
	// panel makes it once, so it stays the same when the account is restored
	// from a backup or moved to another server.
	Key string
	// URL is where the repository is: https://host/path, ssh://[user@]host
	// [:port]/path or user@host:path.
	URL string
	// Branch is the branch a deploy checks out.
	Branch string
	// Folder is where the repository is checked out, relative to the home and
	// inside domains/, such as domains/example.com/public_html.
	Folder string
	// Command runs after each deploy, as the account in Folder; empty runs
	// nothing.
	Command string
}

// Result is what a deploy checked out and what it printed.
type Result struct {
	// Commit is the full hash of the commit the folder now holds; Subject the
	// first line of its message.
	Commit  string `json:"commit"`
	Subject string `json:"subject"`
	// Log holds the end of what git and the post-deploy command printed.
	Log string `json:"log"`
}

// Error is a failure the account can act on, such as a deploy key the Git
// server does not know or a post-deploy command that failed. Other errors are
// the server's own.
type Error struct {
	Message string
}

func (e *Error) Error() string { return e.Message }

func errorf(format string, args ...any) *Error {
	return &Error{Message: fmt.Sprintf(format, args...)}
}

// Commands runs a program as an account; *accountcmd.Runner is one.
type Commands interface {
	Run(ctx context.Context, cmd accountcmd.Command) (accountcmd.Result, error)
}

// Files runs an operation of the files helper as an account; files.Runner
// is one.
type Files interface {
	Run(ctx context.Context, account files.Account, op string, params any, data *os.File, result any) error
}

// Config sets how the manager runs programs and reaches the home.
type Config struct {
	// Commands runs git, ssh-keygen and the post-deploy command as the
	// account.
	Commands Commands
	// Files looks at and changes the account's folders as the account.
	Files Files
	// Hostname names the server in the comment of deploy keys; nil uses
	// os.Hostname.
	Hostname func() (string, error)
}

// Manager deploys repositories.
type Manager struct{ cfg Config }

// New makes a Manager from cfg.
func New(cfg Config) *Manager {
	if cfg.Hostname == nil {
		cfg.Hostname = os.Hostname
	}

	return &Manager{cfg: cfg}
}

var (
	keyPattern     = regexp.MustCompile(`^[a-z0-9]{8,32}$`)
	hostPattern    = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)
	sshUserPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	// urlPattern holds the characters an address may hold at all (those of
	// RFC 3986), so no space, quote or control character reaches git.
	urlPattern = regexp.MustCompile(`^[A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=%-]+$`)
	// scpPathPattern is the path of an address like git@github.com:owner/repo.
	scpPathPattern = regexp.MustCompile(`^[A-Za-z0-9._~/-]+$`)
	branchPattern  = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	commentPattern = regexp.MustCompile(`^[A-Za-z0-9.@_-]{1,100}$`)
)

// ValidURL reports whether rawURL is an address deploys may fetch from: an
// HTTPS address without a user name or password in it (private repositories
// use SSH and a deploy key), an ssh:// address or one like
// git@github.com:owner/repo.git. Anything else, such as a local path, file://,
// git://, plain http:// or an address git would read as an option, is
// refused.
func ValidURL(rawURL string) error {
	if rawURL == "" || len(rawURL) > maxURL || !urlPattern.MatchString(rawURL) {
		return fmt.Errorf("the repository address must be at most %d characters of letters, digits and URL punctuation", maxURL)
	}

	if strings.HasPrefix(rawURL, "-") {
		return errors.New("the repository address must not start with a dash")
	}

	if scheme, _, ok := strings.Cut(rawURL, "://"); ok {
		return validSchemeURL(rawURL, strings.ToLower(scheme))
	}

	return validScpURL(rawURL)
}

func validSchemeURL(rawURL, scheme string) error {
	if scheme != "https" && scheme != "ssh" {
		return errors.New("the repository address must start with https:// or ssh://, or be like git@github.com:owner/repo.git")
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return errors.New("the repository address is not a valid URL")
	}

	if parsed.Opaque != "" || parsed.RawQuery != "" || parsed.Fragment != "" || strings.ContainsAny(rawURL, "?#") {
		return errors.New("the repository address must not hold a query or a fragment")
	}

	if parsed.User != nil {
		if scheme == "https" {
			return errors.New("the repository address must not hold a user name or password; for a private repository use its SSH address with a deploy key")
		}

		if _, hasPassword := parsed.User.Password(); hasPassword || !sshUserPattern.MatchString(parsed.User.Username()) {
			return errors.New("the user of an SSH address may only hold letters, digits, dots, dashes and underscores, and no password")
		}
	}

	if err := validHost(parsed.Hostname()); err != nil {
		return err
	}

	if port := parsed.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return errors.New("the port of the repository address must be between 1 and 65535")
		}
	} else if strings.HasSuffix(parsed.Host, ":") {
		return errors.New("the repository address has a colon but no port")
	}

	if strings.Trim(parsed.Path, "/") == "" {
		return errors.New("the repository address must name a repository, such as https://github.com/owner/repo.git")
	}

	return nil
}

func validScpURL(rawURL string) error {
	user, rest, hasUser := strings.Cut(rawURL, "@")
	host, repoPath, hasPath := strings.Cut(rest, ":")

	if !hasUser || !hasPath || strings.Contains(host, "/") {
		return errors.New("the repository address must start with https:// or ssh://, or be like git@github.com:owner/repo.git")
	}

	if !sshUserPattern.MatchString(user) {
		return errors.New("the user of an SSH address may only hold letters, digits, dots, dashes and underscores")
	}

	if err := validHost(host); err != nil {
		return err
	}

	if repoPath == "" || strings.HasPrefix(repoPath, "-") || !scpPathPattern.MatchString(repoPath) || strings.Trim(repoPath, "/") == "" {
		return errors.New("the path of an SSH address may only hold letters, digits, dots, dashes, underscores, tildes and slashes, such as git@github.com:owner/repo.git")
	}

	return nil
}

func validHost(host string) error {
	if host == "" || len(host) > 253 {
		return errors.New("the repository address must name a host")
	}

	if ip := net.ParseIP(host); ip != nil && ip.To4() != nil && !strings.Contains(host, ":") {
		return nil
	}

	if !hostPattern.MatchString(host) {
		return fmt.Errorf("%q is not a valid host name", host)
	}

	return nil
}

// UsesSSH reports whether rawURL, a valid address, is fetched over SSH, with
// the repository's deploy key.
func UsesSSH(rawURL string) bool {
	scheme, _, ok := strings.Cut(rawURL, "://")

	return !ok || strings.EqualFold(scheme, "ssh")
}

// ValidBranch reports whether branch is a branch name deploys may check out:
// one git accepts (git check-ref-format --branch), of letters, digits, dots,
// dashes, underscores and slashes, at most 100 characters.
func ValidBranch(branch string) error {
	invalid := branch == "" || len(branch) > maxBranch || !branchPattern.MatchString(branch) ||
		branch == "HEAD" ||
		strings.HasPrefix(branch, "-") || strings.HasPrefix(branch, "/") || strings.HasPrefix(branch, ".") ||
		strings.HasSuffix(branch, "/") || strings.HasSuffix(branch, ".") || strings.HasSuffix(branch, ".lock") ||
		strings.Contains(branch, "..") || strings.Contains(branch, "//") || strings.Contains(branch, "/.") ||
		strings.Contains(branch, ".lock/")

	if invalid {
		return fmt.Errorf("%q is not a valid branch name", branch)
	}

	return nil
}

// ValidKey reports whether key may name a deploy key.
func ValidKey(key string) error {
	if !keyPattern.MatchString(key) {
		return errors.New("the deploy key name must be 8 to 32 lowercase letters and digits")
	}

	return nil
}

// ValidCommand reports whether command may be a post-deploy command: text of
// at most MaxCommand bytes, without NUL bytes. It may span several lines.
func ValidCommand(command string) error {
	if len(command) > MaxCommand || !utf8.ValidString(command) || strings.ContainsRune(command, 0) {
		return fmt.Errorf("the post-deploy command must be text of at most %d bytes", MaxCommand)
	}

	return nil
}

// ValidFolder reports whether folder may hold a repository: a folder inside
// domains/, like a website's folder, so a deploy can never write over the
// account's mail, its SSH keys or anything else outside its websites.
func ValidFolder(folder string) error {
	if folder == "" {
		return errors.New("the folder of the repository must be set")
	}

	return webserver.CheckRoot(folder)
}

func (a Account) check() error {
	if err := validate.Username(a.User); err != nil {
		return err
	}

	if a.Home != "/home/"+a.User {
		return fmt.Errorf("the home of %s must be /home/%s", a.User, a.User)
	}

	return nil
}

func (r Repository) checkKey() error {
	if err := r.Account.check(); err != nil {
		return err
	}

	return ValidKey(r.Key)
}

func (r Repository) check() error {
	if err := r.checkKey(); err != nil {
		return err
	}

	if err := ValidURL(r.URL); err != nil {
		return err
	}

	if err := ValidBranch(r.Branch); err != nil {
		return err
	}

	if err := ValidFolder(r.Folder); err != nil {
		return err
	}

	return ValidCommand(r.Command)
}

// keyPath is the absolute path of the repository's private deploy key.
func (r Repository) keyPath() string {
	return filepath.Join(r.Home, keyPrefix+r.Key)
}

// dir is the absolute path of the folder the repository is checked out in.
func (r Repository) dir() string {
	return filepath.Join(r.Home, r.Folder)
}

// sshCommand is how git reaches an SSH address: with the repository's own
// deploy key and known hosts, the first host key accepted and any later
// change refused, never a prompt, and neither the account's nor the system's
// ssh_config (whatever they hold, a deploy always connects the same way).
// The paths hold only an account name and a key name, both checked, so they
// need no quoting.
func (r Repository) sshCommand() string {
	key := r.keyPath()

	return sshProgram + " -F /dev/null -i " + key +
		" -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes" +
		" -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=" + key + ".known_hosts" +
		" -o ConnectTimeout=30"
}

// gitEnv is the environment of git and the post-deploy command.
func (r Repository) gitEnv() []string {
	return []string{"GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=" + r.sshCommand()}
}

// gitConfig comes before every git command: only HTTPS and SSH may be used
// to fetch, so neither a local path nor a submodule's file:// or ext:: URL
// can be.
var gitConfig = []string{
	"-c", "protocol.allow=never",
	"-c", "protocol.https.allow=always",
	"-c", "protocol.ssh.allow=always",
}

// Key makes the repository's deploy key when it has none yet and returns its
// public key, to be added to the repository as a deploy key. replace makes a
// new key in place of the old one and forgets the Git server's host key with
// it. The private key never leaves the home.
func (m *Manager) Key(ctx context.Context, repo Repository, replace bool) (string, error) {
	if m.cfg.Commands == nil {
		return "", errors.New("gitdeploy: no way to run programs as the account")
	}

	if err := repo.checkKey(); err != nil {
		return "", err
	}

	hostname, err := m.cfg.Hostname()
	if err != nil || hostname == "" {
		hostname = "rayxo"
	}

	comment := "rayxo-deploy@" + hostname
	if !commentPattern.MatchString(comment) {
		comment = "rayxo-deploy"
	}

	replaceFlag := "0"
	if replace {
		replaceFlag = "1"
	}

	// ssh-keygen is quiet and asks nothing: the key has no passphrase (git
	// must use it unattended) and is only made when it is missing.
	script := `set -e
umask 077
mkdir -p "$HOME/.ssh"
if [ "$REPLACE" = 1 ]; then rm -f -- "$KEY" "$KEY.pub" "$KEY.known_hosts"; fi
if [ ! -e "$KEY" ]; then ` + sshKeygenProgram + ` -q -t ed25519 -N '' -C "$COMMENT" -f "$KEY" </dev/null >/dev/null; fi
` + sshKeygenProgram + ` -y -f "$KEY"`

	result, err := m.cfg.Commands.Run(ctx, accountcmd.Command{
		User:    repo.User,
		UID:     repo.UID,
		GID:     repo.GID,
		Home:    repo.Home,
		Dir:     repo.Home,
		Program: shellProgram,
		Args:    []string{"-c", script},
		Env:     []string{"KEY=" + repo.keyPath(), "COMMENT=" + comment, "REPLACE=" + replaceFlag},
		Timeout: keyTimeout,
	})
	if errors.Is(err, accountcmd.ErrTimeout) {
		return "", errorf("making the deploy key took too long and was stopped")
	}

	if err != nil {
		return "", fmt.Errorf("make the deploy key of %s: %w", repo.User, err)
	}

	if result.ExitCode != 0 {
		return "", errorf("the deploy key could not be made or read (%s); make a new one", lastLines(string(result.Stderr), 2, 300))
	}

	line, _, _ := strings.Cut(strings.TrimSpace(string(result.Stdout)), "\n")

	key, err := sshkey.Parse(strings.TrimSpace(line))
	if err != nil || key.Type != "ssh-ed25519" {
		return "", fmt.Errorf("ssh-keygen printed no Ed25519 public key for %s", repo.User)
	}

	if key.Comment == "" {
		key.Comment = comment
	}

	return key.String(), nil
}

// Remove deletes the repository's deploy key and the Git server's host key.
// The checked-out folder stays: its files are the account's.
func (m *Manager) Remove(ctx context.Context, repo Repository) error {
	if m.cfg.Commands == nil {
		return errors.New("gitdeploy: no way to run programs as the account")
	}

	if err := repo.checkKey(); err != nil {
		return err
	}

	key := repo.keyPath()

	result, err := m.cfg.Commands.Run(ctx, accountcmd.Command{
		User:    repo.User,
		UID:     repo.UID,
		GID:     repo.GID,
		Home:    repo.Home,
		Dir:     repo.Home,
		Program: rmProgram,
		Args:    []string{"-f", "--", key, key + ".pub", key + ".known_hosts"},
		Timeout: keyTimeout,
	})
	if err != nil {
		return fmt.Errorf("remove the deploy key of %s: %w", repo.User, err)
	}

	if result.ExitCode != 0 {
		return errorf("the deploy key could not be removed: %s", lastLines(string(result.Stderr), 2, 300))
	}

	return nil
}

// Deploy makes the repository's folder match its branch and then runs its
// post-deploy command. The first deploy makes the folder a repository: it
// may be missing (it is made), empty, or hold only what RAYXO puts in a new
// website, whose default index.html goes once the branch is checked out, if
// the branch has none of its own. Later deploys fetch the branch and check it
// out by force: changes to tracked files are overwritten, other files stay.
// A failed post-deploy command fails the deploy, but the code it checked out
// stays.
func (m *Manager) Deploy(ctx context.Context, repo Repository) (Result, error) {
	if m.cfg.Commands == nil || m.cfg.Files == nil {
		return Result{}, errors.New("gitdeploy: no way to run programs as the account")
	}

	if err := repo.check(); err != nil {
		return Result{}, err
	}

	state, err := m.prepare(ctx, repo)
	if err != nil {
		return Result{}, err
	}

	log := &logBuffer{limit: maxLog}

	if state.repository {
		if err := m.setOrigin(ctx, repo, log); err != nil {
			return Result{}, err
		}
	} else {
		if _, err := m.git(ctx, repo, log, "setting up the repository", gitTimeout, "init", "--quiet", "--initial-branch="+repo.Branch); err != nil {
			return Result{}, err
		}

		if _, err := m.git(ctx, repo, log, "setting up the repository", gitTimeout, "remote", "add", "--", "origin", repo.URL); err != nil {
			return Result{}, err
		}
	}

	remoteRef := "refs/remotes/origin/" + repo.Branch

	log.section("Fetching " + repo.Branch + " from " + repo.URL)

	if _, err := m.git(ctx, repo, log, "fetching the branch", fetchTimeout, "fetch", "--prune", "--no-tags", "--quiet", "origin", "+refs/heads/"+repo.Branch+":"+remoteRef); err != nil {
		return Result{}, err
	}

	if _, err := m.git(ctx, repo, log, "checking out the branch", gitTimeout, "checkout", "--quiet", "--force", "-B", repo.Branch, remoteRef); err != nil {
		return Result{}, err
	}

	head, err := m.git(ctx, repo, nil, "reading the commit", gitTimeout, "log", "-1", "--format=%H%n%s")
	if err != nil {
		return Result{}, err
	}

	commit, subject, _ := strings.Cut(strings.TrimSpace(head), "\n")
	if len(commit) < 40 {
		return Result{}, fmt.Errorf("git printed no commit for %s of %s", repo.Folder, repo.User)
	}

	subject = cleanLine(subject, 200)
	log.section("HEAD is now at " + commit[:12] + " " + subject)

	if state.defaultIndex && m.isDefaultIndex(ctx, repo) {
		if err := m.removeDefaultIndex(ctx, repo); err != nil {
			log.line("Could not remove the default index.html: " + err.Error())
		}
	}

	if strings.TrimSpace(repo.Command) != "" {
		if err := m.runCommand(ctx, repo, log, commit); err != nil {
			return Result{}, err
		}
	}

	return Result{Commit: commit, Subject: subject, Log: log.String()}, nil
}

// folderState is what a deploy found in the repository's folder.
type folderState struct {
	// repository is whether the folder is a repository already.
	repository bool
	// defaultIndex is whether it holds the index.html of a new website.
	defaultIndex bool
}

// prepare looks at the repository's folder as the account: one that is a
// repository already is deployed to as it is, a missing one is made, and any
// other must hold nothing but what RAYXO puts in a new website.
func (m *Manager) prepare(ctx context.Context, repo Repository) (folderState, error) {
	var listing files.Listing

	err := m.cfg.Files.Run(ctx, repo.files(), files.OpList, files.PathParams{Path: repo.Folder}, nil, &listing)
	if failure, ok := errors.AsType[*files.Error](err); ok {
		if failure.Reason == files.ReasonNotFound {
			return folderState{}, m.mkdirAll(ctx, repo)
		}

		return folderState{}, errorf("the folder %s cannot be used: %s", repo.Folder, failure.Message)
	}

	if err != nil {
		return folderState{}, err
	}

	state := folderState{}
	var clashes []string

	for _, entry := range listing.Entries {
		switch {
		case entry.Name == ".git" && entry.Type == files.TypeDirectory:
			state.repository = true
		case entry.Type == files.TypeDirectory && (entry.Name == ".well-known" || entry.Name == "cgi-bin"):
		case entry.Type == files.TypeFile && entry.Name == "index.html" && m.isDefaultIndex(ctx, repo):
			state.defaultIndex = true
		default:
			clashes = append(clashes, entry.Name)
		}
	}

	if state.repository {
		return folderState{repository: true}, nil
	}

	if len(clashes) > 0 || listing.Truncated {
		shown := clashes
		if len(shown) > 5 {
			shown = shown[:5]
		}

		return folderState{}, errorf("the folder %s is not empty (%s); pick an empty folder, or one that is a Git repository already", repo.Folder, strings.Join(shown, ", "))
	}

	return state, nil
}

// mkdirAll makes the repository's folder and the folders above it inside
// the home that are missing.
func (m *Manager) mkdirAll(ctx context.Context, repo Repository) error {
	folder := ""

	for name := range strings.SplitSeq(repo.Folder, "/") {
		folder = path.Join(folder, name)

		err := m.cfg.Files.Run(ctx, repo.files(), files.OpMkdir, files.PathParams{Path: folder}, nil, nil)
		if failure, ok := errors.AsType[*files.Error](err); ok {
			if failure.Reason == files.ReasonExists {
				continue
			}

			return errorf("the folder %s could not be made: %s", folder, failure.Message)
		}

		if err != nil {
			return err
		}
	}

	return nil
}

// isDefaultIndex reports whether the index.html in the repository's folder is
// the page RAYXO puts in a new website.
func (m *Manager) isDefaultIndex(ctx context.Context, repo Repository) bool {
	var content files.Content

	if err := m.cfg.Files.Run(ctx, repo.files(), files.OpRead, files.PathParams{Path: repo.Folder + "/index.html"}, nil, &content); err != nil {
		return false
	}

	return content.Size < 4096 &&
		strings.Contains(content.Content, " is ready</h1>") &&
		strings.Contains(content.Content, "This website is set up and working.")
}

func (m *Manager) removeDefaultIndex(ctx context.Context, repo Repository) error {
	var outcome files.Outcome

	if err := m.cfg.Files.Run(ctx, repo.files(), files.OpRemove, files.PathsParams{Paths: []string{repo.Folder + "/index.html"}}, nil, &outcome); err != nil {
		return err
	}

	for _, failure := range outcome.Failed {
		if failure.Reason != files.ReasonNotFound {
			return errors.New(failure.Message)
		}
	}

	return nil
}

// setOrigin points the origin of a repository that is there already at the
// repository's address, which may have changed since the last deploy; a
// repository without an origin gets one.
func (m *Manager) setOrigin(ctx context.Context, repo Repository, log *logBuffer) error {
	result, err := m.run(ctx, repo, gitTimeout, gitProgram, append(slices.Clone(gitConfig), "remote", "set-url", "--", "origin", repo.URL), nil)
	if err != nil {
		return stepError("setting up the repository", err)
	}

	// git remote exits with 2 when there is no such remote.
	if result.ExitCode == 2 {
		_, err := m.git(ctx, repo, log, "setting up the repository", gitTimeout, "remote", "add", "--", "origin", repo.URL)

		return err
	}

	if result.ExitCode != 0 {
		return gitFailure("setting up the repository", repo, result)
	}

	return nil
}

// git runs git with args as the account in the repository's folder and
// returns what it printed. Its standard error goes to log, when there is one.
func (m *Manager) git(ctx context.Context, repo Repository, log *logBuffer, step string, timeout time.Duration, args ...string) (string, error) {
	result, err := m.run(ctx, repo, timeout, gitProgram, append(slices.Clone(gitConfig), args...), nil)
	if err != nil {
		return "", stepError(step, err)
	}

	if log != nil {
		log.output(result.Stderr)
	}

	if result.ExitCode != 0 {
		return "", gitFailure(step, repo, result)
	}

	return string(result.Stdout), nil
}

// runCommand runs the post-deploy command as the account in the repository's
// folder. The command reaches the shell on its standard input, not in its
// arguments, which every account on the server could read in /proc while it
// runs: a command may hold a token. The shell stops at the first line that
// fails; all it prints goes to standard error, of which the end is kept, so
// a long build log cannot fail the deploy.
func (m *Manager) runCommand(ctx context.Context, repo Repository, log *logBuffer, commit string) error {
	log.section("Running the post-deploy command")

	script := `exec 1>&2
script=$(cat)
eval "$script"`

	env := append(repo.gitEnv(), "DEPLOY_COMMIT="+commit, "DEPLOY_BRANCH="+repo.Branch)

	result, err := m.run(ctx, repo, commandTimeout, shellProgram, []string{"-e", "-c", script}, &runOptions{stdin: []byte(repo.Command), env: env})
	if errors.Is(err, accountcmd.ErrTimeout) {
		return errorf("the code was deployed (%s), but the post-deploy command took longer than %d minutes and was stopped", commit[:12], int(commandTimeout.Minutes()))
	}

	if err != nil {
		return fmt.Errorf("run the post-deploy command of %s: %w", repo.User, err)
	}

	log.output(result.Stderr)

	if result.ExitCode != 0 {
		output := tail(strings.TrimSpace(string(result.Stderr)), maxFailure)
		if output == "" {
			return errorf("the code was deployed (%s), but the post-deploy command failed with exit code %d", commit[:12], result.ExitCode)
		}

		return errorf("the code was deployed (%s), but the post-deploy command failed with exit code %d:\n%s", commit[:12], result.ExitCode, output)
	}

	return nil
}

// runOptions are what a run passes beyond its arguments.
type runOptions struct {
	stdin []byte
	env   []string
}

// run runs program as the account in the repository's folder, with git's
// environment unless opts sets one.
func (m *Manager) run(ctx context.Context, repo Repository, timeout time.Duration, program string, args []string, opts *runOptions) (accountcmd.Result, error) {
	cmd := accountcmd.Command{
		User:    repo.User,
		UID:     repo.UID,
		GID:     repo.GID,
		Home:    repo.Home,
		Dir:     repo.dir(),
		Program: program,
		Args:    args,
		Env:     repo.gitEnv(),
		Timeout: timeout,
	}

	if opts != nil {
		cmd.Stdin = opts.stdin

		if opts.env != nil {
			cmd.Env = opts.env
		}
	}

	return m.cfg.Commands.Run(ctx, cmd)
}

// stepError is the error of a step git could not be run for, or that took
// too long.
func stepError(step string, err error) error {
	if errors.Is(err, accountcmd.ErrTimeout) {
		return errorf("%s took too long and was stopped", step)
	}

	return fmt.Errorf("%s: %w", step, err)
}

// gitFailure turns git's complaint into what the account can do about it.
func gitFailure(step string, repo Repository, result accountcmd.Result) *Error {
	output := strings.TrimSpace(string(result.Stderr) + "\n" + string(result.Stdout))
	lower := strings.ToLower(output)
	ssh := UsesSSH(repo.URL)

	switch {
	case strings.Contains(lower, "couldn't find remote ref"):
		return errorf("the branch %s does not exist in the repository", repo.Branch)
	case strings.Contains(lower, "host key verification failed") || strings.Contains(lower, "remote host identification has changed"):
		return errorf("the Git server's host key is not the one it had at the first deploy; if the server really changed it, make a new deploy key, which forgets the old host key")
	case strings.Contains(lower, "could not resolve host"):
		return errorf("the host of %s could not be found", repo.URL)
	case ssh && (strings.Contains(lower, "permission denied") || strings.Contains(lower, "could not read from remote repository")):
		return errorf("the Git server refused the deploy key: add it to the repository as a deploy key (read access is enough), then deploy again")
	case !ssh && (strings.Contains(lower, "terminal prompts disabled") || strings.Contains(lower, "authentication failed") || strings.Contains(lower, "not found") || strings.Contains(lower, "403")):
		return errorf("the repository could not be read over HTTPS: it does not exist or is private; for a private repository use its SSH address with a deploy key")
	case strings.Contains(lower, "connection timed out") || strings.Contains(lower, "connection refused") || strings.Contains(lower, "network is unreachable"):
		return errorf("the Git server of %s could not be reached: %s", repo.URL, lastLines(output, 1, 300))
	}

	message := lastLines(output, 3, 600)
	if message == "" {
		return errorf("%s failed with exit code %d", step, result.ExitCode)
	}

	return errorf("%s failed: %s", step, message)
}

// lastLines joins the last n lines of text that hold anything, cut to at
// most limit characters.
func lastLines(text string, n, limit int) string {
	lines := strings.Split(text, "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.TrimSpace(line) == "" })

	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
	}

	return cleanLine(strings.Join(lines, " "), limit)
}

// cleanLine is text without control characters, cut to at most limit
// characters.
func cleanLine(text string, limit int) string {
	var b strings.Builder

	count := 0

	for _, r := range text {
		if r < 0x20 || r == 0x7f {
			r = ' '
		}

		if count == limit {
			b.WriteString("…")

			break
		}

		b.WriteRune(r)
		count++
	}

	return strings.TrimSpace(b.String())
}

// tail is the end of text, at most limit bytes, starting at a whole line
// when it was cut.
func tail(text string, limit int) string {
	if len(text) <= limit {
		return text
	}

	text = text[len(text)-limit:]

	if i := strings.IndexByte(text, '\n'); i >= 0 && i < len(text)-1 {
		text = text[i+1:]
	}

	return strings.ToValidUTF8("…\n"+text, "")
}

// logBuffer collects a deploy's output and keeps its end.
type logBuffer struct {
	b     strings.Builder
	limit int
}

// section starts a part of the log, such as a step of the deploy.
func (l *logBuffer) section(title string) {
	if l.b.Len() > 0 {
		l.b.WriteString("\n")
	}

	l.line("==> " + title)
}

func (l *logBuffer) line(text string) {
	l.b.WriteString(text)
	l.b.WriteString("\n")
}

// output adds what a program printed.
func (l *logBuffer) output(data []byte) {
	text := strings.TrimRight(strings.ToValidUTF8(string(data), "�"), "\n")
	if strings.TrimSpace(text) == "" {
		return
	}

	l.line(text)
}

// String is the log, its end when it grew past its limit.
func (l *logBuffer) String() string {
	return tail(strings.TrimRight(l.b.String(), "\n"), l.limit)
}
