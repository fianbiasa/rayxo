package clamav

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeClamdscan is a clamdscan that notes every path it is given in the file
// "scanned" and prints a summary. For a home folder with the file .fail it
// ends like one that lost clamd, the first time only when .fail says "once",
// and it finds a virus in one with the file .virus.
const fakeClamdscan = `#!/bin/sh
dir=$(dirname "$0")
infected=0 code=0
for arg; do
	case $arg in
	--config-file=*) cp "${arg#--config-file=}" "$dir/config" ;;
	-*) echo "$arg" >> "$dir/options" ;;
	*)
		echo "$arg" >> "$dir/scanned"
		if [ -e "$arg/.fail" ]; then
			code=2
			echo "ERROR: Communication error" >&2
			[ "$(cat "$arg/.fail")" != once ] || rm "$arg/.fail"
		fi
		if [ -e "$arg/.virus" ]; then
			infected=1
			echo "$arg/.virus: Eicar-Test-Signature FOUND"
		fi
		;;
	esac
done
echo "Infected files: $infected"
[ "$infected" = 0 ] || code=1
exit "$code"
`

// printed is what a scan prints; clamdscan's stdout and stderr come at once.
type printed struct {
	mu   sync.Mutex
	text strings.Builder
}

func (p *printed) Write(content []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.text.Write(content)
}

func (p *printed) String() string {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.text.String()
}

// newHomeScan returns a scan of home folders that hold files, given by their
// path below the folder of the home folders.
func newHomeScan(t *testing.T, files map[string]string) (scan homeScan, dir string, output *printed) {
	t.Helper()

	dir = t.TempDir()
	output = &printed{}
	config := filepath.Join(dir, "clamd.conf")

	write(t, filepath.Join(dir, "clamdscan"), fakeClamdscan)
	write(t, config, "LocalSocket /run/clamav/clamd.ctl\nMaxDirectoryRecursion 15\n")

	for name, content := range files {
		write(t, filepath.Join(dir, "home", name), content)
	}

	return homeScan{
		program:    filepath.Join(dir, "clamdscan"),
		options:    []string{"--config-file=" + config, "--fdpass"},
		home:       filepath.Join(dir, "home"),
		record:     filepath.Join(dir, "scan.json"),
		maxSession: 100,
		stdout:     output,
		stderr:     output,
	}, dir, output
}

func write(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

// scanned returns the paths clamdscan was given, below the home folders.
func scanned(t *testing.T, dir string) []string {
	t.Helper()

	content, err := os.ReadFile(filepath.Join(dir, "scanned"))
	if err != nil {
		t.Fatal(err)
	}

	return strings.Fields(strings.ReplaceAll(string(content), filepath.Join(dir, "home")+"/", ""))
}

func TestEveryHomeFolderIsScannedAlthoughOneFails(t *testing.T) {
	scan, dir, output := newHomeScan(t, map[string]string{
		"budi/index.php": "", "citra/.fail": "always", "dewi/index.php": "", "eka/.fail": "once",
	})

	if err := os.Symlink("/etc", filepath.Join(dir, "home", "link")); err != nil {
		t.Fatal(err)
	}

	if code := scan.run(context.Background()); code != 2 {
		t.Errorf("exit code %d, want 2:\n%s", code, output)
	}

	// Only the two that failed are scanned again.
	if got, want := scanned(t, dir), []string{"budi", "citra", "dewi", "eka", "citra", "eka"}; !slices.Equal(got, want) {
		t.Errorf("scanned %v, want %v", got, want)
	}

	record, err := readRecord(scan.record)
	if err != nil {
		t.Fatal(err)
	}

	if record.StartedAt == 0 || record.FinishedAt < record.StartedAt {
		t.Errorf("wrong times: %+v", record)
	}

	record.StartedAt, record.FinishedAt = 0, 0

	if want := (scanRecord{Accounts: 4, Done: 3, Failed: []scanFailure{{"citra", "Communication error"}}}); !reflect.DeepEqual(record, want) {
		t.Errorf("record = %+v, want %+v", record, want)
	}
}

func TestAScanCountsTheVirusesOfAllHomeFolders(t *testing.T) {
	scan, _, output := newHomeScan(t, map[string]string{"budi/.virus": "", "citra/index.php": "", "dewi/.virus": ""})

	if code := scan.run(context.Background()); code != 1 {
		t.Errorf("exit code %d, want 1:\n%s", code, output)
	}

	if record, err := readRecord(scan.record); err != nil || record.Infected != 2 || record.Done != 3 || len(record.Failed) != 0 {
		t.Errorf("record = %+v, %v", record, err)
	}
}

func TestACleanScanWithoutARecord(t *testing.T) {
	scan, _, output := newHomeScan(t, map[string]string{"budi/index.php": ""})
	record := scan.record
	scan.record = ""

	if code := scan.run(context.Background()); code != 0 {
		t.Errorf("exit code %d, want 0:\n%s", code, output)
	}

	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Errorf("a record was written: %v", err)
	}
}

func TestFoldersAreScannedAtAnyDepth(t *testing.T) {
	scan, dir, output := newHomeScan(t, map[string]string{"budi/index.php": ""})

	if code := scan.run(context.Background()); code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, output)
	}

	// The first value counts, and the rest of clamd's configuration stays.
	config, err := os.ReadFile(filepath.Join(dir, "config"))
	if want := "MaxDirectoryRecursion 0\nLocalSocket /run/clamav/clamd.ctl\nMaxDirectoryRecursion 15\n"; err != nil || string(config) != want {
		t.Errorf("clamdscan's configuration = %q, %v; want %q", config, err, want)
	}

	if options, err := os.ReadFile(filepath.Join(dir, "options")); err != nil || string(options) != "--fdpass\n" {
		t.Errorf("clamdscan's other options = %q, %v", options, err)
	}

	for line := range strings.Lines(output.String()) {
		if strings.Contains(line, "WARNING") {
			t.Errorf("a warning: %s", line)
		}
	}
}

func TestAScanThatCannotStartFails(t *testing.T) {
	missing := func(change func(scan *homeScan)) int {
		scan, _, _ := newHomeScan(t, map[string]string{"budi/index.php": ""})
		change(&scan)

		return scan.run(context.Background())
	}

	for name, change := range map[string]func(scan *homeScan){
		"clamdscan":             func(scan *homeScan) { scan.program += "-gone" },
		"clamd's configuration": func(scan *homeScan) { scan.options[0] += "-gone" },
		"the home folders":      func(scan *homeScan) { scan.home += "-gone" },
	} {
		if code := missing(change); code != 2 {
			t.Errorf("without %s: exit code %d, want 2", name, code)
		}
	}
}

func TestALargeHomeFolderIsScannedInParts(t *testing.T) {
	files := map[string]string{"budi/index.php": "", "budi/domains/loose.txt": ""}

	for index := range 6 {
		name := strconv.Itoa(index) + ".php"
		files["budi/domains/a.example/"+name] = ""
		files["budi/domains/b.example/"+name] = ""
		files["budi/mail/"+name] = ""
	}

	// Its files alone are more than one session may hold.
	for index := range 12 {
		files["budi/domains/sessions/"+strconv.Itoa(index)] = ""
	}

	scan, dir, _ := newHomeScan(t, files)
	scan.maxSession = 10

	if err := os.Symlink("/etc", filepath.Join(dir, "home", "budi", "domains", "link")); err != nil {
		t.Fatal(err)
	}

	scan.run(context.Background())

	want := []string{"budi/domains/a.example", "budi/domains/b.example", "budi/domains/loose.txt", "budi/index.php", "budi/mail"}
	for index := range 12 {
		want = append(want, "budi/domains/sessions/"+strconv.Itoa(index))
	}

	got := scanned(t, dir)
	slices.Sort(got)
	slices.Sort(want)

	if !slices.Equal(got, want) {
		t.Errorf("scanned %v,\nwant %v", got, want)
	}

	if record, err := readRecord(scan.record); err != nil || record.Accounts != 1 || record.Done != 1 {
		t.Errorf("record = %+v, %v", record, err)
	}
}

func TestPathsAreGivenInGroupsThatFitOnACommandLine(t *testing.T) {
	var paths, got []string

	for index := range 5000 {
		paths = append(paths, "/home/budi/"+strings.Repeat("x", 200)+strconv.Itoa(index))
	}

	groups := 0

	for group := range batches(paths) {
		size := 0
		for _, path := range group {
			size += len(path) + 9
		}

		if size > maxArguments || len(group) == 0 {
			t.Errorf("a group of %d paths takes %d bytes", len(group), size)
		}

		groups++
		got = append(got, group...)
	}

	if groups < 2 || !slices.Equal(got, paths) {
		t.Errorf("%d paths in %d groups, want all %d", len(got), groups, len(paths))
	}
}

func TestTheScanCommandNeedsOneFolder(t *testing.T) {
	for _, args := range [][]string{nil, {"--fdpass"}, {"/home", "/srv"}, {"--retry-after=soon", "/home"}} {
		if code := ScanMain(args); code != 2 {
			t.Errorf("ScanMain(%q) = %d, want 2", args, code)
		}
	}
}
