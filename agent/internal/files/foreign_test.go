package files

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// Synthetic DirectAdmin backups: made up here, entry by entry, so each
// test shows the case it is about.

// fakeEntry is one entry of a backup a test writes.
type fakeEntry struct {
	name    string
	content string
	// typeflag is that of a regular file when zero.
	typeflag byte
	link     string
	// sparse, when set, writes the entry as an old GNU sparse file of
	// sparse bytes whose content is at the end of it.
	sparse int64
	// raw is written as it is, for an archive inside the archive.
	raw []byte
}

func fakeTar(t *testing.T, entries []fakeEntry) []byte {
	t.Helper()

	var stream bytes.Buffer

	writer := tar.NewWriter(&stream)
	modTime := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	for _, entry := range entries {
		if entry.sparse > 0 {
			if err := writer.Flush(); err != nil {
				t.Fatal(err)
			}

			stream.Write(oldGNUSparse(t, entry.name, entry.sparse, entry.content))

			continue
		}

		content := entry.content
		if entry.raw != nil {
			content = string(entry.raw)
		}

		header := &tar.Header{Name: entry.name, Mode: 0o644, ModTime: modTime, Typeflag: entry.typeflag, Linkname: entry.link}

		switch entry.typeflag {
		case 0:
			header.Typeflag, header.Size = tar.TypeReg, int64(len(content))
		case tar.TypeDir:
			header.Name, header.Mode = entry.name+"/", 0o755
		case tar.TypeXGlobalHeader:
			header = &tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": entry.name}}
		}

		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}

		if header.Typeflag == tar.TypeReg {
			if _, err := writer.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return stream.Bytes()
}

// oldGNUSparse is an entry of the old GNU sparse format (GNU tar --sparse
// with --format=gnu), which Go's writer cannot make: a file of size bytes
// that holds data at its end and a hole before it.
func oldGNUSparse(t *testing.T, name string, size int64, data string) []byte {
	t.Helper()

	block := make([]byte, 512)
	octal := func(offset, width int, value int64) {
		copy(block[offset:offset+width], fmt.Sprintf("%0*o\x00", width-1, value))
	}

	copy(block[0:100], name)
	octal(100, 8, 0o644)
	octal(108, 8, 0)
	octal(116, 8, 0)
	octal(124, 12, int64(len(data)))
	octal(136, 12, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Unix())
	block[156] = tar.TypeGNUSparse
	copy(block[257:265], "ustar  \x00")
	// One region of data, at the end; the rest is a hole.
	octal(386, 12, size-int64(len(data)))
	octal(398, 12, int64(len(data)))
	octal(483, 12, size)

	copy(block[148:156], "        ")

	sum := 0
	for _, b := range block {
		sum += int(b)
	}

	copy(block[148:156], fmt.Sprintf("%06o\x00 ", sum))

	padded := make([]byte, (len(data)+511)/512*512)
	copy(padded, data)

	return append(block, padded...)
}

// convertHome copies the home of a backup of kind with rules into a new
// RAYXO backup, and returns what it copied, by name, with what the copy
// reports.
func convertHome(t *testing.T, backup []byte, kind string, rules []HomeRule) (map[string]string, HomeCopied, error) {
	t.Helper()

	var out bytes.Buffer

	writer := NewBackupWriter(&out)
	copied, err := writer.AddForeignHome(bytes.NewReader(backup), kind, "", rules)

	if closed := writer.Close(); err == nil {
		err = closed
	}

	if err != nil {
		return nil, copied, err
	}

	return readBackupEntries(t, out.Bytes()), copied, nil
}

func readBackupEntries(t *testing.T, backup []byte) map[string]string {
	t.Helper()

	compressed, err := gzip.NewReader(bytes.NewReader(backup))
	if err != nil {
		t.Fatal(err)
	}

	entries := map[string]string{}
	reader := tar.NewReader(compressed)

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return entries
		}

		if err != nil {
			t.Fatal(err)
		}

		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}

		switch header.Typeflag {
		case tar.TypeSymlink:
			entries[header.Name] = "-> " + header.Linkname
		default:
			entries[header.Name] = string(content)
		}
	}
}

// accountedFor checks that every entry the copy read is accounted for.
func accountedFor(t *testing.T, copied HomeCopied) {
	t.Helper()

	if copied.Read != copied.Entries+copied.Folded+copied.Dropped || copied.ReadBytes != copied.Bytes+copied.DroppedBytes {
		t.Errorf("not accounted for: %+v", copied)
	}

	entries, size := 0, int64(0)
	for _, left := range copied.LeftOut {
		entries += left.Entries
		size += left.Bytes
	}

	if entries != copied.Dropped || size != copied.DroppedBytes {
		t.Errorf("left out groups %+v do not add up to %d entries, %d bytes", copied.LeftOut, copied.Dropped, copied.DroppedBytes)
	}
}

func leftOut(copied HomeCopied) []string {
	groups := []string{}
	for _, left := range copied.LeftOut {
		groups = append(groups, fmt.Sprintf("%s %s %d %d", left.Reason, left.Path, left.Entries, left.Bytes))
	}

	slices.Sort(groups)

	return groups
}

// laravelBackup is a DirectAdmin backup of a Laravel website whose app
// sits beside public_html, as many are deployed: public_html/index.php
// requires ../laravel/vendor/autoload.php.
func laravelBackup(t *testing.T) []byte {
	t.Helper()

	home := fakeTar(t, []fakeEntry{
		{name: ".bashrc", content: "# shell"},
		{name: ".php", typeflag: tar.TypeDir},
		{name: ".php/php-mail.log", content: "mail log"},
	})

	return fakeTar(t, []fakeEntry{
		{name: "backup", typeflag: tar.TypeDir},
		{name: "backup/user.conf", content: "username=budi\ndomain=budi.test\n"},
		{name: "backup/home.tar", raw: home},
		{name: "domains", typeflag: tar.TypeDir},
		{name: "domains/budi.test", typeflag: tar.TypeDir},
		{name: "domains/budi.test/public_html", typeflag: tar.TypeDir},
		{name: "domains/budi.test/public_html/index.php", content: "<?php require __DIR__.'/../laravel/vendor/autoload.php';"},
		{name: "domains/budi.test/laravel", typeflag: tar.TypeDir},
		{name: "domains/budi.test/laravel/vendor/autoload.php", content: "<?php // autoload"},
		{name: "domains/budi.test/laravel/.env", content: "APP_KEY=x"},
		{name: "domains/budi.test/logs/access.log", content: "old log"},
		{name: "domains/budi.test/stats/index.html", content: "old statistics"},
	})
}

// TestTheAppBesidePublicHtmlIsNotDroppedSilently is the file drop of the
// DirectAdmin import: rules that only take public_html leave the app beside
// it out, and the copy now says so, with its size, instead of nothing.
func TestTheAppBesidePublicHtmlIsNotDroppedSilently(t *testing.T) {
	onlyPublicHTML := []HomeRule{
		{From: "domains/budi.test/public_html", To: "domains/budi.test/public_html"},
		{From: ".bashrc", To: ".bashrc"},
	}

	entries, copied, err := convertHome(t, laravelBackup(t), KindDirectAdmin, onlyPublicHTML)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := entries["domains/budi.test/laravel/vendor/autoload.php"]; ok {
		t.Fatal("no rule took the app, so it is not copied")
	}

	accountedFor(t, copied)

	want := []string{
		"unclaimed .php 2 8",
		"unclaimed domains 1 0",
		"unclaimed domains/budi.test 1 0",
		"unclaimed domains/budi.test/laravel 3 26",
		"unclaimed domains/budi.test/logs 1 7",
		"unclaimed domains/budi.test/stats 1 14",
	}

	if groups := leftOut(copied); !slices.Equal(groups, want) {
		t.Errorf("left out = %v", groups)
	}

	// With the whole of domains/ kept, the app comes along; DirectAdmin's
	// own logs and statistics are left out on purpose, and said so.
	keepDomains := []HomeRule{
		{From: "domains", To: "domains"},
		{From: "domains/budi.test/logs", To: ""},
		{From: "domains/budi.test/stats", To: ""},
		{From: ".bashrc", To: ".bashrc"},
		{From: ".php", To: ""},
	}

	entries, copied, err = convertHome(t, laravelBackup(t), KindDirectAdmin, keepDomains)
	if err != nil {
		t.Fatal(err)
	}

	accountedFor(t, copied)

	for _, name := range []string{"domains/budi.test/laravel/vendor/autoload.php", "domains/budi.test/laravel/.env", "domains/budi.test/public_html/index.php", ".bashrc"} {
		if _, ok := entries[name]; !ok {
			t.Errorf("%s is missing: %v", name, slices.Sorted(maps.Keys(entries)))
		}
	}

	want = []string{"omitted .php 2 8", "omitted domains/budi.test/logs 1 7", "omitted domains/budi.test/stats 1 14"}
	if groups := leftOut(copied); !slices.Equal(groups, want) {
		t.Errorf("left out = %v", groups)
	}

	if copied.Read != 12 || copied.Entries != 8 || copied.Dropped != 4 || copied.Disk == 0 {
		t.Errorf("copied = %+v", copied)
	}
}

func TestHardLinksAreCopiedAsFilesOfTheirOwn(t *testing.T) {
	home := fakeTar(t, []fakeEntry{
		{name: "store/package.js", content: "module.exports = 1;"},
		{name: "app/node_modules/package.js", typeflag: tar.TypeLink, link: "store/package.js"},
	})

	backup := fakeTar(t, []fakeEntry{
		{name: "backup/user.conf", content: "username=budi\n"},
		{name: "backup/home.tar", raw: home},
		{name: "domains/budi.test/public_html/logo.png", content: "PNG"},
		{name: "domains/budi.test/public_html/copy.png", typeflag: tar.TypeLink, link: "domains/budi.test/public_html/logo.png"},
		{name: "domains/budi.test/public_html/again.png", typeflag: tar.TypeLink, link: "./domains/budi.test/public_html/logo.png"},
		{name: "domains/budi.test/public_html/gone.png", typeflag: tar.TypeLink, link: "domains/elsewhere/gone.png"},
		{name: "domains/budi.test/public_html/old.png", typeflag: tar.TypeLink, link: "domains/budi.test/logs/old.png"},
		{name: "domains/budi.test/logs/old.png", content: "OLD"},
	})

	rules := []HomeRule{{From: "domains", To: "domains"}, {From: "domains/budi.test/logs", To: ""}, {From: "store", To: "store"}, {From: "app", To: "app"}}

	entries, copied, err := convertHome(t, backup, KindDirectAdmin, rules)
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		"domains/budi.test/public_html/copy.png":  "PNG",
		"domains/budi.test/public_html/again.png": "PNG",
		// The file a link links to may itself be left out.
		"domains/budi.test/public_html/old.png": "OLD",
		"app/node_modules/package.js":           "module.exports = 1;",
		"store/package.js":                      "module.exports = 1;",
	} {
		if entries[name] != want {
			t.Errorf("%s = %q, want %q", name, entries[name], want)
		}
	}

	if _, ok := entries["domains/budi.test/public_html/gone.png"]; ok {
		t.Error("a link to a file the backup does not hold cannot be copied")
	}

	accountedFor(t, copied)

	if copied.Links != 4 || copied.LinkBytes != 3+3+3+19 {
		t.Errorf("links = %d, %d bytes", copied.Links, copied.LinkBytes)
	}

	want := []string{"link domains/budi.test/public_html 1 0", "omitted domains/budi.test/logs 1 3"}
	if groups := leftOut(copied); !slices.Equal(groups, want) {
		t.Errorf("left out = %v", groups)
	}
}

func TestSparseFilesAndOtherKindsOfEntries(t *testing.T) {
	backup := fakeTar(t, []fakeEntry{
		{name: "backup/user.conf", content: "username=budi\n"},
		{name: "domains/budi.test/public_html/index.html", content: "home"},
		{name: "domains/budi.test/public_html/disk.img", sparse: 3000, content: "END"},
		{name: "domains/budi.test/public_html/pipe", typeflag: tar.TypeFifo},
		{name: "domains/budi.test/public_html/tty", typeflag: tar.TypeChar},
		{name: "pax_global_header", typeflag: tar.TypeXGlobalHeader},
	})

	entries, copied, err := convertHome(t, backup, KindDirectAdmin, []HomeRule{{From: "domains", To: "domains"}})
	if err != nil {
		t.Fatal(err)
	}

	image := entries["domains/budi.test/public_html/disk.img"]
	if len(image) != 3000 || !strings.HasSuffix(image, "END") || strings.Trim(image[:2997], "\x00") != "" {
		t.Errorf("the sparse file is %d bytes: %q", len(image), image[max(0, len(image)-8):])
	}

	accountedFor(t, copied)

	want := []string{"type domains/budi.test/public_html 2 0"}
	if groups := leftOut(copied); !slices.Equal(groups, want) {
		t.Errorf("left out = %v", groups)
	}
}

func TestPHPSettingsOfHtaccessMoveToUserIni(t *testing.T) {
	bare := "RewriteEngine On\nphp_value memory_limit 256M\nphp_flag display_errors off\n<IfModule mod_php7.c>\n  php_value upload_max_filesize 64M\n</IfModule>\n"

	backup := fakeTar(t, []fakeEntry{
		{name: "backup/user.conf", content: "username=budi\n"},
		// A .user.ini that comes before the .htaccess is held back.
		{name: "domains/budi.test/public_html/.user.ini", content: "max_execution_time = 60"},
		{name: "domains/budi.test/public_html/.htaccess", content: bare},
		// One that comes after gets the settings added as it is copied.
		{name: "domains/budi.test/public_html/shop/.htaccess", content: "php_value post_max_size \"64M\"\r\n"},
		{name: "domains/budi.test/public_html/shop/.user.ini", content: "; shop\n"},
		// Without one, the import makes one.
		{name: "domains/budi.test/public_html/blog/.htaccess", content: "php_value error_reporting \"E_ALL & ~E_NOTICE\"\nphp_value include_path \"${HOME}/lib\"\n"},
		// Guarded lines and other .htaccess files stay as they are.
		{name: "domains/budi.test/public_html/safe/.htaccess", content: "<IfModule php_module>\nphp_value memory_limit 1G\n</IfModule>\n"},
	})

	entries, copied, err := convertHome(t, backup, KindDirectAdmin, []HomeRule{{From: "domains", To: "domains"}})
	if err != nil {
		t.Fatal(err)
	}

	accountedFor(t, copied)

	root := "domains/budi.test/public_html/"
	moved := "; Moved from .htaccess by the RAYXO import: PHP-FPM does not read php_value and php_flag there.\n"
	wantHtaccess := "RewriteEngine On\n# Moved to .user.ini by the RAYXO import: php_value memory_limit 256M\n# Moved to .user.ini by the RAYXO import: php_flag display_errors off\n<IfModule mod_php7.c>\n  php_value upload_max_filesize 64M\n</IfModule>\n"

	for name, want := range map[string]string{
		".htaccess":      wantHtaccess,
		".user.ini":      "max_execution_time = 60\n" + moved + "memory_limit = 256M\ndisplay_errors = Off\n",
		"shop/.htaccess": "# Moved to .user.ini by the RAYXO import: php_value post_max_size \"64M\"\r\n",
		"shop/.user.ini": "; shop\n\n" + moved + "post_max_size = 64M\n",
		"blog/.htaccess": "# Moved to .user.ini by the RAYXO import: php_value error_reporting \"E_ALL & ~E_NOTICE\"\n<IfModule mod_php.c>\nphp_value include_path \"${HOME}/lib\"\n</IfModule>\n",
		"blog/.user.ini": "\n" + moved + "error_reporting = \"E_ALL & ~E_NOTICE\"\n",
		"safe/.htaccess": "<IfModule php_module>\nphp_value memory_limit 1G\n</IfModule>\n",
	} {
		if entries[root+name] != want {
			t.Errorf("%s =\n%q\nwant\n%q", name, entries[root+name], want)
		}
	}

	if copied.HtaccessCount != 3 || copied.Created != 1 {
		t.Errorf("htaccess = %d, created = %d", copied.HtaccessCount, copied.Created)
	}

	changes := []string{}
	for _, change := range copied.Htaccess {
		changes = append(changes, fmt.Sprintf("%s moved=%v guarded=%v", change.Path, change.Moved, change.Guarded))
	}

	want := []string{
		root + ".htaccess moved=[memory_limit display_errors] guarded=[]",
		root + "shop/.htaccess moved=[post_max_size] guarded=[]",
		root + "blog/.htaccess moved=[error_reporting] guarded=[include_path]",
	}

	if !slices.Equal(changes, want) {
		t.Errorf("changes = %v", changes)
	}
}

// TestPHPSettingsSurviveOddArchives covers what an archive may hold beyond
// one file per name: a .user.ini twice, .htaccess and .user.ini files that
// are hard links, and more settings or hard links than a copy keeps.
func TestPHPSettingsSurviveOddArchives(t *testing.T) {
	moved := "\n; Moved from .htaccess by the RAYXO import: PHP-FPM does not read php_value and php_flag there.\n"
	root := "domains/budi.test/public_html/"

	backup := fakeTar(t, []fakeEntry{
		{name: "backup/user.conf", content: "username=budi\n"},
		// The .htaccess comes first, then its folder's .user.ini twice:
		// extracting keeps the last one, which must have the setting too.
		{name: root + ".htaccess", content: "php_value memory_limit 256M\n"},
		{name: root + ".user.ini", content: "; first\n"},
		{name: root + ".user.ini", content: "; second\n"},
		// Hard links to an .htaccess and to a .user.ini.
		{name: root + "shop/.htaccess.orig", content: "php_flag display_errors on\n"},
		{name: root + "shop/.htaccess", typeflag: tar.TypeLink, link: root + "shop/.htaccess.orig"},
		{name: root + "base.ini", content: "; base\n"},
		{name: root + "blog/.user.ini", typeflag: tar.TypeLink, link: root + "base.ini"},
		{name: root + "blog/.htaccess", content: "php_value upload_max_filesize 64M\n"},
		// A hard link to a pipe.
		{name: root + "fifo", typeflag: tar.TypeFifo},
		{name: root + "fifo-link", typeflag: tar.TypeLink, link: root + "fifo"},
	})

	entries, copied, err := convertHome(t, backup, KindDirectAdmin, []HomeRule{{From: "domains", To: "domains"}})
	if err != nil {
		t.Fatal(err)
	}

	accountedFor(t, copied)

	for name, want := range map[string]string{
		".user.ini":      "; second\n" + moved + "memory_limit = 256M\n",
		"shop/.htaccess": "# Moved to .user.ini by the RAYXO import: php_flag display_errors on\n",
		"shop/.user.ini": moved + "display_errors = On\n",
		"blog/.user.ini": "; base\n" + moved + "upload_max_filesize = 64M\n",
	} {
		if entries[root+name] != want {
			t.Errorf("%s =\n%q\nwant\n%q", name, entries[root+name], want)
		}
	}

	if groups := leftOut(copied); !slices.Equal(groups, []string{"type domains/budi.test/public_html 2 0"}) {
		t.Errorf("left out = %v", groups)
	}

	// Past the bounds: hard links are left out for that reason, and PHP
	// settings go inside <IfModule mod_php.c>.
	defer func(links, settings int) { maxPendingLinks, maxMovedSettings = links, settings }(maxPendingLinks, maxMovedSettings)

	maxPendingLinks, maxMovedSettings = 1, 1

	backup = fakeTar(t, []fakeEntry{
		{name: "backup/user.conf", content: "username=budi\n"},
		{name: root + "a.txt", content: "a"},
		{name: root + "b.txt", typeflag: tar.TypeLink, link: root + "a.txt"},
		{name: root + "c.txt", typeflag: tar.TypeLink, link: root + "a.txt"},
		{name: root + ".htaccess", content: "php_value memory_limit 256M\n"},
		{name: root + "shop/.htaccess", content: "php_value memory_limit 512M\n"},
	})

	entries, copied, err = convertHome(t, backup, KindDirectAdmin, []HomeRule{{From: "domains", To: "domains"}})
	if err != nil {
		t.Fatal(err)
	}

	accountedFor(t, copied)

	if entries[root+"b.txt"] != "a" || entries[root+"shop/.htaccess"] != "<IfModule mod_php.c>\nphp_value memory_limit 512M\n</IfModule>\n" {
		t.Errorf("entries = %q, %q", entries[root+"b.txt"], entries[root+"shop/.htaccess"])
	}

	if groups := leftOut(copied); !slices.Equal(groups, []string{"link-limit domains/budi.test/public_html 1 0"}) {
		t.Errorf("left out = %v", groups)
	}
}

func TestRewriteHtaccess(t *testing.T) {
	deny := "<FilesMatch \"(?i)\\.(php[0-9]?|phtml|phar)$\">\n    Require all denied\n</FilesMatch>\n"

	for name, test := range map[string]struct {
		in, out string
		room    int
		ini     []string
		phpOff  bool
	}{
		"nothing to do": {
			in: "RewriteEngine On\nRewriteRule ^ index.php [L]\n", out: "RewriteEngine On\nRewriteRule ^ index.php [L]\n", room: 10,
		},
		// PHP-FPM has no engine setting: a folder that turned PHP off keeps
		// its scripts from running by refusing them, even without room.
		"engine off refuses PHP files": {
			in:     "php_flag engine off\nOptions -Indexes\n",
			out:    "# PHP-FPM cannot turn PHP off for a folder, so the RAYXO import refuses PHP files here instead: php_flag engine off\n" + deny + "Options -Indexes\n",
			phpOff: true,
		},
		"a negated guard runs its lines": {
			in:   "<IfModule !mod_php7.c>\nphp_value engine 0\nphp_flag log_errors on\n</IfModule>\n",
			out:  "<IfModule !mod_php7.c>\n# PHP-FPM cannot turn PHP off for a folder, so the RAYXO import refuses PHP files here instead: php_value engine 0\n" + deny + "# Moved to .user.ini by the RAYXO import: php_flag log_errors on\n</IfModule>\n",
			room: 10, ini: []string{"log_errors = On"}, phpOff: true,
		},
		"another module is no guard": {
			in:   "<IfModule mod_rewrite.c>\n  PHP_VALUE max_input_vars 3000\n</IfModule>",
			out:  "<IfModule mod_rewrite.c>\n# Moved to .user.ini by the RAYXO import:   PHP_VALUE max_input_vars 3000\n</IfModule>",
			room: 10, ini: []string{"max_input_vars = 3000"},
		},
		"lsapi, suphp and mod_php guard": {
			in: "<IfModule lsapi_module>\nphp_value a 1\n</IfModule>\n<IfModule mod_suphp.c>\nphp_value b 2\n</IfModule>\n<IfModule mod_php7.c>\nphp_flag engine off\n</IfModule>\n", room: 10,
			out: "<IfModule lsapi_module>\nphp_value a 1\n</IfModule>\n<IfModule mod_suphp.c>\nphp_value b 2\n</IfModule>\n<IfModule mod_php7.c>\nphp_flag engine off\n</IfModule>\n",
		},
		"no room in .user.ini": {
			in: "php_value memory_limit 512M", out: "<IfModule mod_php.c>\nphp_value memory_limit 512M\n</IfModule>",
		},
		"room for one": {
			in:   "php_value memory_limit 512M\nphp_value max_input_vars 5000\n",
			out:  "# Moved to .user.ini by the RAYXO import: php_value memory_limit 512M\n<IfModule mod_php.c>\nphp_value max_input_vars 5000\n</IfModule>\n",
			room: 1, ini: []string{"memory_limit = 512M"},
		},
		"a flag that is neither on nor off": {
			in: "php_flag short_open_tag maybe\n", out: "<IfModule mod_php.c>\nphp_flag short_open_tag maybe\n</IfModule>\n", room: 10,
		},
		"a value with a quote": {
			in: "php_value auto_prepend_file '/x\"y.php'\n", out: "<IfModule mod_php.c>\nphp_value auto_prepend_file '/x\"y.php'\n</IfModule>\n", room: 10,
		},
		"a missing value": {
			in: "php_value memory_limit\n", out: "<IfModule mod_php.c>\nphp_value memory_limit\n</IfModule>\n", room: 10,
		},
	} {
		t.Run(name, func(t *testing.T) {
			rewrite := rewriteHtaccess([]byte(test.in), test.room)

			if rewrite.phpOff != test.phpOff {
				t.Errorf("phpOff = %v", rewrite.phpOff)
			}

			if string(rewrite.content) != test.out {
				t.Errorf("content =\n%q\nwant\n%q", rewrite.content, test.out)
			}

			if !slices.Equal(rewrite.ini, test.ini) {
				t.Errorf("ini = %q, want %q", rewrite.ini, test.ini)
			}
		})
	}
}

func TestADirectAdminInspectionFindsTheWebsiteFolders(t *testing.T) {
	home := fakeTar(t, []fakeEntry{{name: ".bashrc", content: "# shell"}})

	backup := fakeTar(t, []fakeEntry{
		{name: "backup", typeflag: tar.TypeDir},
		{name: "backup/user.conf", content: "username=budi\ndomain=budi.test\n"},
		{name: "backup/user.usage", content: "quota=10794.2\ninode=160076\n"},
		{name: "backup/home.tar", raw: home},
		{name: "domains/budi.test/app/artisan", content: "#!/usr/bin/env php"},
		{name: "domains/budi.test/app/public/index.php", content: "<?php"},
		{name: "domains/budi.test/app/vendor/pkg/src/deep/index.php", content: "<?php"},
		{name: "domains/budi.test/private_html", typeflag: tar.TypeSymlink, link: "./public_html"},
		{name: "domains/blog.budi.test/public_html/index.html", content: "blog"},
		{name: "domains/budi.test/index.php", content: "<?php"},
	})

	inspection, err := ReadForeignBackup(context.Background(), bytes.NewReader(backup))
	if err != nil {
		t.Fatal(err)
	}

	if inspection.Files["backup/user.usage"] != "quota=10794.2\ninode=160076\n" {
		t.Errorf("user.usage is not read: %v", inspection.Files)
	}

	if !slices.Equal(inspection.WebFolders, []string{"domains/blog.budi.test/public_html", "domains/budi.test/app/public"}) {
		t.Errorf("web folders = %v", inspection.WebFolders)
	}

	folders := []string{}
	for _, folder := range inspection.Folders {
		folders = append(folders, fmt.Sprintf("%s:%s:%d%s", folder.Name, folder.Type, folder.Bytes, folder.Target))
	}

	want := []string{
		"domains/blog.budi.test:directory:4", "domains/blog.budi.test/public_html:directory:4",
		"domains/budi.test:directory:33", "domains/budi.test/app:directory:28", "domains/budi.test/index.php:file:5", "domains/budi.test/private_html:link:0./public_html",
	}

	if !slices.Equal(folders, want) {
		t.Errorf("folders = %v", folders)
	}

	if inspection.Entries != 7 || inspection.Bytes != 44 || inspection.Disk != 6*blockSize {
		t.Errorf("entries = %d, bytes = %d, disk = %d", inspection.Entries, inspection.Bytes, inspection.Disk)
	}
}
