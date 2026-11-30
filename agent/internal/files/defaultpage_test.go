package files

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// pageOf stands for the default page the agent renders for domain: here
// only its bytes matter.
func pageOf(domain string) string {
	return "<!doctype html>\n<title>" + domain + "</title>\n<h1>" + domain + " is ready</h1>\n"
}

func pagesOf(sites ...string) []DefaultPage {
	pages := make([]DefaultPage, 0, len(sites)/2)
	for i := 0; i < len(sites); i += 2 {
		pages = append(pages, DefaultPage{Folder: sites[i], Page: pageOf(sites[i+1])})
	}

	return pages
}

// leftAside lists the files a removal moved aside and left in home.
func leftAside(t *testing.T, home string) []string {
	t.Helper()

	var found []string

	err := filepath.WalkDir(home, func(path string, _ os.DirEntry, err error) error {
		if err == nil && strings.Contains(filepath.Base(path), ".rayxo-") {
			found = append(found, path)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return found
}

func TestARestoreRemovesTheDefaultPageOnlyBesideTheWebsitesOwnIndex(t *testing.T) {
	h, home, _ := newHome(t)
	sites := filepath.Join(home, "domains")

	for folder, page := range map[string]string{
		"php.test/public_html":    pageOf("php.test"),
		"static.test/public_html": pageOf("static.test"),
		"own.test/public_html":    pageOf("own.test"),
		"none.test/public_html":   pageOf("none.test"),
		"edited.test/public_html": strings.Replace(pageOf("edited.test"), "ready", "READY", 1),
		"shop.test/app/public":    pageOf("shop.test"),
		"real.test/public_html":   pageOf("via.test"),
	} {
		writeFile(t, filepath.Join(sites, folder, "index.html"), page, 0o644)
	}

	// The page itself, through a link: the link is not the page.
	writeFile(t, filepath.Join(sites, "link.test/public_html/page.html"), pageOf("link.test"), 0o644)

	if err := os.Symlink("page.html", filepath.Join(sites, "link.test/public_html/index.html")); err != nil {
		t.Fatal(err)
	}

	// A website whose folder is reached through a link.
	if err := os.Symlink("real.test", filepath.Join(sites, "via.test")); err != nil {
		t.Fatal(err)
	}

	var backup bytes.Buffer

	compressed := gzip.NewWriter(&backup)
	_, _ = compressed.Write(fakeTar(t, []fakeEntry{
		{name: "domains/php.test/public_html/index.php", content: "<?php echo 1;"},
		{name: "domains/static.test/public_html/index.htm", content: "<h1>static</h1>"},
		{name: "domains/own.test/public_html/index.php", content: "<?php echo 2;"},
		{name: "domains/own.test/public_html/index.html", content: "<h1>own</h1>"},
		{name: "domains/none.test/public_html/style.css", content: "body {}"},
		{name: "domains/edited.test/public_html/index.php", content: "<?php echo 3;"},
		{name: "domains/link.test/public_html/index.php", content: "<?php echo 4;"},
		{name: "domains/shop.test/app/public/index.php", content: "<?php echo 5;"},
		{name: "domains/via.test/public_html/index.php", content: "<?php echo 6;"},
	}))
	_ = compressed.Close()

	writeFile(t, filepath.Join(home, "backups/b.tar.gz"), backup.String(), 0o600)

	pages := pagesOf(
		"domains/php.test/public_html", "php.test",
		"domains/static.test/public_html", "static.test",
		"domains/own.test/public_html", "own.test",
		"domains/none.test/public_html", "none.test",
		"domains/edited.test/public_html", "edited.test",
		"domains/link.test/public_html", "link.test",
		"domains/shop.test/app/public", "shop.test",
		"domains/via.test/public_html", "via.test",
	)

	result, err := h.BackupExtract("backups/b.tar.gz", "", nil, []string{"backups"}, pages)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"domains/php.test/public_html", "domains/static.test/public_html", "domains/shop.test/app/public"}
	if !slices.Equal(result.RemovedDefaultPages, want) {
		t.Errorf("removed from %q, want %q", result.RemovedDefaultPages, want)
	}

	for _, folder := range []string{"php.test/public_html", "static.test/public_html", "shop.test/app/public"} {
		if _, err := os.Lstat(filepath.Join(sites, folder, "index.html")); !os.IsNotExist(err) {
			t.Errorf("the default page of %s stayed: %v", folder, err)
		}
	}

	for path, content := range map[string]string{
		"php.test/public_html/index.php":     "<?php echo 1;",
		"static.test/public_html/index.htm":  "<h1>static</h1>",
		"own.test/public_html/index.html":    "<h1>own</h1>",
		"none.test/public_html/index.html":   pageOf("none.test"),
		"edited.test/public_html/index.html": strings.Replace(pageOf("edited.test"), "ready", "READY", 1),
		"link.test/public_html/page.html":    pageOf("link.test"),
		"link.test/public_html/index.html":   pageOf("link.test"),
		"real.test/public_html/index.html":   pageOf("via.test"),
		"real.test/public_html/index.php":    "<?php echo 6;",
	} {
		if got := readFile(t, filepath.Join(sites, path)); got != content {
			t.Errorf("%s = %q, want %q", path, got, content)
		}
	}

	if info, err := os.Lstat(filepath.Join(sites, "link.test/public_html/index.html")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v, %v", info, err)
	}

	if aside := leftAside(t, home); len(aside) != 0 {
		t.Errorf("left aside: %v", aside)
	}
}

// unpackPage restores index.php into domains/budi.test/public_html, whose
// index.html is the default page, as the server's own backups are.
func unpackPage(t *testing.T, h *Home, pages []DefaultPage) ExtractResult {
	t.Helper()

	stream := fakeTar(t, []fakeEntry{{name: "domains/budi.test/public_html/index.php", content: "<?php echo 1;"}})

	result, err := h.BackupUnpack(bytes.NewReader(stream), "", pages)
	if err != nil {
		t.Fatal(err)
	}

	return result
}

func TestARestoreOfTheServersBackupRemovesTheDefaultPageOnlyWhenAsked(t *testing.T) {
	h, home, _ := newHome(t)
	index := filepath.Join(home, "domains/budi.test/public_html/index.html")
	other := filepath.Join(home, "domains/blog.test/public_html/index.html")

	writeFile(t, index, pageOf("budi.test"), 0o644)
	writeFile(t, other, pageOf("blog.test"), 0o644)

	// Without the websites, nothing is removed.
	if result := unpackPage(t, h, nil); result.RemovedDefaultPages != nil || readFile(t, index) != pageOf("budi.test") {
		t.Fatalf("removed %q", result.RemovedDefaultPages)
	}

	// The page of another domain is not this website's.
	if result := unpackPage(t, h, pagesOf("domains/budi.test/public_html", "blog.test")); result.RemovedDefaultPages != nil {
		t.Fatalf("removed %q", result.RemovedDefaultPages)
	}

	result := unpackPage(t, h, pagesOf("domains/budi.test/public_html", "budi.test", "domains/blog.test/public_html", "blog.test"))
	if !slices.Equal(result.RemovedDefaultPages, []string{"domains/budi.test/public_html"}) {
		t.Fatalf("removed %q", result.RemovedDefaultPages)
	}

	if _, err := os.Lstat(index); !os.IsNotExist(err) || readFile(t, other) != pageOf("blog.test") {
		t.Errorf("index.html: %v, blog = %q", err, readFile(t, other))
	}
}

func TestAnIndexWrittenWhileThePageIsRemovedIsKept(t *testing.T) {
	folder := "domains/budi.test/public_html"
	pages := pagesOf(folder, "budi.test")

	for _, race := range []struct {
		name string
		// step and write act as the account's job: when the removal is at
		// step, it writes.
		step  string
		write func(t *testing.T, dir string)
		// index and aside are what then holds index.html and the file
		// moved aside ("" for none).
		index, aside string
		removed      bool
	}{
		{
			name: "a new index.html replaces the page before it is moved aside",
			step: "checked",
			write: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "new.html"), "<h1>new</h1>", 0o644)

				if err := os.Rename(filepath.Join(dir, "new.html"), filepath.Join(dir, "index.html")); err != nil {
					t.Fatal(err)
				}
			},
			index: "<h1>new</h1>",
		},
		{
			name: "the page is written over once moved aside",
			step: "moved",
			write: func(t *testing.T, dir string) {
				writeFile(t, asideIn(t, dir), "<h1>written</h1>", 0o644)
			},
			index: "<h1>written</h1>",
		},
		{
			name: "the page is written over once moved aside, and a new index.html made",
			step: "moved",
			write: func(t *testing.T, dir string) {
				writeFile(t, asideIn(t, dir), "<h1>written</h1>", 0o644)
				writeFile(t, filepath.Join(dir, "index.html"), "<h1>new</h1>", 0o644)
			},
			index: "<h1>new</h1>",
			aside: "<h1>written</h1>",
		},
		{
			name: "a new index.html is made once the page is moved aside",
			step: "moved",
			write: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "index.html"), "<h1>new</h1>", 0o644)
			},
			index:   "<h1>new</h1>",
			removed: true,
		},
	} {
		t.Run(race.name, func(t *testing.T) {
			h, home, _ := newHome(t)
			dir := filepath.Join(home, folder)

			writeFile(t, filepath.Join(dir, "index.html"), pageOf("budi.test"), 0o644)

			h.racing = func(step string) {
				if step == race.step {
					race.write(t, dir)
				}
			}

			result := unpackPage(t, h, pages)

			if removed := result.RemovedDefaultPages != nil; removed != race.removed {
				t.Errorf("removed %q", result.RemovedDefaultPages)
			}

			if got := readFile(t, filepath.Join(dir, "index.html")); got != race.index {
				t.Errorf("index.html = %q, want %q", got, race.index)
			}

			aside := leftAside(t, home)

			switch {
			case race.aside == "" && len(aside) != 0:
				t.Errorf("left aside: %v", aside)
			case race.aside != "" && (len(aside) != 1 || readFile(t, aside[0]) != race.aside):
				t.Errorf("left aside: %v, want one holding %q", aside, race.aside)
			}
		})
	}
}

// asideIn is the file a removal moved index.html aside to in dir.
func asideIn(t *testing.T, dir string) string {
	t.Helper()

	found, err := filepath.Glob(filepath.Join(dir, "index.html.rayxo-*"))
	if err != nil || len(found) != 1 {
		t.Fatalf("moved aside: %v, %v", found, err)
	}

	return found[0]
}

func TestDefaultPagesAreChecked(t *testing.T) {
	for _, pages := range [][]DefaultPage{
		{{Folder: "../domains/budi.test/public_html", Page: "page"}},
		{{Folder: "/home/budi/domains/budi.test/public_html", Page: "page"}},
		{{Folder: ".trash/domains", Page: "page"}},
		{{Folder: "domains/budi.test/public_html", Page: ""}},
		{{Folder: "domains/budi.test/public_html", Page: strings.Repeat("x", maxDefaultPageBytes+1)}},
		slices.Repeat([]DefaultPage{{Folder: "domains/budi.test/public_html", Page: "page"}}, MaxDefaultPages+1),
	} {
		if err := (BackupUnpackParams{DefaultPages: pages}).Check(); err == nil {
			t.Errorf("unpack accepted %.80v", pages)
		}

		if err := (BackupExtractParams{Archive: "backups/b.tar.gz", DefaultPages: pages}).Check(); err == nil {
			t.Errorf("extract accepted %.80v", pages)
		}
	}

	if err := (BackupUnpackParams{DefaultPages: pagesOf("domains/budi.test/public_html", "budi.test")}).Check(); err != nil {
		t.Errorf("refused: %v", err)
	}
}
