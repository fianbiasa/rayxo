package files

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// ctxReader fails a read once ctx is done, so reading a foreign backup
// through — decompressing and all — stops when the request's deadline passes
// instead of running on. It wraps the decompressed stream, so even an archive
// that decompresses to far more than it holds is checked as it is read.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}

	return c.r.Read(p)
}

// Backups made by other panels (cPanel, DirectAdmin) become RAYXO backups
// through an import: ReadForeignBackup says which panel made a backup and
// what it holds, CopyForeignDumps hands over the dumps of its databases,
// and AddForeignHome copies the files of its home into a RAYXO backup at
// the places the panel chose. A backup is read whatever it is compressed
// with: gzip, zstd (DirectAdmin's default, through the zstd program) or
// nothing.

const (
	// KindCpanel and KindDirectAdmin are the panels a backup comes from.
	KindCpanel      = "cpanel"
	KindDirectAdmin = "directadmin"

	// maxForeignFile and maxForeignFiles bound one of the small files the
	// panel reads, and all of them.
	maxForeignFile  = 1 << 20
	maxForeignFiles = 32 << 20
	// maxForeignHomeNames bounds the names listed at the top of the home.
	maxForeignHomeNames = 10_000
	// maxForeignFolders bounds the folders of the websites listed, and
	// maxWebFolders the folders with a home page.
	maxForeignFolders = 10_000
	maxWebFolders     = 2_000
	// maxZstdErrors bounds what is kept of what zstd says on failure.
	maxZstdErrors = 4 << 10
	// blockSize is the block of a filesystem, by which the disk space files
	// take is estimated.
	blockSize = 4096
)

// ZstdProgram decompresses zstd. It is Debian's, which the installer puts
// on every server.
var ZstdProgram = "/usr/bin/zstd"

// ForeignInspection is what a backup of another panel holds.
type ForeignInspection struct {
	// Kind is the panel that made it.
	Kind string `json:"kind"`
	// Top is the folder a cPanel backup holds everything in, such as
	// cpmove-<user>; DirectAdmin's have none.
	Top string `json:"top"`
	// Files are the small files the panel reads, by their name in the
	// backup (under Top).
	Files map[string]string `json:"files"`
	// Databases are the dumps it holds.
	Databases []ForeignDump `json:"databases"`
	// Home are the files and folders at the top of the home.
	Home []ForeignHomeEntry `json:"home"`
	// Entries and Bytes are all the files and folders of the home, and
	// the size of its files; Disk is about the disk space they take.
	Entries int   `json:"entries"`
	Bytes   int64 `json:"bytes"`
	Disk    int64 `json:"disk"`
	// Folders are the folders of the websites in a DirectAdmin home,
	// domains/<name> and what each holds right inside it, with the size of
	// their files; at most maxForeignFolders.
	Folders []ForeignHomeEntry `json:"folders"`
	// WebFolders are the folders up to three deep in domains/<name> that
	// hold a home page (index.php, index.html or index.htm), so a website
	// DirectAdmin served from another folder than public_html can be found.
	WebFolders []string `json:"web_folders"`
}

// ForeignDump is the dump of one database.
type ForeignDump struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ForeignHomeEntry is a file or folder at the top of the home, with the
// size of the files in it; for a link of the folders of the websites, also
// what it links to.
type ForeignHomeEntry struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Bytes  int64  `json:"bytes"`
	Target string `json:"target,omitempty"`
}

// HomeRule moves a part of the home of a backup: what is in From (a path
// in the home) goes into To in the RAYXO home; an empty To leaves it out.
// The rule with the longest From that holds a file applies; files no rule
// holds are left out.
type HomeRule struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Mail drops the caches Dovecot keeps in a mailbox (indexes and quota
	// counts): Dovecot here makes them again from the mail itself.
	Mail bool `json:"mail"`
}

// HomeCopied accounts for every entry of the home a copy read: each one was
// copied (Entries), was a folder a rule moved elsewhere whose content was
// copied instead (Folded), or was left out (Dropped, grouped in LeftOut by
// folder and why), so Read = Entries + Folded + Dropped and ReadBytes =
// Bytes + DroppedBytes. Hard links are copied as files of their own (Links,
// LinkBytes on top of Bytes), and Created counts the .user.ini files the
// copy made for PHP settings it moved out of .htaccess (Htaccess lists the
// first of those .htaccess files). Disk is about the disk space the copy
// takes once restored.
//
// Refused counts the entries left out because their names could lead out
// of the home (non-UTF-8, traversal, absolute); they are not read at all.
// RefusedNames are the first maxDroppedNames of those names, quoted so
// non-UTF-8 bytes are safe to show.
type HomeCopied struct {
	Read          int              `json:"read"`
	ReadBytes     int64            `json:"read_bytes"`
	Entries       int              `json:"entries"`
	Bytes         int64            `json:"bytes"`
	Folded        int              `json:"folded"`
	Dropped       int              `json:"dropped"`
	DroppedBytes  int64            `json:"dropped_bytes"`
	LeftOut       []LeftOut        `json:"left_out"`
	Links         int              `json:"links"`
	LinkBytes     int64            `json:"link_bytes"`
	Created       int              `json:"created"`
	Htaccess      []HtaccessChange `json:"htaccess"`
	HtaccessCount int              `json:"htaccess_count"`
	Disk          int64            `json:"disk"`
	Refused       int              `json:"refused"`
	RefusedNames  []string         `json:"refused_names"`
}

// CheckHomeRule reports whether rule only names paths inside the home.
func CheckHomeRule(rule HomeRule) error {
	if name, ok := entryName(rule.From); !ok || name != rule.From {
		return fmt.Errorf("%q is not a path in the home", rule.From)
	}

	if rule.To == "" {
		return nil
	}

	if name, ok := entryName(rule.To); !ok || name != rule.To {
		return fmt.Errorf("%q is not a path in the home", rule.To)
	}

	if top, _, _ := strings.Cut(rule.To, "/"); top == BackupFolder {
		return fmt.Errorf("%q is a folder of the backup itself", rule.To)
	}

	return nil
}

// ReadForeignBackup reads a backup of cPanel or DirectAdmin through.
func ReadForeignBackup(ctx context.Context, backup io.Reader) (ForeignInspection, error) {
	inspection := ForeignInspection{Files: map[string]string{}, Databases: []ForeignDump{}, Home: []ForeignHomeEntry{}, Folders: []ForeignHomeEntry{}, WebFolders: []string{}}

	stream, err := openArchive(backup)
	if err != nil {
		return inspection, err
	}

	inspection.Kind = stream.kind()
	in := &inspector{inspection: &inspection, home: map[string]*ForeignHomeEntry{}, folders: map[string]*ForeignHomeEntry{}, webFolders: map[string]bool{}}
	reader := ctxReader{ctx: ctx, r: stream.reader}

	if inspection.Kind == KindDirectAdmin {
		err = readDirectAdmin(reader, in)
	} else {
		err = readCpanel(reader, in)
	}

	if closed := stream.close(err == nil); err == nil {
		err = closed
	}

	// A read stopped by the deadline is reported as such, not as a damaged
	// backup: the inner tar error only carries the context error's text.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return inspection, ctxErr
	}

	if err != nil {
		return inspection, err
	}

	// What it holds says whether it is one, once it was read through.
	if !in.holdsAccount() {
		return inspection, errorf(ReasonInvalid, "the file is not a cPanel or DirectAdmin backup")
	}

	for _, entry := range in.home {
		inspection.Home = append(inspection.Home, *entry)
	}

	for _, folder := range in.folders {
		inspection.Folders = append(inspection.Folders, *folder)
	}

	byName := func(a, b ForeignHomeEntry) int { return strings.Compare(a.Name, b.Name) }
	slices.SortFunc(inspection.Home, byName)
	slices.SortFunc(inspection.Folders, byName)
	inspection.WebFolders = slices.Sorted(maps.Keys(in.webFolders))

	return inspection, nil
}

// CopyForeignDumps hands the dumps named in want (the database names) of a
// backup of kind to add, in the order the backup holds them. It stops once
// it found them all, and fails when one is missing.
func CopyForeignDumps(backup io.Reader, kind, top string, want []string, add func(name string, content io.Reader) error) error {
	left := map[string]bool{}
	for _, name := range want {
		left[name] = true
	}

	if len(left) == 0 {
		return nil
	}

	stream, err := openArchive(backup)
	if err != nil {
		return err
	}

	errFound := errors.New("found")
	visit := func(name string, header *tar.Header, content io.Reader) error {
		database, ok := cpanelDump(name, header)
		if kind == KindDirectAdmin {
			database, ok = directAdminDump(name, header)
		}

		if !ok || !left[database] {
			return nil
		}

		delete(left, database)

		if err := add(database, content); err != nil {
			return err
		}

		if len(left) == 0 {
			return errFound
		}

		return nil
	}

	if kind == KindDirectAdmin {
		err = walkTar(stream.reader, nil, visit)
	} else {
		err = walkCpanel(stream.reader, &top, nil, visit)
	}

	found := errors.Is(err, errFound)
	if closed := stream.close(err == nil); err == nil {
		err = closed
	}

	switch {
	case found:
		return nil
	case err != nil:
		return err
	case len(left) > 0:
		return errorf(ReasonNotFound, "the backup holds no dump of %s", strings.Join(slices.Sorted(maps.Keys(left)), ", "))
	}

	return nil
}

// AddForeignHome copies the home of a backup of kind into the backup, each
// file where rules put it. A folder a rule moves elsewhere is not copied
// itself, so the one here keeps its own permissions. Hard links are copied
// as files of their own, which takes a second read of the backup when it
// holds any, so backup must be at its start and able to go back to it.
// Every entry read is accounted for in what it returns; one that is not
// fails the copy.
func (b *BackupWriter) AddForeignHome(backup io.ReadSeeker, kind, top string, rules []HomeRule) (HomeCopied, error) {
	c := newHomeCopier(b, rules)

	stream, err := openArchive(backup)
	if err != nil {
		return c.result(), err
	}

	var dropped droppedNames

	if kind == KindDirectAdmin {
		err = c.addDirectAdminHome(stream.reader, &dropped)
	} else {
		err = c.addCpanelHome(stream.reader, top, &dropped)
	}

	if closed := stream.close(err == nil); err == nil {
		err = closed
	}

	if err == nil {
		err = c.copyLinks(backup, kind)
	}

	if err == nil {
		err = c.finish()
	}

	copied := c.result()
	copied.Refused, copied.RefusedNames = dropped.count, dropped.names

	return copied, err
}

// inspector gathers what ReadForeignBackup reports.
type inspector struct {
	inspection *ForeignInspection
	home       map[string]*ForeignHomeEntry
	folders    map[string]*ForeignHomeEntry
	webFolders map[string]bool
	read       int
}

// homeEntry counts the entry at path inner of the home.
func (i *inspector) homeEntry(inner string, header *tar.Header) {
	size := entrySize(header)

	i.inspection.Entries++
	i.inspection.Bytes += size
	i.inspection.Disk += diskSize(header.Typeflag, size)

	top, _, nested := strings.Cut(inner, "/")
	entry := i.home[top]

	if entry == nil && len(i.home) < maxForeignHomeNames {
		entry = &ForeignHomeEntry{Name: top, Type: TypeDirectory}
		i.home[top] = entry
	}

	if entry != nil && !nested {
		entry.Type = foreignEntryType(header.Typeflag)
	}

	if entry != nil {
		entry.Bytes += size
	}

	i.websiteFolder(inner, header, size)
}

// websiteFolder counts the entry at path inner in the folder of a website
// (domains/<name>/...) and what that folder holds right inside it, and
// notes the folder of a home page.
func (i *inspector) websiteFolder(inner string, header *tar.Header, size int64) {
	parts := strings.Split(inner, "/")
	if len(parts) < 2 || parts[0] != "domains" {
		return
	}

	for depth := 2; depth <= min(3, len(parts)); depth++ {
		name := strings.Join(parts[:depth], "/")
		folder := i.folders[name]

		if folder == nil {
			if len(i.folders) >= maxForeignFolders {
				continue
			}

			folder = &ForeignHomeEntry{Name: name, Type: TypeDirectory}
			i.folders[name] = folder
		}

		if depth == len(parts) {
			folder.Type = foreignEntryType(header.Typeflag)

			if header.Typeflag == tar.TypeSymlink && len(header.Linkname) <= MaxPathBytes {
				folder.Target = header.Linkname
			}
		}

		folder.Bytes += size
	}

	// domains/<name>/a/index.php up to domains/<name>/a/b/c/index.php.
	page := slices.Contains([]string{"index.php", "index.html", "index.htm"}, parts[len(parts)-1])
	if page && fileType(header.Typeflag) && len(parts) >= 4 && len(parts) <= 6 && len(i.webFolders) < maxWebFolders {
		i.webFolders[strings.Join(parts[:len(parts)-1], "/")] = true
	}
}

// holdsAccount reports whether the backup read holds what its panel
// knows of an account: cp/<user> for cPanel, backup/user.conf for
// DirectAdmin.
func (i *inspector) holdsAccount() bool {
	if i.inspection.Kind == KindDirectAdmin {
		_, ok := i.inspection.Files[directAdminMeta+"/user.conf"]

		return ok
	}

	for name := range i.inspection.Files {
		if strings.HasPrefix(name, "cp/") {
			return true
		}
	}

	return false
}

func (i *inspector) dump(name string, size int64) {
	i.inspection.Databases = append(i.inspection.Databases, ForeignDump{Name: name, Size: size})
}

// file keeps the small file name, unless it or all of them are too large.
func (i *inspector) file(name string, header *tar.Header, content io.Reader) error {
	if header.Typeflag != tar.TypeReg || header.Size > maxForeignFile || i.read+int(header.Size) > maxForeignFiles {
		return nil
	}

	data, err := io.ReadAll(io.LimitReader(content, maxForeignFile))
	if err != nil {
		return errorf(ReasonInvalid, "the backup is damaged: %v", err)
	}

	i.read += len(data)
	i.inspection.Files[name] = string(data)

	return nil
}

// archive is the tar stream of a backup, decompressed.
type archive struct {
	reader *bufio.Reader
	// close ends the decompression. complete says the stream was read to
	// its end, so a damaged one fails now.
	close func(complete bool) error
}

// openArchive decompresses backup by what it starts with.
func openArchive(backup io.Reader) (*archive, error) {
	buffered := bufio.NewReaderSize(backup, 64<<10)
	magic, _ := buffered.Peek(4)

	switch {
	case bytes.HasPrefix(magic, []byte{0x1f, 0x8b}):
		compressed, err := gzip.NewReader(buffered)
		if err != nil {
			return nil, errorf(ReasonInvalid, "the backup is damaged: %v", err)
		}

		return &archive{reader: bufio.NewReaderSize(compressed, 64<<10), close: func(bool) error { return compressed.Close() }}, nil
	case bytes.Equal(magic, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		return zstdArchive(buffered)
	}

	return &archive{reader: buffered, close: func(bool) error { return nil }}, nil
}

// zstdArchive decompresses source with the zstd program.
func zstdArchive(source io.Reader) (*archive, error) {
	command := exec.Command(ZstdProgram, "-d", "-c", "-q")
	command.Stdin = source

	var stderr headBuffer
	command.Stderr = &stderr

	out, err := command.StdoutPipe()
	if err == nil {
		err = command.Start()
	}

	if err != nil {
		return nil, errorf(ReasonInvalid, "the backup is compressed with zstd, which cannot run here: %v", err)
	}

	return &archive{
		reader: bufio.NewReaderSize(out, 64<<10),
		close: func(complete bool) error {
			if !complete {
				_ = command.Process.Kill()
				_ = command.Wait()

				return nil
			}

			// A tar stream may end before the compressed one does.
			_, _ = io.Copy(io.Discard, out)

			if err := command.Wait(); err != nil {
				return errorf(ReasonInvalid, "the backup is damaged: %s", strings.TrimSpace(stderr.String()))
			}

			return nil
		},
	}, nil
}

// kind is the panel that made the backup, from its first entry: those of
// DirectAdmin start with its folder backup/, those of cPanel have one top
// folder of another name.
func (a *archive) kind() string {
	block, _ := a.reader.Peek(64 << 10)

	header, err := tar.NewReader(bytes.NewReader(block)).Next()
	if err != nil {
		return KindCpanel
	}

	if name, ok := entryName(header.Name); ok && (name == directAdminMeta || strings.HasPrefix(name, directAdminMeta+"/")) {
		return KindDirectAdmin
	}

	return KindCpanel
}

// maxDroppedNames bounds how many names of dropped entries are kept to
// report; the rest are only counted.
const maxDroppedNames = 100

// droppedNames collects the names of archive entries dropped because their
// names could lead out of the target (non-UTF-8, traversal, absolute). It
// keeps at most maxDroppedNames, each quoted with strconv.Quote so non-UTF-8
// bytes are escaped safely, and counts all of them. A nil *droppedNames
// collects nothing, so callers that do not report them pass nil.
type droppedNames struct {
	names []string
	count int
}

func (d *droppedNames) add(name string) {
	if d == nil {
		return
	}

	d.count++

	if len(d.names) < maxDroppedNames {
		d.names = append(d.names, strconv.Quote(name))
	}
}

// walkTar hands every entry of the tar stream to visit, by its cleaned
// name. Entries whose names could lead out are skipped, and their original
// names are collected in dropped (which may be nil).
func walkTar(stream io.Reader, dropped *droppedNames, visit func(name string, header *tar.Header, content io.Reader) error) error {
	reader := tar.NewReader(stream)

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return errorf(ReasonInvalid, "the backup is damaged: %v", err)
		}

		// A PAX global header (git archive writes one) says something of
		// the archive, it is not a file of it.
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}

		name, ok := entryName(header.Name)
		if !ok {
			dropped.add(header.Name)

			continue
		}

		if err := visit(name, header, reader); err != nil {
			return err
		}
	}
}

// homeRuleFor is the rule with the longest From that holds inner.
func homeRuleFor(rules []HomeRule, inner string) (HomeRule, bool) {
	var best HomeRule

	found := false

	for _, rule := range rules {
		if (inner == rule.From || strings.HasPrefix(inner, rule.From+"/")) && (!found || len(rule.From) > len(best.From)) {
			best, found = rule, true
		}
	}

	return best, found
}

// mailCache reports whether name is a cache Dovecot keeps in a mailbox
// and makes again by itself.
func mailCache(name string) bool {
	return strings.HasPrefix(name, "dovecot.index") || strings.HasPrefix(name, "dovecot.list.index") ||
		name == "dovecot.mailbox.log" || name == "dovecot-quota" || name == "maildirsize"
}

func foreignEntryType(flag byte) string {
	switch {
	case flag == tar.TypeDir:
		return TypeDirectory
	case fileType(flag), flag == tar.TypeLink:
		return TypeFile
	case flag == tar.TypeSymlink:
		return TypeLink
	}

	return TypeOther
}

// fileType reports whether an entry of type flag is a file with its
// content in the archive: a regular one, or a sparse one (GNU tar --sparse
// in the old GNU format, which Go reads with its holes filled in), or a
// contiguous one, which is a regular file everywhere but on old Unixes.
func fileType(flag byte) bool {
	return flag == tar.TypeReg || flag == tar.TypeGNUSparse || flag == tar.TypeCont
}

// entrySize is the size of the content of an entry: that of a file, 0 for
// anything else.
func entrySize(header *tar.Header) int64 {
	if fileType(header.Typeflag) {
		return header.Size
	}

	return 0
}

// diskSize is about the disk space an entry of type flag with size bytes
// of content takes: whole blocks for a file, one for a folder, none for a
// link.
func diskSize(flag byte, size int64) int64 {
	switch {
	case flag == tar.TypeDir:
		return blockSize
	case fileType(flag):
		return (size + blockSize - 1) / blockSize * blockSize
	}

	return 0
}

// headBuffer keeps the start of what is written to it.
type headBuffer struct {
	bytes.Buffer
}

func (h *headBuffer) Write(p []byte) (int, error) {
	if room := maxZstdErrors - h.Len(); room > 0 {
		h.Buffer.Write(p[:min(len(p), room)])
	}

	return len(p), nil
}
