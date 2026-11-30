package files

import (
	"bytes"
	"errors"
	"os"
	"path"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	// MaxDefaultPages bounds the websites one restore looks at.
	MaxDefaultPages = 10_000
	// maxDefaultPageBytes bounds one default page; the agent's is about
	// 630 bytes.
	maxDefaultPageBytes = 4096
	// defaultPageName is the file the agent writes the page as.
	defaultPageName = "index.html"
)

// DefaultPage is the index.html the agent wrote into the new folder of a
// website (see the webserver package): Folder relative to the home, and
// the page itself, byte for byte.
type DefaultPage struct {
	Folder string `json:"folder"`
	Page   string `json:"page"`
}

func checkDefaultPages(pages []DefaultPage) error {
	if len(pages) > MaxDefaultPages {
		return errorf(ReasonInvalid, "name at most %d websites", MaxDefaultPages)
	}

	for _, page := range pages {
		if err := CheckPath(page.Folder); err != nil {
			return err
		}

		if inTrash(page.Folder) {
			return trashError()
		}

		if page.Page == "" || len(page.Page) > maxDefaultPageBytes {
			return errorf(ReasonInvalid, "the default page of %s must be 1 to %d bytes", page.Folder, maxDefaultPageBytes)
		}
	}

	return nil
}

// indexesBrought is what a restore brought into a website's folder: its
// own index.php or index.htm, written as a file, and any index.html at all.
type indexesBrought struct {
	own  bool
	page bool
}

// watchIndexes returns the folders of pages, for an extractor to note the
// index files it brings into them; nil when there are none.
func watchIndexes(pages []DefaultPage) map[string]*indexesBrought {
	if len(pages) == 0 {
		return nil
	}

	watched := make(map[string]*indexesBrought, len(pages))
	for _, page := range pages {
		watched[page.Folder] = &indexesBrought{}
	}

	return watched
}

// sawIndex notes an entry the archive brings to target (relative to the
// home): written tells a file that was written from one only seen.
func (x *extractor) sawIndex(target string, written bool) {
	brought := x.indexes[parent(target)]
	if brought == nil {
		return
	}

	switch path.Base(target) {
	case defaultPageName:
		brought.page = true
	case "index.php", "index.htm":
		brought.own = brought.own || written
	}
}

// removeDefaultPages deletes the default page from each website folder a
// restore brought its own index.php or index.htm into, but no index.html:
// the page would stay beside the website's files, and be shown instead of
// an index.htm (DirectoryIndex puts index.html before it). Only a regular
// file that is the page byte for byte goes (see removeDefaultPage). It
// returns the folders it went from; one it could not check keeps it.
func (h *Home) removeDefaultPages(pages []DefaultPage, brought map[string]*indexesBrought) []string {
	var removed []string

	for _, page := range pages {
		seen := brought[page.Folder]
		if seen == nil || !seen.own || seen.page {
			continue
		}

		if gone, err := h.removeDefaultPage(page.Folder, []byte(page.Page)); err == nil && gone {
			removed = append(removed, page.Folder)
		}
	}

	return removed
}

// removeDefaultPage deletes folder/index.html when it is page. The files
// helper runs as the account, so this is nothing the account could not do;
// what matters is never deleting a file of the account's own. So it never
// follows a link: the folder is opened one name at a time from the home,
// and the file itself without following one. A job of the account may
// write index.html at the same time, so the file is first moved aside
// under a name of its own, then checked again: still the file that was
// read, still the page. Only then is it deleted; otherwise it goes back.
func (h *Home) removeDefaultPage(folder string, page []byte) (bool, error) {
	dir, err := h.openFolder(folder)
	if err != nil {
		return false, err
	}
	defer unix.Close(dir)

	fd, err := unix.Openat(dir, defaultPageName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, err
	}
	defer unix.Close(fd)

	if !holdsPage(fd, page) {
		return false, nil
	}

	h.race("checked")

	aside := defaultPageName + ".rayxo-" + randomHex(8)
	if err := renameNoReplace(dir, defaultPageName, aside); err != nil {
		return false, err
	}

	h.race("moved")

	var opened, moved unix.Stat_t

	err = errors.Join(unix.Fstat(fd, &opened), unix.Fstatat(dir, aside, &moved, unix.AT_SYMLINK_NOFOLLOW))
	if err == nil && opened.Dev == moved.Dev && opened.Ino == moved.Ino && holdsPage(fd, page) {
		if err := unix.Unlinkat(dir, aside, 0); err == nil {
			return true, nil
		}
	}

	// Not the page any more, or it could not go: back to where it was,
	// unless an index.html is there again by now. It then keeps the name
	// it was moved aside to, which says where it came from.
	return false, renameNoReplace(dir, aside, defaultPageName)
}

// openFolder opens folder, relative to the home, one name at a time,
// refusing a link at any of them.
func (h *Home) openFolder(folder string) (int, error) {
	home, err := h.root.Open(".")
	if err != nil {
		return -1, err
	}
	defer home.Close()

	fd := int(home.Fd())

	for i, name := range strings.Split(folder, "/") {
		child, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)

		// The home itself is home's to close.
		if i > 0 {
			unix.Close(fd)
		}

		if err != nil {
			return -1, err
		}

		fd = child
	}

	return fd, nil
}

// holdsPage reports whether the file open as fd is a regular file of the
// account (the agent writes the page as the account) that is page, byte
// for byte.
func holdsPage(fd int, page []byte) bool {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Size != int64(len(page)) || int(stat.Uid) != os.Geteuid() {
		return false
	}

	content := make([]byte, len(page)+1)
	read := 0

	for read < len(content) {
		n, err := unix.Pread(fd, content[read:], int64(read))
		if err != nil {
			return false
		}

		if n == 0 {
			break
		}

		read += n
	}

	return bytes.Equal(content[:read], page)
}

// race lets a test act between the steps of removing a default page, as a
// job of the account writing index.html at that moment would.
func (h *Home) race(step string) {
	if h.racing != nil {
		h.racing(step)
	}
}
