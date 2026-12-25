package clamav

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"rayxo/agent/internal/runner"
)

// quarantineOne scans a freshly written infected file and returns its id.
func quarantineOne(t *testing.T, m *Manager, rec *recorder) (string, string) {
	t.Helper()
	home := filepath.Join(m.cfg.HomeDir, "budi")
	victim := filepath.Join(home, "public_html", "x.php")
	if err := os.MkdirAll(filepath.Dir(victim), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("evil"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec.scanOut = []byte(victim + ": Eicar-Test-Signature FOUND\n")
	rec.scanErr = &runner.Error{Program: clamdscanProgram, ExitCode: 1}

	if _, err := m.ScanAndQuarantine(context.Background(), home, sourceOnDemand); err != nil {
		t.Fatalf("ScanAndQuarantine: %v", err)
	}

	entries, err := m.QuarantineList()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1 quarantined, got %d", len(entries))
	}

	return entries[0].ID, victim
}

func TestScanAndQuarantineMovesInfected(t *testing.T) {
	m, rec := newManager(t)
	id, victim := quarantineOne(t, m, rec)

	if _, err := os.Stat(victim); !os.IsNotExist(err) {
		t.Error("infected file should have been moved out of its home")
	}

	entries, _ := m.QuarantineList()
	e := entries[0]
	if e.OriginalPath != victim || e.Virus != "Eicar-Test-Signature" || e.Source != sourceOnDemand {
		t.Errorf("wrong entry: %+v", e)
	}
	if _, err := os.Stat(m.filePath(id)); err != nil {
		t.Errorf("quarantined file missing from the store: %v", err)
	}
}

func TestQuarantineRestorePutsFileBack(t *testing.T) {
	m, rec := newManager(t)
	id, victim := quarantineOne(t, m, rec)

	if err := m.QuarantineRestore(id); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("file not restored to %s: %v", victim, err)
	}
	if _, err := os.Stat(m.sidecarPath(id)); !os.IsNotExist(err) {
		t.Error("sidecar should be gone after restore")
	}

	if entries, _ := m.QuarantineList(); len(entries) != 0 {
		t.Errorf("quarantine should be empty after restore, got %d", len(entries))
	}
}

func TestQuarantineRestoreRefusesOverwrite(t *testing.T) {
	m, rec := newManager(t)
	id, victim := quarantineOne(t, m, rec)

	// Something new is already at the original path.
	if err := os.WriteFile(victim, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := m.QuarantineRestore(id); err == nil {
		t.Error("restore should refuse to overwrite an existing file")
	}
	// The quarantined copy stays put.
	if _, err := os.Stat(m.filePath(id)); err != nil {
		t.Errorf("quarantined file should remain after a refused restore: %v", err)
	}
}

// An account can put a link where a folder was, between the moment a file was
// found and the moment the agent, as root, moves it or puts it back.
func TestQuarantineNeverLeavesTheHomeFolder(t *testing.T) {
	m, rec := newManager(t)
	id, victim := quarantineOne(t, m, rec)
	folder := filepath.Dir(victim)

	outside := filepath.Join(filepath.Dir(m.cfg.HomeDir), "etc")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "passwd"), []byte("root"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, folder); err != nil {
		t.Fatal(err)
	}

	if err := m.QuarantineRestore(id); err == nil {
		t.Error("restored a file through a link out of the home folder")
	}
	if _, err := os.Lstat(filepath.Join(outside, "x.php")); !os.IsNotExist(err) {
		t.Errorf("a file appeared outside the home folder: %v", err)
	}
	if _, err := os.Stat(m.filePath(id)); err != nil {
		t.Errorf("the quarantined file should stay: %v", err)
	}

	if err := m.QuarantineFile(filepath.Join(folder, "passwd"), "Test", SourceMalwareCheck, nil); err == nil {
		t.Error("took a file through a link out of the home folder")
	}
	if _, err := os.Stat(filepath.Join(outside, "passwd")); err != nil {
		t.Errorf("the file outside the home folder is gone: %v", err)
	}

	for _, path := range []string{"/etc/passwd", m.cfg.HomeDir, filepath.Join(m.cfg.HomeDir, "budi"), m.cfg.HomeDir + "/../etc/passwd"} {
		if err := m.QuarantineFile(path, "Test", SourceMalwareCheck, nil); err == nil {
			t.Errorf("took %s", path)
		}
	}
}

func TestQuarantineFileTakesOnlyTheContentThatWasFound(t *testing.T) {
	m, _ := newManager(t)

	path := filepath.Join(m.cfg.HomeDir, "budi", "shell.php")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("cleaned"), 0o640); err != nil {
		t.Fatal(err)
	}

	// Also when only the size or only the content differs.
	for _, was := range []*Content{contentOf("evil"), contentOf("changed"), {SHA256: contentOf("cleaned").SHA256, Size: 3}} {
		if err := m.QuarantineFile(path, "Shell", SourceMalwareCheck, was); !errors.Is(err, ErrFileChanged) {
			t.Fatalf("got %v, want ErrFileChanged", err)
		}
	}
	if left, _ := os.ReadDir(m.storeDir()); slices.ContainsFunc(left, func(e os.DirEntry) bool { return !e.IsDir() }) {
		t.Errorf("the quarantine keeps %v", left)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the changed file should stay: %v", err)
	}

	if err := m.QuarantineFile(path, "Shell", SourceMalwareCheck, contentOf("cleaned")); err != nil {
		t.Fatal(err)
	}

	entries, err := m.QuarantineList()
	if err != nil || len(entries) != 1 || entries[0].Source != SourceMalwareCheck {
		t.Fatalf("got %+v, %v; want only the file taken", entries, err)
	}

	if err := m.QuarantineRestore(entries[0].ID); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("got %v, %v; want the file back with its permissions", info, err)
	}
}

func TestAFileThatCannotBeMovedDoesNotKeepTheOthers(t *testing.T) {
	m, rec := newManager(t)

	folder := filepath.Join(m.cfg.HomeDir, "budi")
	other := filepath.Join(folder, "b.php")
	if err := errors.Join(os.MkdirAll(folder, 0o755), os.WriteFile(other, []byte("evil"), 0o644)); err != nil {
		t.Fatal(err)
	}

	gone := filepath.Join(folder, "a.php")
	rec.scanOut = []byte(gone + ": Shell FOUND\n" + other + ": Shell FOUND\n")

	if _, err := m.ScanAndQuarantine(context.Background(), folder, "on-demand"); err == nil || !strings.Contains(err.Error(), "a.php") {
		t.Errorf("got %v, want the file that could not be moved", err)
	}
	if entries, err := m.QuarantineList(); err != nil || len(entries) != 1 || entries[0].OriginalPath != other {
		t.Errorf("got %+v, %v; want the other file in the quarantine", entries, err)
	}
}

func contentOf(text string) *Content {
	sum := sha256.Sum256([]byte(text))

	return &Content{SHA256: hex.EncodeToString(sum[:]), Size: int64(len(text))}
}

// The quarantine is outside the account's quota: a sparse file that took the
// place of the one that was found must not fill the disk.
func TestQuarantineRefusesAHugeFile(t *testing.T) {
	m, _ := newManager(t)

	path := filepath.Join(m.cfg.HomeDir, "budi", "shell.php")
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte("evil"), 0o644), os.Truncate(path, maxQuarantineSize+1)); err != nil {
		t.Fatal(err)
	}

	if err := m.QuarantineFile(path, "Shell", SourceMalwareCheck, contentOf("evil")); !errors.Is(err, ErrFileChanged) {
		t.Errorf("got %v, want ErrFileChanged", err)
	}
	if err := m.QuarantineFile(path, "Shell", "on-demand", nil); err == nil {
		t.Error("took a file larger than ClamAV can scan")
	}
}

// Without a record of it, the file would be gone from the website and be
// nowhere in the panel.
func TestAFileThatCannotBeRecordedStays(t *testing.T) {
	m, _ := newManager(t)

	path := filepath.Join(m.cfg.HomeDir, "budi", "shell.php")
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte("evil"), 0o644), os.MkdirAll(m.storeDir(), 0o750)); err != nil {
		t.Fatal(err)
	}

	target := m.filePath("aa")
	full := errors.New("disk full")
	if err := m.takeFile(path, target, nil, func() error { return full }); !errors.Is(err, full) {
		t.Errorf("got %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the file is gone: %v", err)
	}
}

func TestAnOriginalPathThatIsNotUTF8IsKeptExactly(t *testing.T) {
	m, _ := newManager(t)
	if err := os.MkdirAll(m.storeDir(), 0o750); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(m.cfg.HomeDir, "budi", "s\xff.php")
	if err := m.writeSidecar(QuarantineEntry{ID: "aa", OriginalPath: path}); err != nil {
		t.Fatal(err)
	}

	if entry, err := m.readEntry("aa"); err != nil || entry.OriginalPath != path {
		t.Errorf("got %q, %v; want %q", entry.OriginalPath, err, path)
	}
}

// A line break in a folder name lets an account write a line into the scan log.
func TestAForgedOriginIsNotBelieved(t *testing.T) {
	staged := filepath.Join(t.TempDir(), "shell.php")
	if err := os.WriteFile(staged, []byte("evil"), 0o644); err != nil {
		t.Fatal(err)
	}

	me, err := user.Current()
	if err != nil || me.Uid == "0" {
		t.Skip("needs an ordinary user")
	}

	if mayBeFrom(staged, "root") {
		t.Error("believed that the file came from another account")
	}
	if !mayBeFrom(staged, me.Username) || !mayBeFrom(staged, "") {
		t.Error("did not believe the file's own account")
	}
}

func TestQuarantineDeleteRemovesEverything(t *testing.T) {
	m, rec := newManager(t)
	id, _ := quarantineOne(t, m, rec)

	if err := m.QuarantineDelete(id); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(m.filePath(id)); !os.IsNotExist(err) {
		t.Error("quarantined file should be gone")
	}
	if _, err := os.Stat(m.sidecarPath(id)); !os.IsNotExist(err) {
		t.Error("sidecar should be gone")
	}
	if entries, _ := m.QuarantineList(); len(entries) != 0 {
		t.Errorf("quarantine should be empty, got %d", len(entries))
	}
}

func TestReconcileImportsStagedWithProvenance(t *testing.T) {
	m, _ := newManager(t)

	// Simulate the scheduled scanner: a moved file in staging and a log that
	// records where it came from.
	if err := os.MkdirAll(m.stagingDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(m.stagingDir(), "x.php")
	if err := os.WriteFile(staged, []byte("evil"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(m.scanLogPath()), 0o750); err != nil {
		t.Fatal(err)
	}
	log := "/home/budi/x.php: Eicar-Test-Signature FOUND\n" +
		"/home/budi/x.php: moved to '" + staged + "'\n"
	if err := os.WriteFile(m.scanLogPath(), []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}

	entries, err := m.QuarantineList()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1 reconciled, got %d", len(entries))
	}
	e := entries[0]
	if e.OriginalPath != "/home/budi/x.php" || e.Owner != "budi" || e.Virus != "Eicar-Test-Signature" || e.Source != sourceScheduled {
		t.Errorf("wrong reconciled entry: %+v", e)
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Error("staged file should have been moved into the store")
	}

	// A second list must not import it again.
	if entries, _ := m.QuarantineList(); len(entries) != 1 {
		t.Errorf("reconcile double-imported: got %d", len(entries))
	}
}

func TestReconcileKeepsUnknownOrigin(t *testing.T) {
	m, _ := newManager(t)
	if err := os.MkdirAll(m.stagingDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	// A staged file with no matching log line.
	if err := os.WriteFile(filepath.Join(m.stagingDir(), "orphan"), []byte("evil"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries, err := m.QuarantineList()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1, got %d", len(entries))
	}
	if entries[0].OriginalPath != "" || entries[0].Virus != "unknown" {
		t.Errorf("unknown-origin entry wrong: %+v", entries[0])
	}
}

func TestReconcileLeavesWhatNoScannerMovedInStaging(t *testing.T) {
	m, _ := newManager(t)

	// The lock file clamdscan keeps in staging while it runs, known by its
	// name even with content, and an empty file no log line accounts for.
	staged := map[string]string{
		".clamav-quarantine-lock.4242.0": "",
		".clamav-quarantine-lock.4243.0": "4243\n",
		"empty":                          "",
	}
	for name, content := range staged {
		stageFile(t, m, name, content)
	}

	entries, err := m.QuarantineList()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("want nothing quarantined, got %+v", entries)
	}

	for name := range staged {
		if _, err := os.Stat(filepath.Join(m.stagingDir(), name)); err != nil {
			t.Errorf("%s should have stayed in staging: %v", name, err)
		}
	}
}

func TestReconcileImportsAnEmptyFileTheLogAccountsFor(t *testing.T) {
	m, _ := newManager(t)

	// A file emptied between its detection and its move is still the one
	// the log names.
	staged := stageFile(t, m, "x.php", "")
	writeScanLog(t, m, "/home/budi/x.php: Eicar-Test-Signature FOUND\n"+
		"/home/budi/x.php: moved to '"+staged+"'\n")

	entries, err := m.QuarantineList()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].OriginalPath != "/home/budi/x.php" || entries[0].Virus != "Eicar-Test-Signature" {
		t.Errorf("want the logged file quarantined with its origin, got %+v", entries)
	}
}

func TestQuarantineListDropsEntriesMadeFromALockFile(t *testing.T) {
	m, _ := newManager(t)
	if err := os.MkdirAll(m.storeDir(), 0o750); err != nil {
		t.Fatal(err)
	}

	// What reconcile made of a lock file before it knew to leave it alone,
	// beside an unknown-origin file with content and an empty file whose
	// origin is known; only the first goes.
	stored := []struct {
		entry   QuarantineEntry
		content string
	}{
		{QuarantineEntry{ID: "aa01", Virus: "unknown", Source: sourceScheduled}, ""},
		{QuarantineEntry{ID: "aa02", Virus: "unknown", Source: sourceScheduled}, "evil"},
		{QuarantineEntry{ID: "aa03", OriginalPath: "/home/budi/x.php", Owner: "budi", Virus: "Eicar-Test-Signature", Source: sourceScheduled}, ""},
	}
	for _, s := range stored {
		if err := os.WriteFile(m.filePath(s.entry.ID), []byte(s.content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := m.writeSidecar(s.entry); err != nil {
			t.Fatal(err)
		}
	}

	entries, err := m.QuarantineList()
	if err != nil {
		t.Fatal(err)
	}

	var ids []string
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	sort.Strings(ids)
	if strings.Join(ids, ",") != "aa02,aa03" {
		t.Errorf("listed %v, want aa02 and aa03", ids)
	}

	for _, path := range []string{m.filePath("aa01"), m.sidecarPath("aa01")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s should be gone (%v)", path, err)
		}
	}
}

func TestOwnerFromPath(t *testing.T) {
	cases := map[string]string{
		"/home/budi/x.php":  "budi",
		"/home/budi":        "budi",
		"/home/budi/a/b/c":  "budi",
		"/etc/passwd":       "",
		"relative/path/x":   "",
		"/var/www/site.com": "",
	}
	for in, want := range cases {
		if got := ownerFromPath(in); got != want {
			t.Errorf("ownerFromPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateIDRejectsTraversal(t *testing.T) {
	for _, bad := range []string{"", "../etc/passwd", "abc/def", "ABCZ", "a.json", strings.Repeat("a", 65)} {
		if validateID(bad) == nil {
			t.Errorf("validateID(%q) should fail", bad)
		}
	}
	if err := validateID("a1b2c3d4e5f6"); err != nil {
		t.Errorf("a valid hex id was rejected: %v", err)
	}
}

// stageFile puts a file in staging, as a scanner would, and returns its path.
func stageFile(t *testing.T, m *Manager, name, content string) string {
	t.Helper()
	if err := os.MkdirAll(m.stagingDir(), 0o750); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(m.stagingDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// writeScanLog writes the scheduled scan's log.
func writeScanLog(t *testing.T, m *Manager, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(m.scanLogPath()), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.scanLogPath(), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
