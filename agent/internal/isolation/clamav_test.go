//go:build integration && linux

package isolation

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestTheScheduledScanSkipsSocketsButStillFindsVirusesAndErrors runs the
// command of the scheduled ClamAV scan, rayxo clamav-scan, with clamdscan
// against a clamd of its own. A home folder whose only unscannable files are
// a socket and a FIFO, as programs such as PM2 leave them, must scan clean;
// a virus beside them must still be found and moved to quarantine, and a
// scan that cannot reach clamd must still fail.
func TestTheScheduledScanSkipsSocketsButStillFindsVirusesAndErrors(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	// clamd's AppArmor profile lets it use /tmp, whatever TMPDIR says.
	dir, err := os.MkdirTemp("/tmp", "rayxo-clamav-")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	// One signature, the MD5 of the EICAR test file, loads at once and
	// needs no download.
	database := filepath.Join(dir, "db")
	mustMkdirAll(t, database)
	mustWriteFile(t, filepath.Join(database, "rayxo-test.hdb"), "44d88612fea8a8f36de82e1278abb02f:68:Eicar-Test-Signature\n")

	socket := filepath.Join(dir, "clamd.sock")
	config := filepath.Join(dir, "clamd.conf")
	mustWriteFile(t, config, "LocalSocket "+socket+"\nDatabaseDirectory "+database+"\nForeground yes\n")

	var clamdOutput bytes.Buffer

	clamd := exec.Command("/usr/sbin/clamd", "--config-file="+config)
	clamd.Stdout, clamd.Stderr = &clamdOutput, &clamdOutput

	if err := clamd.Start(); err != nil {
		t.Fatalf("start clamd: %v", err)
	}

	stopped := false
	stopClamd := func() {
		if !stopped {
			stopped = true
			_ = clamd.Process.Kill()
			_ = clamd.Wait()
		}
	}

	t.Cleanup(stopClamd)

	for deadline := time.Now().Add(time.Minute); ; time.Sleep(250 * time.Millisecond) {
		if conn, err := net.Dial("unix", socket); err == nil {
			_ = conn.Close()

			break
		}

		if time.Now().After(deadline) {
			stopClamd()
			t.Fatalf("clamd did not open %s within a minute:\n%s", socket, clamdOutput.String())
		}
	}

	home := filepath.Join(dir, "home", "budi")
	mustMkdirAll(t, filepath.Join(home, ".pm2"))
	mustWriteFile(t, filepath.Join(home, "index.php"), "<?php echo 'hello';\n")

	listener, err := net.Listen("unix", filepath.Join(home, ".pm2", "rpc.sock"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = listener.Close() })

	if err := syscall.Mkfifo(filepath.Join(home, ".pm2", "queue.fifo"), 0o600); err != nil {
		t.Fatal(err)
	}

	staging := filepath.Join(dir, "staging")
	mustMkdirAll(t, staging)

	scan := func() (int, string) {
		t.Helper()

		command := exec.Command("/usr/local/rayxo/bin/rayxo", "clamav-scan", "--config-file="+config,
			"--fdpass", "--multiscan", "--move="+staging, "--log="+filepath.Join(dir, "scan.log"), filepath.Join(dir, "home"))
		output, err := command.CombinedOutput()

		var exitErr *exec.ExitError

		switch {
		case err == nil:
			return 0, string(output)
		case errors.As(err, &exitErr) && exitErr.ExitCode() >= 0:
			return exitErr.ExitCode(), string(output)
		}

		t.Fatalf("run rayxo clamav-scan: %v\n%s", err, output)

		return -1, ""
	}

	code, output := scan()
	if code != 0 || !strings.Contains(output, "RAYXO: the scan counts as clean; its only errors were files that cannot be scanned (sockets, FIFOs or devices): 2\n") {
		t.Fatalf("a scan whose only errors were a socket and a FIFO exited %d, want 0 with both skipped:\n%s", code, output)
	}

	for _, name := range []string{"rpc.sock", "queue.fifo"} {
		if !strings.Contains(output, name+": Not supported file type") {
			t.Errorf("clamdscan did not report %s as unscannable:\n%s", name, output)
		}
	}

	// Built from two parts so that this source and the test binary hold no
	// whole EICAR test file for a scanner to flag.
	infected := filepath.Join(home, "eicar.php")
	mustWriteFile(t, infected, strings.Join([]string{`X5O!P%@AP[4\PZX54(P^)7CC)7}$`, `EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`}, ""))

	// clamd names a signature outside the official databases
	// Eicar-Test-Signature.UNOFFICIAL.
	if code, output := scan(); code != 1 || !strings.Contains(output, "eicar.php: Eicar-Test-Signature") || !strings.Contains(output, " FOUND") {
		t.Fatalf("a scan with a virus exited %d, want 1 with the virus found:\n%s", code, output)
	}

	if _, err := os.Lstat(infected); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the infected file is still in the home folder (%v)", err)
	}

	if entries, err := os.ReadDir(staging); err != nil || len(entries) != 1 {
		t.Errorf("quarantine staging holds %d files (%v), want the infected one", len(entries), err)
	}

	stopClamd()

	if code, output := scan(); code != 2 {
		t.Fatalf("a scan that could not reach clamd exited %d, want 2:\n%s", code, output)
	}
}

// TestTheScheduledScanFailsWhenClamdHangsUp runs rayxo clamav-scan with
// clamdscan against a clamd that hangs up on the session without a reply, as
// one that stops or restarts mid-scan does. clamdscan then leaves the files
// it had not reached unscanned without counting an error for them, so its
// count matches the FIFO it skipped before; the scan must still fail.
func TestTheScheduledScanFailsWhenClamdHangsUp(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	dir, err := os.MkdirTemp("/tmp", "rayxo-clamav-")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	// The clamd closes only its own side, so that clamdscan reads the end of
	// the connection rather than an error, and it reads nothing before: as
	// clamdscan sends file after file without waiting for replies, it fills
	// the connection and waits, so it cannot finish its walk before the
	// hang-up. Then the clamd reads all clamdscan sends until it closes too.
	socket := filepath.Join(dir, "clamd.sock")

	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}

			_ = conn.CloseWrite()
			_, _ = io.Copy(io.Discard, conn)
			_ = conn.Close()
		}
	}()

	config := filepath.Join(dir, "clamd.conf")
	mustWriteFile(t, config, "LocalSocket "+socket+"\n")

	// clamdscan reports a folder's unscannable files while it reads the
	// folder, before it sends clamd any file in it, so it counts the FIFO
	// before it can notice the hang-up; far more files than the connection
	// holds follow.
	home := filepath.Join(dir, "home", "budi")
	mustMkdirAll(t, home)

	if err := syscall.Mkfifo(filepath.Join(home, "queue.fifo"), 0o600); err != nil {
		t.Fatal(err)
	}

	for i := range 2000 {
		mustWriteFile(t, filepath.Join(home, "page-"+strconv.Itoa(i)+".php"), "<?php\n")
	}

	output, err := exec.Command("/usr/local/rayxo/bin/rayxo", "clamav-scan", "--config-file="+config,
		"--fdpass", "--multiscan", filepath.Join(dir, "home")).CombinedOutput()
	t.Logf("rayxo clamav-scan (%v):\n%s", err, output)

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("a scan that clamd hung up on ended with %v, want exit status 2", err)
	}

	// The FIFO is the only error clamdscan counts; only libclamav's line
	// about the walk tells the run from one that merely skipped the FIFO.
	for _, want := range []string{"queue.fifo: Not supported file type\n", "Total errors: 1\n", "LibClamAV Error: File tree walk aborted.\n"} {
		if !strings.Contains(string(output), want) {
			t.Errorf("the output lacks %q", want)
		}
	}

	for _, line := range strings.Split(string(output), "\n") {
		if strings.HasPrefix(line, "ERROR:") {
			t.Errorf("clamdscan reported the hang-up, so this no longer tests a silent one: %q", line)
		}
	}

	if strings.Contains(string(output), "RAYXO:") {
		t.Error("the scan got the clean note")
	}
}

func mustMkdirAll(t *testing.T, path string) {
	t.Helper()

	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
