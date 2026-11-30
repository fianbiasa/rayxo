package accountcmd

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeExec records what systemd-run was given and plays a program.
type fakeExec struct {
	program string
	args    []string
	stdin   []byte
	play    func(ctx context.Context, stdout, stderr io.Writer) (int, error)
}

func (f *fakeExec) exec(ctx context.Context, program string, args []string, stdin []byte, stdout, stderr io.Writer) (int, error) {
	f.program, f.args, f.stdin = program, args, stdin

	if f.play == nil {
		return 0, nil
	}

	return f.play(ctx, stdout, stderr)
}

func newRunner(f *fakeExec, stopped *[]string) *Runner {
	return New(Config{
		Exec:  f.exec,
		NewID: func() string { return "abc123" },
		Stop: func(_ context.Context, unit string) error {
			*stopped = append(*stopped, unit)

			return nil
		},
		MaxStdout: 64,
		MaxStderr: 16,
	})
}

func budi() Command {
	return Command{
		User:    "budi",
		UID:     1001,
		GID:     1001,
		Home:    "/home/budi",
		Dir:     "/home/budi/domains/example.com/public_html",
		Program: "/usr/bin/php8.3",
		Args:    []string{"/usr/local/bin/wp", "core", "version"},
		Env:     []string{"WP_CLI_CACHE_DIR=/home/budi/.wp-cli/cache"},
		Stdin:   []byte("secret\n"),
		Timeout: time.Minute,
	}
}

func TestRunStartsTheProgramAsTheAccountInItsSliceAndSandbox(t *testing.T) {
	fake := &fakeExec{}
	var stopped []string

	if _, err := newRunner(fake, &stopped).Run(context.Background(), budi()); err != nil {
		t.Fatal(err)
	}

	if fake.program != "/usr/bin/systemd-run" {
		t.Fatalf("ran %s, want systemd-run", fake.program)
	}

	want := []string{
		"--quiet", "--wait", "--pipe", "--collect", "--service-type=exec",
		"--unit=rayxo-run-budi-abc123",
		"--uid=1001", "--gid=1001",
		"--slice=rayxo-budi.slice",
		"--working-directory=/home/budi/domains/example.com/public_html",
		"--property=RuntimeMaxSec=90",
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
		"--setenv=HOME=/home/budi",
		"--setenv=USER=budi",
		"--setenv=LOGNAME=budi",
		"--setenv=PATH=/usr/local/bin:/usr/bin:/bin",
		"--setenv=LANG=C.UTF-8",
		"--setenv=WP_CLI_CACHE_DIR=/home/budi/.wp-cli/cache",
		"--", "/usr/bin/php8.3", "/usr/local/bin/wp", "core", "version",
	}

	if !slices.Equal(fake.args, want) {
		t.Fatalf("systemd-run args:\n got %q\nwant %q", fake.args, want)
	}

	if string(fake.stdin) != "secret\n" {
		t.Fatalf("stdin = %q, want the secret on stdin", fake.stdin)
	}

	for _, arg := range fake.args {
		if strings.Contains(arg, "secret") {
			t.Fatalf("the secret leaked into the arguments: %q", arg)
		}
	}

	if len(stopped) != 0 {
		t.Fatalf("stopped %v after a normal run", stopped)
	}
}

func TestRunReturnsTheOutputAndExitCode(t *testing.T) {
	fake := &fakeExec{play: func(_ context.Context, stdout, stderr io.Writer) (int, error) {
		_, _ = io.WriteString(stdout, "6.7.1\n")
		_, _ = io.WriteString(stderr, "Error: nope\n")

		return 3, nil
	}}
	var stopped []string

	result, err := newRunner(fake, &stopped).Run(context.Background(), budi())
	if err != nil {
		t.Fatalf("a non-zero exit must not be an error: %v", err)
	}

	if string(result.Stdout) != "6.7.1\n" || string(result.Stderr) != "Error: nope\n" || result.ExitCode != 3 {
		t.Fatalf("result = %+v", result)
	}
}

func TestRunStopsTheUnitWhenItsTimeIsUp(t *testing.T) {
	fake := &fakeExec{play: func(ctx context.Context, _, _ io.Writer) (int, error) {
		<-ctx.Done()

		return -1, ctx.Err()
	}}
	var stopped []string

	cmd := budi()
	cmd.Timeout = 20 * time.Millisecond

	_, err := newRunner(fake, &stopped).Run(context.Background(), cmd)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}

	if !slices.Equal(stopped, []string{"rayxo-run-budi-abc123.service"}) {
		t.Fatalf("stopped %v, want the run's unit", stopped)
	}
}

func TestRunFailsWhenTheOutputIsTooLong(t *testing.T) {
	fake := &fakeExec{play: func(_ context.Context, stdout, _ io.Writer) (int, error) {
		_, _ = io.WriteString(stdout, strings.Repeat("x", 100))

		return 0, nil
	}}
	var stopped []string

	if _, err := newRunner(fake, &stopped).Run(context.Background(), budi()); err == nil {
		t.Fatal("output past the cap must fail the run")
	}
}

func TestRunKeepsTheEndOfStandardError(t *testing.T) {
	fake := &fakeExec{play: func(_ context.Context, _, stderr io.Writer) (int, error) {
		_, _ = io.WriteString(stderr, strings.Repeat("deprecated\n", 20))
		_, _ = io.WriteString(stderr, "Error: last\n")

		return 1, nil
	}}
	var stopped []string

	result, err := newRunner(fake, &stopped).Run(context.Background(), budi())
	if err != nil {
		t.Fatal(err)
	}

	if got := string(result.Stderr); got != "ted\nError: last\n" {
		t.Fatalf("stderr = %q, want its last 16 bytes", got)
	}
}

func TestRunRefusesCommandsThatAreNotClearlyTheAccounts(t *testing.T) {
	cases := map[string]func(*Command){
		"bad username":          func(c *Command) { c.User = "Root" },
		"system uid":            func(c *Command) { c.UID = 33 },
		"another home":          func(c *Command) { c.Home = "/root" },
		"dir outside the home":  func(c *Command) { c.Dir = "/home/other/domains" },
		"dir not clean":         func(c *Command) { c.Dir = "/home/budi/../other" },
		"dir sharing a prefix":  func(c *Command) { c.Dir = "/home/budi2" },
		"relative program":      func(c *Command) { c.Program = "php" },
		"NUL in an argument":    func(c *Command) { c.Args = []string{"a\x00b"} },
		"reserved variable":     func(c *Command) { c.Env = []string{"PATH=/tmp"} },
		"lowercase variable":    func(c *Command) { c.Env = []string{"path=/tmp"} },
		"variable with newline": func(c *Command) { c.Env = []string{"FOO=a\nb"} },
		"no timeout":            func(c *Command) { c.Timeout = 0 },
		"endless timeout":       func(c *Command) { c.Timeout = 3 * time.Hour },
	}

	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &fakeExec{}
			var stopped []string

			cmd := budi()
			change(&cmd)

			if _, err := newRunner(fake, &stopped).Run(context.Background(), cmd); err == nil {
				t.Fatal("the command must be refused")
			}

			if fake.program != "" {
				t.Fatal("a refused command must never run")
			}
		})
	}
}
