package files

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMirrorCopiesIntoAnEmptyFolderLeavingOutExcludedPaths(t *testing.T) {
	h, home, _ := newHome(t)

	writeFile(t, filepath.Join(home, "live/index.php"), "<?php // index", 0o644)
	writeFile(t, filepath.Join(home, "live/wp-content/uploads/a.jpg"), "JPEG", 0o600)
	writeFile(t, filepath.Join(home, "live/blog/index.php"), "another site", 0o644)
	writeFile(t, filepath.Join(home, "live/shop/inner/x.txt"), "other website", 0o644)

	if err := os.Symlink("wp-content/uploads/a.jpg", filepath.Join(home, "live/latest.jpg")); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(filepath.Join(home, "live/wp-content"), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(home, "staging"), 0o755); err != nil {
		t.Fatal(err)
	}

	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(home, "live/index.php"), stamp, stamp); err != nil {
		t.Fatal(err)
	}

	result, err := h.Mirror("live", "staging", []string{"blog", "shop/inner"}, false)
	if err != nil {
		t.Fatal(err)
	}

	if result.Copied != 3 || result.Removed != 0 {
		t.Fatalf("result = %+v, want 3 copied (two files and the link)", result)
	}

	if readFile(t, filepath.Join(home, "staging/wp-content/uploads/a.jpg")) != "JPEG" {
		t.Fatal("a nested file was not copied")
	}

	for _, left := range []string{"staging/blog", "staging/shop/inner"} {
		if _, err := os.Lstat(filepath.Join(home, left)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s was copied, but it is left out", left)
		}
	}

	if _, err := os.Stat(filepath.Join(home, "staging/shop")); err != nil {
		t.Error("the folder around a left-out path was not copied")
	}

	for path, mode := range map[string]os.FileMode{"staging/wp-content/uploads/a.jpg": 0o600, "staging/wp-content": 0o750, "staging/index.php": 0o644} {
		if info, _ := os.Stat(filepath.Join(home, path)); info == nil || info.Mode().Perm() != mode {
			t.Errorf("%s does not have mode %o", path, mode)
		}
	}

	if info, _ := os.Stat(filepath.Join(home, "staging/index.php")); info == nil || !info.ModTime().Equal(stamp) {
		t.Error("the copy does not keep the file's time")
	}

	if target, _ := os.Readlink(filepath.Join(home, "staging/latest.jpg")); target != "wp-content/uploads/a.jpg" {
		t.Fatalf("link copied as %q", target)
	}
}

func TestMirrorWithDeleteMakesAnExactCopyButLeavesExcludedPathsAlone(t *testing.T) {
	h, home, _ := newHome(t)

	writeFile(t, filepath.Join(home, "staging/index.php"), "new index", 0o644)
	writeFile(t, filepath.Join(home, "staging/same.txt"), "same", 0o644)
	writeFile(t, filepath.Join(home, "staging/wp-content/plugins/kept/kept.php"), "kept", 0o644)
	writeFile(t, filepath.Join(home, "staging/wp-config.php"), "staging config", 0o600)

	writeFile(t, filepath.Join(home, "live/index.php"), "old index", 0o644)
	writeFile(t, filepath.Join(home, "live/same.txt"), "same", 0o644)
	writeFile(t, filepath.Join(home, "live/wp-content/plugins/removed/removed.php"), "removed", 0o644)
	writeFile(t, filepath.Join(home, "live/wp-content/plugins/kept"), "a file where a folder is now", 0o644)
	writeFile(t, filepath.Join(home, "live/wp-config.php"), "live config", 0o600)
	writeFile(t, filepath.Join(home, "live/blog/index.php"), "another site", 0o644)

	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, same := range []string{"staging/same.txt", "live/same.txt"} {
		if err := os.Chtimes(filepath.Join(home, same), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}

	result, err := h.Mirror("staging", "live", []string{"wp-config.php", "blog"}, true)
	if err != nil {
		t.Fatal(err)
	}

	if result.Kept != 1 || result.Removed != 1 {
		t.Fatalf("result = %+v, want same.txt kept and the removed plugin gone", result)
	}

	checks := map[string]string{
		"live/index.php":                        "new index",
		"live/wp-content/plugins/kept/kept.php": "kept",
		"live/wp-config.php":                    "live config",
		"live/blog/index.php":                   "another site",
	}

	for path, want := range checks {
		if got := readFile(t, filepath.Join(home, path)); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}

	if _, err := os.Lstat(filepath.Join(home, "live/wp-content/plugins/removed")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("what only the destination held was not removed")
	}

	// Mirrored again, nothing changes.
	result, err = h.Mirror("staging", "live", []string{"wp-config.php", "blog"}, true)
	if err != nil || result.Copied != 0 || result.Removed != 0 {
		t.Fatalf("second mirror = %+v, %v; want nothing to do", result, err)
	}
}

func TestMirrorFillsAReadOnlyFolderAndKeepsItsMode(t *testing.T) {
	h, home, _ := newHome(t)

	writeFile(t, filepath.Join(home, "src/locked/a.txt"), "A", 0o644)
	writeFile(t, filepath.Join(home, "dst/locked/old.txt"), "old", 0o644)

	for _, dir := range []string{"src/locked", "dst/locked"} {
		if err := os.Chmod(filepath.Join(home, dir), 0o555); err != nil {
			t.Fatal(err)
		}
	}

	t.Cleanup(func() {
		for _, dir := range []string{"src/locked", "dst/locked"} {
			_ = os.Chmod(filepath.Join(home, dir), 0o755)
		}
	})

	if _, err := h.Mirror("src", "dst", nil, true); err != nil {
		t.Fatal(err)
	}

	if readFile(t, filepath.Join(home, "dst/locked/a.txt")) != "A" {
		t.Fatal("the read-only folder was not filled")
	}

	if info, _ := os.Stat(filepath.Join(home, "dst/locked")); info.Mode().Perm() != 0o555 {
		t.Errorf("mode = %o, want 0555 again", info.Mode().Perm())
	}
}

func TestMirrorStaysInsideTheHome(t *testing.T) {
	h, home, outside := newHome(t)

	writeFile(t, filepath.Join(outside, "secret.txt"), "secret", 0o644)
	writeFile(t, filepath.Join(home, "src/a.txt"), "A", 0o644)

	if err := os.Symlink(outside, filepath.Join(home, "src/escape")); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(home, "away")); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(home, "dst"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := h.Mirror("src", "dst", nil, false); err != nil {
		t.Fatal(err)
	}

	// The link is copied as a link, never followed.
	if info, err := os.Lstat(filepath.Join(home, "dst/escape")); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatal("the link was not copied as a link")
	}

	// A folder outside the home, through a link, is never mirrored into.
	if _, err := h.Mirror("src", "away", nil, true); err == nil {
		t.Fatal("mirrored into a folder outside the home")
	}

	if readFile(t, filepath.Join(outside, "secret.txt")) != "secret" {
		t.Fatal("a file outside the home changed")
	}
}

func TestMirrorParamsAreChecked(t *testing.T) {
	cases := map[string]MirrorParams{
		"empty source":      {Source: "", Destination: "b"},
		"into itself":       {Source: "a", Destination: "a/b"},
		"around itself":     {Source: "a/b", Destination: "a"},
		"climbs out":        {Source: "../a", Destination: "b"},
		"empty excluded":    {Source: "a", Destination: "b", Exclude: []string{""}},
		"excluded climbing": {Source: "a", Destination: "b", Exclude: []string{"../x"}},
	}

	for name, params := range cases {
		if err := params.Check(); err == nil {
			t.Errorf("%s: params accepted", name)
		}
	}

	if err := (MirrorParams{Source: "a", Destination: "ab", Exclude: []string{"x/y"}}).Check(); err != nil {
		t.Fatalf("good params refused: %v", err)
	}
}

func TestExecuteMirror(t *testing.T) {
	_, home, _ := newHome(t)

	writeFile(t, filepath.Join(home, "src/a.txt"), "A", 0o644)

	if err := os.Mkdir(filepath.Join(home, "dst"), 0o755); err != nil {
		t.Fatal(err)
	}

	raw, _ := json.Marshal(MirrorParams{Source: "src", Destination: "dst"})

	out, err := Execute(home, OpMirror, raw, nil)
	if err != nil {
		t.Fatal(err)
	}

	if result, ok := out.(MirrorResult); !ok || result.Copied != 1 {
		t.Fatalf("result = %+v", out)
	}
}
