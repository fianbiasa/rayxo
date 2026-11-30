// Package accountcmd runs programs as a hosting account. Each run is a
// transient systemd service of its own (systemd-run), never a child the
// agent forks itself:
//
//   - it has the account's uid and gid, so it can only touch what the
//     account itself can;
//   - it runs in the account's resource slice (rayxo-<user>.slice), so the
//     package's CPU, memory and process limits apply and the work counts as
//     the account's;
//   - it is sandboxed: no new privileges, a private /tmp and /dev, /usr and
//     /etc read-only, kernel tunables, modules and cgroups protected;
//   - it gets a clean environment and its input on stdin, so secrets never
//     go into the arguments (other processes on the host may read those in
//     /proc);
//   - its output is capped, and it is stopped when its time is up.
package accountcmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"rayxo/agent/internal/validate"
)

const (
	systemdRunProgram = "/usr/bin/systemd-run"
	systemctlProgram  = "/usr/bin/systemctl"

	// maxTimeout bounds every run, however long the caller allows.
	maxTimeout = 2 * time.Hour

	// stopGrace is how much longer than the caller's timeout systemd lets the
	// unit run, as a backstop should the agent die before stopping it.
	stopGrace = 30 * time.Second

	defaultMaxStdout = 8 << 20
	defaultMaxStderr = 64 << 10
)

// ErrTimeout is returned when the program was still running when its time
// was up; its unit was stopped.
var ErrTimeout = errors.New("the program took too long and was stopped")

// envNamePattern is the name of an extra environment variable.
var envNamePattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

// Command is one program to run as an account.
type Command struct {
	// User is the account's username; UID and GID its ids, and Home its home
	// folder (always /home/<user>).
	User string
	UID  int
	GID  int
	Home string
	// Dir is the working directory, an absolute path inside Home.
	Dir string
	// Program is the absolute path of the program, Args its arguments.
	Program string
	Args    []string
	// Env holds extra NAME=value pairs. HOME, USER, LOGNAME, PATH and LANG
	// are always set and cannot be replaced.
	Env []string
	// Stdin is what the program reads; secrets go here.
	Stdin []byte
	// Timeout is how long the program may run.
	Timeout time.Duration
}

// Result is what the program wrote and how it ended.
type Result struct {
	Stdout []byte
	// Stderr holds the end of what the program wrote to standard error.
	Stderr []byte
	// ExitCode is the program's exit status; non-zero is not an error of Run.
	ExitCode int
}

// Exec runs program with args, stdin and the writers for its output, and
// returns its exit code. An error means the program could not be run or
// waited for; a program that exits non-zero is not an error.
type Exec func(ctx context.Context, program string, args []string, stdin []byte, stdout, stderr io.Writer) (int, error)

// Config sets how runs are started and stopped.
type Config struct {
	// SystemdRun and Systemctl are the systemd programs.
	SystemdRun string
	Systemctl  string
	// Exec runs systemd-run; nil uses the real one. Tests inject a fake.
	Exec Exec
	// Stop stops a unit whose time is up; nil uses systemctl.
	Stop func(ctx context.Context, unit string) error
	// NewID makes the random part of a unit's name; nil uses crypto/rand.
	NewID func() string
	// MaxStdout is how much standard output a run may write before it
	// fails; MaxStderr how much of the end of its standard error is kept.
	MaxStdout int
	MaxStderr int
}

// DefaultConfig is the configuration for the real server.
func DefaultConfig() Config {
	return Config{SystemdRun: systemdRunProgram, Systemctl: systemctlProgram}
}

// Runner runs programs as accounts.
type Runner struct{ cfg Config }

// New makes a Runner from cfg.
func New(cfg Config) *Runner {
	if cfg.SystemdRun == "" {
		cfg.SystemdRun = systemdRunProgram
	}

	if cfg.Systemctl == "" {
		cfg.Systemctl = systemctlProgram
	}

	if cfg.Exec == nil {
		cfg.Exec = execProgram
	}

	if cfg.Stop == nil {
		systemctl := cfg.Systemctl
		run := cfg.Exec
		cfg.Stop = func(ctx context.Context, unit string) error {
			code, err := run(ctx, systemctl, []string{"stop", unit}, nil, io.Discard, io.Discard)
			if err == nil && code != 0 {
				err = fmt.Errorf("systemctl stop %s exited with code %d", unit, code)
			}

			return err
		}
	}

	if cfg.NewID == nil {
		cfg.NewID = randomID
	}

	if cfg.MaxStdout <= 0 {
		cfg.MaxStdout = defaultMaxStdout
	}

	if cfg.MaxStderr <= 0 {
		cfg.MaxStderr = defaultMaxStderr
	}

	return &Runner{cfg: cfg}
}

// Run runs cmd as its account and waits for it. A program that exits
// non-zero is reported in Result.ExitCode, not as an error; ErrTimeout
// means its time was up.
func (r *Runner) Run(ctx context.Context, cmd Command) (Result, error) {
	if err := cmd.check(); err != nil {
		return Result{}, err
	}

	unit := "rayxo-run-" + cmd.User + "-" + r.cfg.NewID()

	runCtx, cancel := context.WithTimeout(ctx, cmd.Timeout)
	defer cancel()

	stdout := &cappedBuffer{limit: r.cfg.MaxStdout}
	stderr := &tailBuffer{limit: r.cfg.MaxStderr}

	code, err := r.cfg.Exec(runCtx, r.cfg.SystemdRun, cmd.systemdRunArgs(unit), cmd.Stdin, stdout, stderr)

	result := Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), ExitCode: code}

	if runCtx.Err() != nil {
		// The client is gone; the unit itself may still run. Stop it with a
		// context of its own, since the caller's may be done too.
		stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer stopCancel()

		_ = r.cfg.Stop(stopCtx, unit+".service")

		if ctx.Err() != nil {
			return result, ctx.Err()
		}

		return result, ErrTimeout
	}

	if stdout.overflow {
		return result, fmt.Errorf("%s wrote more than %d bytes", cmd.Program, r.cfg.MaxStdout)
	}

	if err != nil {
		return result, fmt.Errorf("run %s as %s: %w", cmd.Program, cmd.User, err)
	}

	return result, nil
}

// systemdRunArgs are the arguments of systemd-run for cmd in unit.
func (c Command) systemdRunArgs(unit string) []string {
	runtime := c.Timeout + stopGrace

	args := []string{
		"--quiet",
		"--wait",
		"--pipe",
		"--collect",
		"--service-type=exec",
		"--unit=" + unit,
		"--uid=" + strconv.Itoa(c.UID),
		"--gid=" + strconv.Itoa(c.GID),
		"--slice=rayxo-" + c.User + ".slice",
		"--working-directory=" + c.Dir,
		"--property=RuntimeMaxSec=" + strconv.Itoa(int(runtime.Seconds())),
		"--property=TimeoutStopSec=10",
		"--property=NoNewPrivileges=yes",
		"--property=PrivateTmp=yes",
		"--property=PrivateDevices=yes",
		"--property=ProtectSystem=full",
		"--property=ProtectKernelTunables=yes",
		"--property=ProtectKernelModules=yes",
		"--property=ProtectControlGroups=yes",
		"--property=RestrictSUIDSGID=yes",
		"--property=LockPersonality=yes",
		"--property=UMask=0022",
		"--setenv=HOME=" + c.Home,
		"--setenv=USER=" + c.User,
		"--setenv=LOGNAME=" + c.User,
		"--setenv=PATH=/usr/local/bin:/usr/bin:/bin",
		"--setenv=LANG=C.UTF-8",
	}

	for _, pair := range c.Env {
		args = append(args, "--setenv="+pair)
	}

	args = append(args, "--", c.Program)

	return append(args, c.Args...)
}

// check refuses a command that is not clearly an account's own.
func (c Command) check() error {
	if err := validate.Username(c.User); err != nil {
		return err
	}

	if c.UID < 1000 || c.GID < 1000 {
		return fmt.Errorf("account %s must have a uid and gid of 1000 or more", c.User)
	}

	if c.Home != "/home/"+c.User {
		return fmt.Errorf("the home of %s must be /home/%s", c.User, c.User)
	}

	if !filepath.IsAbs(c.Dir) || filepath.Clean(c.Dir) != c.Dir || (c.Dir != c.Home && !strings.HasPrefix(c.Dir, c.Home+"/")) {
		return fmt.Errorf("the working directory %q must be a clean path inside %s", c.Dir, c.Home)
	}

	if !filepath.IsAbs(c.Program) || filepath.Clean(c.Program) != c.Program {
		return fmt.Errorf("program %q must be an absolute, clean path", c.Program)
	}

	for _, arg := range append([]string{c.Dir, c.Program}, c.Args...) {
		if strings.ContainsAny(arg, "\x00") {
			return errors.New("an argument holds a NUL byte")
		}
	}

	reserved := map[string]bool{"HOME": true, "USER": true, "LOGNAME": true, "PATH": true, "LANG": true}

	for _, pair := range c.Env {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || !envNamePattern.MatchString(name) || reserved[name] {
			return fmt.Errorf("environment variable %q is not allowed", name)
		}

		if strings.ContainsAny(value, "\x00\n\r") {
			return fmt.Errorf("environment variable %s holds a line break or NUL byte", name)
		}
	}

	if c.Timeout <= 0 || c.Timeout > maxTimeout {
		return fmt.Errorf("timeout %s must be more than 0 and at most %s", c.Timeout, maxTimeout)
	}

	return nil
}

// execProgram runs program for real with a minimal environment of its own.
// When ctx ends, the program is killed; systemd-run's unit is stopped by the
// caller.
func execProgram(ctx context.Context, program string, args []string, stdin []byte, stdout, stderr io.Writer) (int, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}

		return nil
	}
	cmd.WaitDelay = 10 * time.Second

	err := cmd.Run()

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}

	if err != nil {
		return -1, err
	}

	return 0, nil
}

func randomID() string {
	buf := make([]byte, 6)
	_, _ = rand.Read(buf)

	return hex.EncodeToString(buf)
}

// cappedBuffer keeps at most limit bytes and records when more came; the
// writes past the limit still succeed so the program is not cut off with a
// broken pipe halfway through. The buffer is a field, not embedded, so its
// WriteString and ReadFrom cannot be used to go around the cap.
type cappedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	room := b.limit - b.buf.Len()
	if room <= 0 {
		b.overflow = b.overflow || len(p) > 0

		return len(p), nil
	}

	if len(p) > room {
		b.overflow = true
		b.buf.Write(p[:room])

		return len(p), nil
	}

	return b.buf.Write(p)
}

func (b *cappedBuffer) Bytes() []byte { return b.buf.Bytes() }

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	data  []byte
	limit int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)

	if extra := len(b.data) - b.limit; extra > 0 {
		b.data = append(b.data[:0], b.data[extra:]...)
	}

	return len(p), nil
}

func (b *tailBuffer) Bytes() []byte { return b.data }
