package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The helper's files besides the terminal: the pipe its spec comes in on,
// and the one it says on why it could not become a shell. The second closes
// by itself when the shell starts.
const (
	specFD   = 3
	statusFD = 4
)

// Start starts the login shell of account in the jail root, on a new
// terminal of the given size.
//
// rayxod cannot simply start the shell as the account: until the process is
// in the account's slice, what it starts would run without the account's
// limits. So it starts itself as a helper, which stays root and waits. Once
// the helper was moved, it gets its spec, enters the jail, becomes the
// account and then the shell, all as the same process.
func (s Spawner) Start(ctx context.Context, account Account, root string, size Size) (Shell, error) {
	spec := shellSpec{User: account.Name, Home: account.Home, Root: root, UID: account.UID, GID: account.GID}
	if err := spec.validate(); err != nil {
		return nil, err
	}

	encoded, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}

	master, slave, err := openTerminal(account.UID, size)
	if err != nil {
		return nil, fmt.Errorf("open a terminal: %w", err)
	}

	specOut, specIn, err := os.Pipe()
	if err != nil {
		_, _ = master.Close(), slave.Close()

		return nil, err
	}

	statusOut, statusIn, err := os.Pipe()
	if err != nil {
		_, _, _, _ = master.Close(), slave.Close(), specOut.Close(), specIn.Close()

		return nil, err
	}

	defer func() { _, _ = specIn.Close(), statusOut.Close() }()

	cmd := exec.Command(s.Executable, HelperArg)
	cmd.Dir = "/"
	cmd.Env = []string{} // not nil, which would be rayxod's own
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.ExtraFiles = []*os.File{specOut, statusIn}
	// A session of its own, with the terminal (its file 0) controlling it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}

	err = cmd.Start()

	// The helper has its own copies: once it is gone, so are the last.
	_, _, _ = slave.Close(), specOut.Close(), statusIn.Close()

	if err != nil {
		_ = master.Close()

		return nil, fmt.Errorf("start the terminal helper: %w", err)
	}

	if err := s.release(ctx, cmd.Process.Pid, account.Name, encoded, specIn, statusOut); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = master.Close()

		return nil, err
	}

	return &shell{master: master, cmd: cmd}, nil
}

// release moves the helper pid into the slice of user, lets it become the
// shell and waits until it is.
func (s Spawner) release(ctx context.Context, pid int, user string, spec []byte, specIn, statusOut *os.File) error {
	if err := s.Attach(ctx, user, pid); err != nil {
		return fmt.Errorf("move the terminal into the account's slice: %w", err)
	}

	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(startTimeout)
	}

	if err := statusOut.SetReadDeadline(deadline); err != nil {
		return err
	}

	if _, err := specIn.Write(spec); err != nil {
		return fmt.Errorf("release the terminal helper: %w", err)
	}

	if err := specIn.Close(); err != nil {
		return fmt.Errorf("release the terminal helper: %w", err)
	}

	status, err := io.ReadAll(io.LimitReader(statusOut, 4096))
	if err != nil {
		return fmt.Errorf("wait for the shell: %w", err)
	}

	if len(status) > 0 {
		return fmt.Errorf("become the shell: %s", status)
	}

	return nil
}

// openTerminal makes a pseudo-terminal: slave is the side the shell of the
// user uid runs on, master the side of rayxod.
func openTerminal(uid int, size Size) (master, slave *os.File, err error) {
	// Not blocking, so the runtime can end a read of it when it is closed.
	masterFD, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, &os.PathError{Op: "open", Path: "/dev/ptmx", Err: err}
	}

	master = os.NewFile(uintptr(masterFD), "/dev/ptmx")

	defer func() {
		if err != nil {
			_ = master.Close()
		}
	}()

	if err := unix.IoctlSetPointerInt(masterFD, unix.TIOCSPTLCK, 0); err != nil {
		return nil, nil, fmt.Errorf("unlock the terminal: %w", err)
	}

	number, err := unix.IoctlGetInt(masterFD, unix.TIOCGPTN)
	if err != nil {
		return nil, nil, fmt.Errorf("find the terminal: %w", err)
	}

	if err := unix.IoctlSetWinsize(masterFD, unix.TIOCSWINSZ, winsize(size)); err != nil {
		return nil, nil, fmt.Errorf("size the terminal: %w", err)
	}

	path := "/dev/pts/" + strconv.Itoa(number)

	// Blocking: the shell gets this very file.
	slaveFD, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, &os.PathError{Op: "open", Path: path, Err: err}
	}

	// As sshd does, so programs like screen can open it by its name; the
	// group stays tty.
	if err := unix.Fchown(slaveFD, uid, -1); err != nil {
		_ = unix.Close(slaveFD)

		return nil, nil, fmt.Errorf("give the terminal to the account: %w", err)
	}

	return master, os.NewFile(uintptr(slaveFD), path), nil
}

func winsize(size Size) *unix.Winsize {
	return &unix.Winsize{Row: size.Rows, Col: size.Cols}
}

// shell is a login shell started by Spawner.
type shell struct {
	master *os.File
	cmd    *exec.Cmd
}

func (s *shell) Read(p []byte) (int, error)  { return s.master.Read(p) }
func (s *shell) Write(p []byte) (int, error) { return s.master.Write(p) }
func (s *shell) Hangup() error               { return s.master.Close() }
func (s *shell) Kill()                       { _ = s.cmd.Process.Kill() }

func (s *shell) Resize(size Size) error {
	raw, err := s.master.SyscallConn()
	if err != nil {
		return err
	}

	var resizeErr error

	if err := raw.Control(func(fd uintptr) {
		resizeErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, winsize(size))
	}); err != nil {
		return err
	}

	return resizeErr
}

// Wait returns the exit code of the shell, or like a shell does 128 and the
// signal that ended it.
func (s *shell) Wait() int {
	_ = s.cmd.Wait()

	status, ok := s.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if ok && status.Signaled() {
		return 128 + int(status.Signal())
	}

	return s.cmd.ProcessState.ExitCode()
}

// HelperMain becomes the login shell its spec describes. It only returns when
// that fails, with the exit code.
func HelperMain() int {
	// What it gives up, the thread that becomes the shell must give up.
	runtime.LockOSThread()

	unix.CloseOnExec(specFD)
	unix.CloseOnExec(statusFD)

	err := becomeShell(os.NewFile(specFD, "spec"))

	if _, writeErr := fmt.Fprint(os.NewFile(statusFD, "status"), err); writeErr != nil {
		fmt.Fprintln(os.Stderr, err)
	}

	return 1
}

func becomeShell(input io.Reader) error {
	// Until this arrives, the helper is not in the account's slice yet.
	encoded, err := io.ReadAll(io.LimitReader(input, 64<<10))
	if err != nil {
		return fmt.Errorf("read what to start: %w", err)
	}

	var spec shellSpec
	if err := json.Unmarshal(encoded, &spec); err != nil {
		return fmt.Errorf("read what to start: %w", err)
	}

	if err := spec.validate(); err != nil {
		return err
	}

	unix.Umask(0o022)

	if err := unix.Chroot(spec.Root); err != nil {
		return fmt.Errorf("enter the jail: %w", err)
	}

	if err := unix.Chdir("/"); err != nil {
		return fmt.Errorf("enter the jail: %w", err)
	}

	// These change every thread of the process.
	if err := syscall.Setgroups([]int{}); err != nil {
		return fmt.Errorf("drop the groups: %w", err)
	}

	if err := syscall.Setresgid(spec.GID, spec.GID, spec.GID); err != nil {
		return fmt.Errorf("become the group of %s: %w", spec.User, err)
	}

	if err := syscall.Setresuid(spec.UID, spec.UID, spec.UID); err != nil {
		return fmt.Errorf("become %s: %w", spec.User, err)
	}

	if err := syscall.Setuid(0); err == nil || os.Getuid() != spec.UID || os.Geteuid() != spec.UID {
		return errors.New("could still become root")
	}

	// A session keyring of its own (0: without a name). The one of rayxod
	// would be shared by the terminals of all accounts.
	if _, err := unix.KeyctlInt(unix.KEYCTL_JOIN_SESSION_KEYRING, 0, 0, 0, 0); err != nil && !errors.Is(err, unix.ENOSYS) {
		return fmt.Errorf("leave the agent's keyring: %w", err)
	}

	// Without its home it still gets a shell, in /, to see why.
	_ = unix.Chdir(spec.Home)

	return fmt.Errorf("run %s: %w", shellProgram, syscall.Exec(shellProgram, []string{"-bash"}, spec.environment()))
}
