package files

import (
	"errors"
	"io/fs"
	"slices"
)

// MaxMirrorExclude bounds the paths one mirror leaves alone.
const MaxMirrorExclude = 100

// MirrorParams are the params of OpMirror: folder Destination is made to
// hold what folder Source holds. The paths in Exclude, relative to both
// folders, are left alone on either side. With Delete, what only the
// destination holds goes too, so it ends up a copy of the source.
type MirrorParams struct {
	Source      string   `json:"source"`
	Destination string   `json:"destination"`
	Exclude     []string `json:"exclude"`
	Delete      bool     `json:"delete"`
}

// Check checks both folders and the paths left alone.
func (p MirrorParams) Check() error {
	for _, folder := range []string{p.Source, p.Destination} {
		if folder == "" {
			return errorf(ReasonInvalid, "a mirror needs two folders inside the home")
		}

		if err := CheckPath(folder); err != nil {
			return err
		}
	}

	if within(p.Source, p.Destination) || within(p.Destination, p.Source) {
		return errorf(ReasonIntoItself, "%s and %s may not be inside one another", p.Source, p.Destination)
	}

	if len(p.Exclude) > MaxMirrorExclude {
		return errorf(ReasonInvalid, "leave out at most %d paths", MaxMirrorExclude)
	}

	for _, excluded := range p.Exclude {
		if excluded == "" {
			return errorf(ReasonInvalid, "a path to leave out may not be empty")
		}

		if err := CheckPath(excluded); err != nil {
			return err
		}
	}

	return nil
}

// MirrorResult is what a mirror did: the files and links it wrote, those
// that were the same already, and what it removed from the destination.
type MirrorResult struct {
	Copied  int `json:"copied"`
	Kept    int `json:"kept"`
	Removed int `json:"removed"`
}

// Mirror makes folder destination hold what folder source holds, apart from
// the paths in exclude (relative to both folders), which stay as they are
// on either side. A file whose size and time are the same on both sides is
// kept; others are written next to their place and renamed over it, so a
// website being mirrored into never serves half a file. Links are copied
// as links; sockets, pipes and devices are left out. With deleteExtra,
// what only the destination holds is removed. Everything happens inside
// the home, as for every operation.
func (h *Home) Mirror(source, destination string, exclude []string, deleteExtra bool) (MirrorResult, error) {
	for _, folder := range []string{source, destination} {
		if err := h.checkSource(folder); err != nil {
			return MirrorResult{}, err
		}

		if err := h.checkFolder(folder); err != nil {
			return MirrorResult{}, err
		}
	}

	m := mirror{home: h, source: source, destination: destination, deleteExtra: deleteExtra, skip: make(map[string]bool, len(exclude))}

	for _, excluded := range exclude {
		m.skip[excluded] = true
	}

	if err := m.folder(""); err != nil {
		return m.result, err
	}

	return m.result, h.syncHome()
}

type mirror struct {
	home        *Home
	source      string
	destination string
	skip        map[string]bool
	deleteExtra bool
	result      MirrorResult
}

// at is the path of rel, relative to the mirrored folders, inside folder.
func at(folder, rel string) string {
	if rel == "" {
		return folder
	}

	return folder + "/" + rel
}

// folder mirrors the folder rel of the source into the same of the
// destination, which exists.
func (m *mirror) folder(rel string) error {
	names, err := m.home.names(at(m.source, rel))
	if err != nil {
		return err
	}

	for _, name := range names {
		if child := join(rel, name); !m.skip[child] {
			if err := m.entry(child); err != nil {
				return err
			}
		}
	}

	if !m.deleteExtra {
		return nil
	}

	existing, err := m.home.names(at(m.destination, rel))
	if err != nil {
		return err
	}

	for _, name := range existing {
		child := join(rel, name)

		if m.skip[child] {
			continue
		}

		if _, found := slices.BinarySearch(names, name); found {
			continue
		}

		if err := m.home.removeAll(at(m.destination, child)); err != nil {
			return err
		}

		m.result.Removed++
	}

	return nil
}

// entry mirrors rel, a file, folder or link of the source.
func (m *mirror) entry(rel string) error {
	src, dst := at(m.source, rel), at(m.destination, rel)

	info, err := m.home.root.Lstat(src)
	if err != nil {
		return fail(err, src)
	}

	current, err := m.home.root.Lstat(dst)
	exists := err == nil

	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail(err, dst)
	}

	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		return m.link(src, dst, current, exists)
	case info.IsDir():
		return m.dir(rel, dst, info, current, exists)
	case info.Mode().IsRegular():
		return m.file(src, dst, info, current, exists)
	}

	// Sockets, pipes and devices are left out.
	return nil
}

func (m *mirror) link(src, dst string, current fs.FileInfo, exists bool) error {
	target, err := m.home.root.Readlink(src)
	if err != nil {
		return fail(err, src)
	}

	if exists && current.Mode()&fs.ModeSymlink != 0 {
		if same, err := m.home.root.Readlink(dst); err == nil && same == target {
			m.result.Kept++

			return nil
		}
	}

	if exists {
		if err := m.home.removeAll(dst); err != nil {
			return err
		}
	}

	if err := m.home.root.Symlink(target, dst); err != nil {
		return fail(err, dst)
	}

	m.result.Copied++

	return nil
}

func (m *mirror) dir(rel, dst string, info, current fs.FileInfo, exists bool) error {
	if exists && !current.IsDir() {
		if err := m.home.removeAll(dst); err != nil {
			return err
		}

		exists = false
	}

	switch {
	case !exists:
		// Writable while it is filled; its own mode comes last.
		if err := m.home.root.Mkdir(dst, 0o700); err != nil {
			return fail(err, dst)
		}
	case current.Mode().Perm()&0o300 != 0o300:
		if err := m.home.root.Chmod(dst, current.Mode().Perm()|0o300); err != nil {
			return fail(err, dst)
		}
	}

	if err := m.folder(rel); err != nil {
		return err
	}

	return fail(m.home.root.Chmod(dst, info.Mode().Perm()), dst)
}

func (m *mirror) file(src, dst string, info, current fs.FileInfo, exists bool) error {
	if exists && current.Mode().IsRegular() && current.Size() == info.Size() && current.ModTime().Equal(info.ModTime()) {
		if current.Mode().Perm() != info.Mode().Perm() {
			if err := m.home.root.Chmod(dst, info.Mode().Perm()); err != nil {
				return fail(err, dst)
			}
		}

		m.result.Kept++

		return nil
	}

	if exists && !current.Mode().IsRegular() {
		if err := m.home.removeAll(dst); err != nil {
			return err
		}
	}

	in, err := m.home.openRegular(src)
	if err != nil {
		return fail(err, src)
	}
	defer in.Close()

	if err := m.home.replaceFile(dst, info.Mode().Perm(), in, false); err != nil {
		return err
	}

	if err := m.home.root.Chtimes(dst, info.ModTime(), info.ModTime()); err != nil {
		return fail(err, dst)
	}

	m.result.Copied++

	return nil
}
