package files

import (
	"archive/tar"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"
)

// How the home of a backup of another panel is copied into a RAYXO backup
// (AddForeignHome): every entry the backup's home holds is copied where a
// rule puts it, or left out for a reason, and counted either way, so a
// copy that loses files says so instead of reporting success. What a copy
// keeps in memory is bounded, whatever the backup holds.

// Why an entry of the home was left out (LeftOut.Reason).
const (
	// LeftUnclaimed: no rule holds it.
	LeftUnclaimed = "unclaimed"
	// LeftOmitted: the rule that holds it leaves it out.
	LeftOmitted = "omitted"
	// LeftCache: a cache Dovecot keeps in a mailbox and makes again.
	LeftCache = "cache"
	// LeftType: it is not a file, folder or link, but a device or a pipe
	// (or a hard link to one).
	LeftType = "type"
	// LeftLink: a hard link to a file the backup does not hold.
	LeftLink = "link"
	// LeftLinkLimit: a hard link past the most one copy takes.
	LeftLinkLimit = "link-limit"
	// LeftName: where its rule puts it would be in the backup's own folder.
	LeftName = "name"
)

const (
	// maxLeftOutGroups bounds the groups of left out entries kept while
	// copying; entries of further groups are counted in one group per
	// reason, with an empty path. maxLeftOutReport bounds those reported.
	maxLeftOutGroups = 1000
	maxLeftOutReport = 200
	// maxHtaccess bounds the .htaccess files read to move PHP settings
	// out of; larger ones are copied as they are. maxHtaccessReport bounds
	// the .htaccess files listed, and maxReportedSettings the names listed
	// for each.
	maxHtaccess         = 1 << 20
	maxHtaccessReport   = 200
	maxReportedSettings = 20
	// maxUserIni bounds a .user.ini held back until the end of the copy
	// (in case PHP settings of an .htaccess that comes later move into
	// it), and maxHeldUserIni and maxHeldUserIniFiles all of them; others
	// are copied straight away.
	maxUserIni          = 64 << 10
	maxHeldUserIni      = 16 << 20
	maxHeldUserIniFiles = 10_000
)

// The bounds of a copy that tests lower.
var (
	// maxPendingLinks bounds the hard links that wait for the second read;
	// further ones are left out.
	maxPendingLinks = 500_000
	// maxMovedSettings bounds the PHP settings moved to .user.ini files in
	// all; further ones go inside <IfModule mod_php.c> instead.
	maxMovedSettings = 10_000
)

// LeftOut is a group of entries of the home a copy left out: those in Path
// (a folder or file of the backup's home; empty for the entries of groups
// past the bound) for one Reason, with the size of their files.
type LeftOut struct {
	Path    string `json:"path"`
	Reason  string `json:"reason"`
	Entries int    `json:"entries"`
	Bytes   int64  `json:"bytes"`
}

// HtaccessChange is an .htaccess file, at Path in the home here, whose PHP
// settings (php_value, php_flag) Apache refuses without mod_php: Moved went
// to .user.ini in its folder, Guarded could not and are now inside
// <IfModule mod_php.c>, where Apache skips them, and PHPOff says it turned
// PHP off (engine off), which PHP-FPM cannot do for a folder: PHP files
// there are refused instead. At most maxReportedSettings names are listed
// in each, the last "…" when there were more.
type HtaccessChange struct {
	Path    string   `json:"path"`
	Moved   []string `json:"moved"`
	Guarded []string `json:"guarded"`
	PHPOff  bool     `json:"php_off"`
}

// homeCopier copies the entries of a home into a backup and accounts for
// each one.
type homeCopier struct {
	out    *BackupWriter
	rules  []HomeRule
	copied HomeCopied
	left   map[leftKey]*LeftOut
	// links are the hard links that wait for the file they link to, by the
	// name of that file in its archive.
	links        map[linkKey][]pendingLink
	pendingLinks int
	// moved are the lines of PHP settings moved out of the .htaccess files
	// of each folder (in the home here), which every .user.ini written
	// there gets; held are the folders' .user.ini files held back until
	// the end; written are the folders whose .user.ini was written, so no
	// more settings can move into it.
	moved      map[string][]string
	movedCount int
	held       map[string]*heldUserIni
	heldBytes  int
	written    map[string]bool
	now        time.Time
}

type leftKey struct{ path, reason string }

// linkKey names a file in the backup: by its name in the backup's archive,
// or in the archive of the home a DirectAdmin backup holds (nested).
type linkKey struct {
	nested bool
	name   string
}

// pendingLink is a hard link of the home, at inner, that becomes a copy of
// the file it links to at target.
type pendingLink struct {
	inner   string
	target  string
	mode    int64
	modTime time.Time
}

// heldUserIni is a .user.ini held back: its header and content, and how it
// counts once written (the size of the backup's file it copies, or a hard
// link's copy).
type heldUserIni struct {
	header  *tar.Header
	content []byte
	read    int64
	link    bool
}

func newHomeCopier(out *BackupWriter, rules []HomeRule) *homeCopier {
	return &homeCopier{
		out:     out,
		rules:   rules,
		copied:  HomeCopied{LeftOut: []LeftOut{}, Htaccess: []HtaccessChange{}, RefusedNames: []string{}},
		left:    map[leftKey]*LeftOut{},
		links:   map[linkKey][]pendingLink{},
		moved:   map[string][]string{},
		held:    map[string]*heldUserIni{},
		written: map[string]bool{},
		now:     time.Now(),
	}
}

// entry copies one entry of the home, at path inner, where the rules put
// it. nested says it comes from the archive of the home inside the backup.
func (c *homeCopier) entry(inner string, header *tar.Header, content io.Reader, nested bool) error {
	size := entrySize(header)
	c.copied.Read++
	c.copied.ReadBytes += size

	rule, found := homeRuleFor(c.rules, inner)

	switch {
	case !found:
		return c.leave(leftGroup(inner), LeftUnclaimed, size)
	case rule.To == "":
		return c.leave(rule.From, LeftOmitted, size)
	case rule.Mail && mailCache(path.Base(inner)):
		return c.leave(leftGroup(inner), LeftCache, size)
	}

	if inner == rule.From && rule.From != rule.To && header.Typeflag == tar.TypeDir {
		c.copied.Folded++

		return nil
	}

	target, ok := entryName(rule.To + strings.TrimPrefix(inner, rule.From))
	if first, _, _ := strings.Cut(target, "/"); !ok || first == BackupFolder {
		return c.leave(leftGroup(inner), LeftName, size)
	}

	entry := &tar.Header{Name: target, Mode: header.Mode & 0o777, ModTime: header.ModTime}

	switch {
	case header.Typeflag == tar.TypeDir:
		entry.Typeflag, entry.Name = tar.TypeDir, target+"/"
	case fileType(header.Typeflag):
		entry.Typeflag, entry.Size = tar.TypeReg, size

		return c.file(entry, content, false)
	case header.Typeflag == tar.TypeSymlink:
		entry.Typeflag, entry.Linkname = tar.TypeSymlink, header.Linkname
	case header.Typeflag == tar.TypeLink:
		return c.hardLink(inner, entry, header.Linkname, nested)
	default:
		return c.leave(leftGroup(inner), LeftType, size)
	}

	return c.write(entry, nil, 0, false)
}

// leave counts an entry of size bytes left out, in the group of the path
// group for reason.
func (c *homeCopier) leave(group, reason string, size int64) error {
	c.copied.Dropped++
	c.copied.DroppedBytes += size

	key := leftKey{path: group, reason: reason}
	if _, known := c.left[key]; !known && len(c.left) >= maxLeftOutGroups {
		key.path = ""
	}

	left := c.left[key]
	if left == nil {
		left = &LeftOut{Path: key.path, Reason: reason}
		c.left[key] = left
	}

	left.Entries++
	left.Bytes += size

	return nil
}

// leftGroup is the folder the entries left out at inner are counted in:
// the folder of a website or a mailbox (domains/<name>/<folder>,
// imap/<domain>/<mailbox>), or else the name at the top of the home.
func leftGroup(inner string) string {
	parts := strings.SplitN(inner, "/", 4)

	switch {
	case parts[0] != "domains" && parts[0] != "imap":
		return parts[0]
	case len(parts) > 3:
		return strings.Join(parts[:3], "/")
	}

	return inner
}

// write copies entry, whose content (for a file) comes from content. It
// counts read bytes of the backup's files as copied, or, for the copy of a
// hard link (which counts none), the link.
func (c *homeCopier) write(entry *tar.Header, content io.Reader, read int64, link bool) error {
	c.copied.Entries++
	c.copied.Disk += diskSize(entry.Typeflag, entry.Size)

	if link {
		c.copied.Links++
		c.copied.LinkBytes += entry.Size
	} else {
		c.copied.Bytes += read
	}

	return c.out.write(entry, content)
}

// file copies a file of the home, or a hard link's copy of one (link). An
// .htaccess may get its PHP settings moved out (see rewriteHtaccess) to the
// .user.ini of its folder.
func (c *homeCopier) file(entry *tar.Header, content io.Reader, link bool) error {
	read := entry.Size
	if link {
		read = 0
	}

	switch path.Base(entry.Name) {
	case ".htaccess":
		if entry.Size <= maxHtaccess {
			return c.htaccess(entry, content, read, link)
		}
	case ".user.ini":
		return c.userIni(entry, content, read, link)
	}

	return c.write(entry, content, read, link)
}

// htaccess copies an .htaccess file, with the PHP settings Apache refuses
// without mod_php taken care of.
func (c *homeCopier) htaccess(entry *tar.Header, content io.Reader, read int64, link bool) error {
	data, err := readEntry(content, entry.Size, entry.Name)
	if err != nil {
		return err
	}

	folder := path.Dir(entry.Name)

	room := maxMovedSettings - c.movedCount
	if c.written[folder] {
		room = 0
	}

	rewrite := rewriteHtaccess(data, room)

	if !rewrite.changed() {
		return c.write(entry, bytes.NewReader(data), read, link)
	}

	if len(rewrite.ini) > 0 {
		c.moved[folder] = append(c.moved[folder], rewrite.ini...)
		c.movedCount += len(rewrite.ini)
	}

	c.copied.HtaccessCount++

	if len(c.copied.Htaccess) < maxHtaccessReport {
		c.copied.Htaccess = append(c.copied.Htaccess, HtaccessChange{
			Path:    entry.Name,
			Moved:   reportedSettings(rewrite.moved),
			Guarded: reportedSettings(rewrite.guarded),
			PHPOff:  rewrite.phpOff,
		})
	}

	entry.Size = int64(len(rewrite.content))

	return c.write(entry, bytes.NewReader(rewrite.content), read, link)
}

// reportedSettings are the first names of settings, copied so they do not
// keep the .htaccess they come from in memory.
func reportedSettings(names []string) []string {
	reported := make([]string, 0, min(len(names), maxReportedSettings+1))

	for i, name := range names {
		if i == maxReportedSettings {
			reported = append(reported, "…")

			break
		}

		reported = append(reported, strings.Clone(name))
	}

	return reported
}

// userIni copies the .user.ini of a folder: with the PHP settings moved out
// of the folder's .htaccess files added when there are any already, or
// held back until the end while there is room, in case some come later.
func (c *homeCopier) userIni(entry *tar.Header, content io.Reader, read int64, link bool) error {
	folder := path.Dir(entry.Name)

	// An archive may hold a name twice, and extracting keeps the last one:
	// one held back already is copied now, before this one.
	if held := c.held[folder]; held != nil {
		delete(c.held, folder)
		c.heldBytes -= len(held.content)

		if err := c.write(held.header, bytes.NewReader(held.content), held.read, held.link); err != nil {
			return err
		}
	}

	size := entry.Size

	if moved := c.moved[folder]; len(moved) > 0 {
		c.written[folder] = true
		extra := movedSettings(moved)
		entry.Size += int64(len(extra))

		return c.write(entry, io.MultiReader(io.LimitReader(content, size), bytes.NewReader(extra)), read, link)
	}

	if size <= maxUserIni && c.heldBytes+int(size) <= maxHeldUserIni && len(c.held) < maxHeldUserIniFiles {
		data, err := readEntry(content, size, entry.Name)
		if err != nil {
			return err
		}

		c.held[folder] = &heldUserIni{header: entry, content: data, read: read, link: link}
		c.heldBytes += len(data)

		return nil
	}

	c.written[folder] = true

	return c.write(entry, content, read, link)
}

// movedSettings are the lines added to a .user.ini for the PHP settings
// moved out of .htaccess files.
func movedSettings(lines []string) []byte {
	return []byte("\n; Moved from .htaccess by the RAYXO import: PHP-FPM does not read php_value and php_flag there.\n" + strings.Join(lines, "\n") + "\n")
}

// readEntry reads the size bytes of the content of the file name.
func readEntry(content io.Reader, size int64, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(content, size))
	if err == nil && int64(len(data)) != size {
		err = io.ErrUnexpectedEOF
	}

	if err != nil {
		return nil, errorf(ReasonInvalid, "the backup is damaged: %s: %v", name, err)
	}

	return data, nil
}

// hardLink notes a hard link of the home, at inner, to the file linked (by
// its name in its archive): it becomes a copy of that file at entry's name
// once the backup is read again (copyLinks).
func (c *homeCopier) hardLink(inner string, entry *tar.Header, linked string, nested bool) error {
	name, ok := entryName(linked)

	switch {
	case !ok:
		return c.leave(leftGroup(inner), LeftLink, 0)
	case c.pendingLinks >= maxPendingLinks:
		return c.leave(leftGroup(inner), LeftLinkLimit, 0)
	}

	key := linkKey{nested: nested, name: name}
	c.links[key] = append(c.links[key], pendingLink{inner: inner, target: entry.Name, mode: entry.Mode, modTime: entry.ModTime})
	c.pendingLinks++

	return nil
}

// copyLinks reads the backup again, from its start, for the files the
// hard links of the home link to, and copies each to the places of its
// links. It stops once it found them all, so only a link to a file the
// backup does not hold (which is left out) makes it read all of it.
func (c *homeCopier) copyLinks(backup io.ReadSeeker, kind string) error {
	if len(c.links) == 0 {
		return nil
	}

	if _, err := backup.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("read the backup again for its hard links: %w", err)
	}

	stream, err := openArchive(backup)
	if err != nil {
		return err
	}

	errFound := errors.New("found")

	visit := func(nested bool) func(string, *tar.Header, io.Reader) error {
		return func(name string, header *tar.Header, content io.Reader) error {
			key := linkKey{nested: nested, name: name}

			links, ok := c.links[key]
			if !ok {
				return nil
			}

			delete(c.links, key)

			if err := c.linkCopies(links, header, content); err != nil {
				return err
			}

			if len(c.links) == 0 {
				return errFound
			}

			return nil
		}
	}

	nestedWanted := false

	for key := range c.links {
		nestedWanted = nestedWanted || key.nested
	}

	err = walkTar(stream.reader, nil, func(name string, header *tar.Header, content io.Reader) error {
		if top, rest, _ := strings.Cut(name, "/"); kind == KindDirectAdmin && top == directAdminMeta && directAdminHomeArchive(rest, header) {
			if !nestedWanted {
				return nil
			}

			return eachNested(content, nil, visit(true))
		}

		return visit(false)(name, header, content)
	})

	found := errors.Is(err, errFound)
	if closed := stream.close(err == nil); err == nil {
		err = closed
	}

	if !found && err != nil {
		return err
	}

	for _, key := range slices.SortedFunc(maps.Keys(c.links), func(a, b linkKey) int { return strings.Compare(a.name, b.name) }) {
		for _, link := range c.links[key] {
			if err := c.leave(leftGroup(link.inner), LeftLink, 0); err != nil {
				return err
			}
		}
	}

	clear(c.links)

	return nil
}

// linkCopies copies the file header (with content) to the places of the
// hard links to it, as files of their own. Several copies need the content
// more than once, so it is kept in a temporary file for them, in the
// writer's TempDir: the disk of the backups, which the writer watches.
func (c *homeCopier) linkCopies(links []pendingLink, header *tar.Header, content io.Reader) error {
	switch {
	case header.Typeflag == tar.TypeSymlink:
		for _, link := range links {
			entry := &tar.Header{Typeflag: tar.TypeSymlink, Name: link.target, Linkname: header.Linkname, Mode: link.mode, ModTime: link.modTime}
			if err := c.write(entry, nil, 0, true); err != nil {
				return err
			}
		}

		return nil
	case !fileType(header.Typeflag):
		for _, link := range links {
			if err := c.leave(leftGroup(link.inner), LeftType, 0); err != nil {
				return err
			}
		}

		return nil
	}

	var spool *os.File

	if len(links) > 1 {
		var err error

		spool, err = os.CreateTemp(c.out.TempDir, ".link-*.tmp")
		if err != nil {
			return fmt.Errorf("copy a hard link: %w", err)
		}

		defer func() {
			_ = spool.Close()
			_ = os.Remove(spool.Name())
		}()

		if _, err := io.Copy(spool, &damagedReader{r: io.LimitReader(content, header.Size)}); err != nil {
			var damaged *damagedError
			if errors.As(err, &damaged) {
				return errorf(ReasonInvalid, "the backup is damaged: %v", damaged.err)
			}

			return fmt.Errorf("copy a hard link: %w", err)
		}
	}

	for _, link := range links {
		source := content

		if spool != nil {
			if _, err := spool.Seek(0, io.SeekStart); err != nil {
				return fmt.Errorf("copy a hard link: %w", err)
			}

			source = spool
		}

		entry := &tar.Header{Typeflag: tar.TypeReg, Name: link.target, Size: header.Size, Mode: link.mode, ModTime: link.modTime}
		if err := c.file(entry, source, true); err != nil {
			return err
		}
	}

	return nil
}

// damagedReader marks the errors of reading the backup, so they are told
// from those of writing.
type damagedReader struct{ r io.Reader }

type damagedError struct{ err error }

func (e *damagedError) Error() string { return e.err.Error() }

func (d *damagedReader) Read(p []byte) (int, error) {
	n, err := d.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = &damagedError{err: err}
	}

	return n, err
}

// finish writes the .user.ini files held back, and those made for PHP
// settings moved out of .htaccess files of a folder without one, then
// checks that every entry read is accounted for.
func (c *homeCopier) finish() error {
	folders := slices.Sorted(maps.Keys(c.held))

	for folder := range c.moved {
		if c.held[folder] == nil && !c.written[folder] {
			folders = append(folders, folder)
		}
	}

	slices.Sort(folders)

	for _, folder := range folders {
		moved := c.moved[folder]

		held := c.held[folder]
		if held == nil {
			content := movedSettings(moved)
			entry := &tar.Header{Typeflag: tar.TypeReg, Name: path.Join(folder, ".user.ini"), Size: int64(len(content)), Mode: 0o644, ModTime: c.now}

			c.copied.Created++
			c.copied.Disk += diskSize(tar.TypeReg, entry.Size)

			if err := c.out.write(entry, bytes.NewReader(content)); err != nil {
				return err
			}

			continue
		}

		content := held.content
		if len(moved) > 0 {
			content = append(slices.Clip(content), movedSettings(moved)...)
		}

		held.header.Size = int64(len(content))

		if err := c.write(held.header, bytes.NewReader(content), held.read, held.link); err != nil {
			return err
		}
	}

	clear(c.held)

	if copied := c.copied; copied.Read != copied.Entries+copied.Folded+copied.Dropped || copied.ReadBytes != copied.Bytes+copied.DroppedBytes {
		return fmt.Errorf("the copy of the home lost track of its entries: %d read (%d bytes), %d copied (%d bytes), %d folded, %d left out (%d bytes)",
			copied.Read, copied.ReadBytes, copied.Entries, copied.Bytes, copied.Folded, copied.Dropped, copied.DroppedBytes)
	}

	return nil
}

// result is what the copy took and left out, the largest groups of left
// out entries first.
func (c *homeCopier) result() HomeCopied {
	copied := c.copied
	copied.LeftOut = make([]LeftOut, 0, len(c.left))

	for _, left := range c.left {
		copied.LeftOut = append(copied.LeftOut, *left)
	}

	slices.SortFunc(copied.LeftOut, func(a, b LeftOut) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(b.Entries, a.Entries), strings.Compare(a.Path, b.Path), strings.Compare(a.Reason, b.Reason))
	})

	if len(copied.LeftOut) > maxLeftOutReport {
		rest := map[string]*LeftOut{}

		for _, left := range copied.LeftOut[maxLeftOutReport:] {
			if rest[left.Reason] == nil {
				rest[left.Reason] = &LeftOut{Reason: left.Reason}
			}

			rest[left.Reason].Entries += left.Entries
			rest[left.Reason].Bytes += left.Bytes
		}

		copied.LeftOut = copied.LeftOut[:maxLeftOutReport]

		for _, reason := range slices.Sorted(maps.Keys(rest)) {
			copied.LeftOut = append(copied.LeftOut, *rest[reason])
		}
	}

	return copied
}
