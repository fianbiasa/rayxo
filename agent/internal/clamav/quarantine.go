package clamav

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// QuarantineEntry is one infected file held in quarantine. Owner and
// OriginalPath can be empty when a file reached quarantine through on-access or
// scheduled scanning and its origin could not be recovered from the scan log.
type QuarantineEntry struct {
	ID           string `json:"id"`
	OriginalPath string `json:"original_path"`
	// RawPath is OriginalPath when that is not valid UTF-8, which a file name
	// may be but JSON cannot hold; it is only kept in the sidecar.
	RawPath       []byte `json:"raw_path,omitempty"`
	Owner         string `json:"owner"`
	Virus         string `json:"virus"`
	QuarantinedAt string `json:"quarantined_at"` // RFC3339
	Source        string `json:"source"`         // on-demand | scheduled | on-access | restore | malware-check
}

func (m *Manager) storeDir() string   { return m.cfg.QuarantineDir }
func (m *Manager) stagingDir() string { return filepath.Join(m.cfg.QuarantineDir, stagingName) }
func (m *Manager) scanLogPath() string {
	return filepath.Join(m.cfg.QuarantineDir, logsName, "scan.log")
}
func (m *Manager) onAccessLogPath() string {
	return filepath.Join(m.cfg.QuarantineDir, logsName, "onaccess.log")
}
func (m *Manager) sidecarPath(id string) string { return filepath.Join(m.storeDir(), id+".json") }
func (m *Manager) filePath(id string) string    { return filepath.Join(m.storeDir(), id) }

// ScanAndQuarantine scans path, moves every infected file into quarantine with
// its provenance, and returns the detections (their File is the original path).
func (m *Manager) ScanAndQuarantine(ctx context.Context, path, source string) (ScanResult, error) {
	result, scanErr := m.Scan(ctx, path)

	// Neither a scan that stopped before its end nor a file that cannot be
	// moved, such as one its account goes on writing to, must keep the others
	// where they are.
	failed := []error{scanErr}

	for _, d := range result.Infected {
		if err := m.QuarantineFile(d.File, d.Virus, source, nil); err != nil {
			failed = append(failed, fmt.Errorf("quarantine %s: %w", d.File, err))
		}
	}

	if err := errors.Join(failed...); err != nil {
		return ScanResult{}, err
	}

	return result, nil
}

// QuarantineList reconciles any staged files into the index, drops the entries
// that were made from a scan's lock file, then returns all quarantined files,
// newest first.
func (m *Manager) QuarantineList() ([]QuarantineEntry, error) {
	m.reconcile()

	entries, err := m.readEntries()
	if err != nil {
		return nil, err
	}

	entries = m.dropLockEntries(entries)

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].QuarantinedAt > entries[j].QuarantinedAt
	})

	return entries, nil
}

// QuarantineRestore moves a quarantined file back to its original path, owned
// by the original account, and removes it from the index. The file is, by
// definition, one a scan flagged as infected; the caller confirms the restore.
func (m *Manager) QuarantineRestore(id string) error {
	if err := validateID(id); err != nil {
		return err
	}

	entry, err := m.readEntry(id)
	if err != nil {
		return err
	}

	if entry.OriginalPath == "" {
		return fmt.Errorf("the original path of quarantine item %s is unknown; cannot restore", id)
	}

	if err := m.putBack(m.filePath(id), entry); err != nil {
		return err
	}

	_ = os.Remove(m.filePath(id))
	_ = os.Remove(m.sidecarPath(id))

	return nil
}

// QuarantineDelete permanently removes a quarantined file and its sidecar.
func (m *Manager) QuarantineDelete(id string) error {
	if err := validateID(id); err != nil {
		return err
	}

	if _, err := m.readEntry(id); err != nil {
		return err
	}

	_ = os.Remove(m.filePath(id))
	_ = os.Remove(m.sidecarPath(id))

	return nil
}

// ErrFileChanged means a file is not the one that was found any more.
var ErrFileChanged = errors.New("the file has changed since it was found")

// Content is what a file held when it was found.
type Content struct {
	SHA256 string // in hex
	Size   int64
}

// maxQuarantineSize is the largest file the quarantine takes, as large as
// ClamAV can scan. The quarantine is not in the quota of the account, which
// could put a file of any size in the place of the one that was found.
const maxQuarantineSize = 2 << 30

// QuarantineFile moves the file origPath of an account into the store, with
// what is known about it. With a content it only takes the file while it still
// holds that, and returns ErrFileChanged otherwise.
func (m *Manager) QuarantineFile(origPath, virus, source string, content *Content) error {
	if err := os.MkdirAll(m.storeDir(), 0o750); err != nil {
		return err
	}

	id, err := newID()
	if err != nil {
		return err
	}

	err = m.takeFile(origPath, m.filePath(id), content, func() error {
		return m.writeSidecar(QuarantineEntry{
			ID:            id,
			OriginalPath:  origPath,
			Owner:         ownerFromPath(origPath),
			Virus:         virus,
			QuarantinedAt: time.Now().UTC().Format(time.RFC3339),
			Source:        source,
		})
	})
	if err != nil {
		_ = os.Remove(m.filePath(id))
		_ = os.Remove(m.sidecarPath(id))
	}

	return err
}

// openHome opens the home folder path is in and returns path within it.
// Everything below a home folder belongs to an account, which may replace any
// folder in it by a symbolic link at any moment. The agent runs as root, so it
// only touches such files through the os.Root, which never leaves the home.
func (m *Manager) openHome(path string) (*os.Root, string, error) {
	rel, err := filepath.Rel(m.cfg.HomeDir, path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, "", fmt.Errorf("%s is not in a home folder", path)
	}

	account, name, _ := strings.Cut(rel, string(filepath.Separator))
	if name == "" {
		return nil, "", fmt.Errorf("%s is not in a home folder", path)
	}

	home, err := os.OpenRoot(filepath.Join(m.cfg.HomeDir, account))
	if err != nil {
		return nil, "", err
	}

	return home, name, nil
}

// takeFile moves the regular file path out of its home folder to target. It
// calls record between copying the file and removing it, so a file is never
// gone from its place without a trace.
func (m *Manager) takeFile(path, target string, content *Content, record func() error) error {
	home, name, err := m.openHome(path)
	if err != nil {
		return err
	}
	defer home.Close()

	found, err := home.Lstat(name)
	if err != nil {
		return err
	}

	// Without O_NONBLOCK, opening a FIFO that took the file's place would
	// wait for a writer.
	in, err := home.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}

	if !info.Mode().IsRegular() || !os.SameFile(found, info) {
		return fmt.Errorf("%s is not a regular file", path)
	}

	if content != nil && info.Size() != content.Size {
		return ErrFileChanged
	}

	if info.Size() > maxQuarantineSize {
		return fmt.Errorf("%s is too large for the quarantine", path)
	}

	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}

	hash := sha256.New()

	// The account may go on writing to the file while it is copied.
	copied, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(in, info.Size()+1))
	if err == nil && copied != info.Size() {
		err = ErrFileChanged
	}

	if err == nil {
		// Kept for when the file is put back.
		err = out.Chmod(info.Mode().Perm())
	}

	if closeErr := out.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		return err
	}

	if content != nil && hex.EncodeToString(hash.Sum(nil)) != content.SHA256 {
		return ErrFileChanged
	}

	if err := record(); err != nil {
		return err
	}

	return home.Remove(name)
}

// putBack copies the quarantined file stored to where entry came from, for the
// account it belongs to. It never overwrites a file.
func (m *Manager) putBack(stored string, entry QuarantineEntry) error {
	home, name, err := m.openHome(entry.OriginalPath)
	if err != nil {
		return fmt.Errorf("restore %s: %w", entry.OriginalPath, err)
	}
	defer home.Close()

	if _, err := home.Stat(filepath.Dir(name)); err != nil {
		return fmt.Errorf("the folder %s no longer exists; cannot restore", filepath.Dir(entry.OriginalPath))
	}

	in, err := os.Open(stored)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}

	out, err := home.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists; not overwriting", entry.OriginalPath)
	}

	if err != nil {
		return fmt.Errorf("restore %s: %w", entry.OriginalPath, err)
	}

	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Chmod(info.Mode().Perm())
	}

	if err == nil && entry.Owner != "" {
		_ = chownToOwner(out, entry.Owner)
	}

	if closeErr := out.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		_ = home.Remove(name)

		return fmt.Errorf("restore %s: %w", entry.OriginalPath, err)
	}

	return nil
}

// clamavLockPrefix starts the name of the empty lock file that clamdscan and
// clamscan create in the folder --move names when they start and remove when
// they exit; clamonacc keeps one for as long as it runs. A scan of /home runs
// long enough for reconcile to find the file there.
const clamavLockPrefix = ".clamav-quarantine-lock."

// reconcile imports files the scheduled and on-access scanners moved to staging
// into the index, recovering each file's original path and virus from the scan
// logs. Files it cannot map keep an unknown origin rather than staying hidden,
// unless they are empty: a scanner never moves an empty file, which cannot hold
// a virus, so such a file stays in staging, as a scanner's lock file does. It is
// safe to call before every list.
func (m *Manager) reconcile() {
	staged, err := os.ReadDir(m.stagingDir())
	if err != nil || len(staged) == 0 {
		return
	}

	moves := m.parseMoveLogs()

	for _, e := range staged {
		if e.IsDir() || strings.HasPrefix(e.Name(), clamavLockPrefix) {
			continue
		}

		stagedPath := filepath.Join(m.stagingDir(), e.Name())
		info := moves[e.Name()]

		if !mayBeFrom(stagedPath, ownerFromPath(info.orig)) {
			info.orig = ""
		}

		if info.orig == "" && isEmptyFile(e) {
			continue
		}

		source := info.source
		if source == "" {
			source = sourceScheduled
		}

		id, err := newID()
		if err != nil {
			continue
		}

		if err := os.MkdirAll(m.storeDir(), 0o750); err != nil {
			continue
		}

		if err := moveFile(stagedPath, m.filePath(id)); err != nil {
			continue
		}

		entry := QuarantineEntry{
			ID:            id,
			OriginalPath:  info.orig,
			Owner:         ownerFromPath(info.orig),
			Virus:         orDefault(info.virus, "unknown"),
			QuarantinedAt: time.Now().UTC().Format(time.RFC3339),
			Source:        source,
		}

		_ = m.writeSidecar(entry)
	}
}

// dropLockEntries removes the entries that reconcile made from a scan's lock
// file before it knew to leave that file alone: an empty file of unknown
// origin. No real detection looks like that, as a scanner never moves an empty
// file.
func (m *Manager) dropLockEntries(entries []QuarantineEntry) []QuarantineEntry {
	kept := entries[:0]

	for _, e := range entries {
		if e.OriginalPath == "" && e.Virus == "unknown" && validateID(e.ID) == nil {
			fi, err := os.Lstat(m.filePath(e.ID))
			if err == nil && fi.Mode().IsRegular() && fi.Size() == 0 && os.Remove(m.sidecarPath(e.ID)) == nil {
				_ = os.Remove(m.filePath(e.ID))

				continue
			}
		}

		kept = append(kept, e)
	}

	return kept
}

// moveInfo is what a scan log tells us about one staged file.
type moveInfo struct {
	orig   string
	virus  string
	source string
}

// parseMoveLogs maps each staged file's basename to its recovered origin, from
// both scan logs.
func (m *Manager) parseMoveLogs() map[string]moveInfo {
	out := map[string]moveInfo{}
	m.parseOneLog(m.scanLogPath(), sourceScheduled, out)
	m.parseOneLog(m.onAccessLogPath(), sourceOnAccess, out)

	return out
}

// parseOneLog reads a clamdscan/clamonacc log for "<path>: <Virus> FOUND" and
// "<path>: moved to '<staging>'" lines, mapping each moved file's basename to
// its original path and virus.
func (m *Manager) parseOneLog(path, source string, out map[string]moveInfo) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}

	const marker = ": moved to '"
	virusOf := map[string]string{}

	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)

		if strings.HasSuffix(line, " FOUND") {
			body := strings.TrimSuffix(line, " FOUND")
			if i := strings.LastIndex(body, ": "); i >= 0 {
				virusOf[body[:i]] = body[i+2:]
			}

			continue
		}

		if i := strings.Index(line, marker); i >= 0 && strings.HasSuffix(line, "'") {
			orig := line[:i]
			staging := line[i+len(marker) : len(line)-1]
			out[filepath.Base(staging)] = moveInfo{orig: orig, virus: virusOf[orig], source: source}
		}
	}
}

// mayBeFrom reports whether the staged file can have come from the home folder
// of account. A folder name may hold a line break, and with it a line that
// makes the scan log tell that an account's file came from someone else; put
// back there, it would become that account's. A file that was moved kept its
// user; root's was copied, and tells nothing.
func mayBeFrom(staged, account string) bool {
	if account == "" {
		return true
	}

	owner, err := user.Lookup(account)
	if err != nil {
		return true
	}

	info, err := os.Lstat(staged)
	if err != nil {
		return true
	}

	stat, ok := info.Sys().(*syscall.Stat_t)

	return !ok || stat.Uid == 0 || strconv.FormatUint(uint64(stat.Uid), 10) == owner.Uid
}

func (m *Manager) writeSidecar(e QuarantineEntry) error {
	if !utf8.ValidString(e.OriginalPath) {
		e.RawPath = []byte(e.OriginalPath)
	}

	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}

	return writeFile(m.sidecarPath(e.ID), append(data, '\n'), 0o600)
}

func (m *Manager) readEntry(id string) (QuarantineEntry, error) {
	data, err := os.ReadFile(m.sidecarPath(id))
	if err != nil {
		return QuarantineEntry{}, fmt.Errorf("quarantine item %s not found", id)
	}

	var entry QuarantineEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return QuarantineEntry{}, fmt.Errorf("quarantine item %s is unreadable", id)
	}

	if len(entry.RawPath) > 0 {
		entry.OriginalPath = string(entry.RawPath)
	}

	return entry, nil
}

func (m *Manager) readEntries() ([]QuarantineEntry, error) {
	dir, err := os.ReadDir(m.storeDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}

		return nil, err
	}

	var entries []QuarantineEntry
	for _, e := range dir {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}

		data, err := os.ReadFile(filepath.Join(m.storeDir(), name))
		if err != nil {
			continue
		}

		var entry QuarantineEntry
		if json.Unmarshal(data, &entry) != nil {
			continue
		}

		entry.RawPath = nil
		entries = append(entries, entry)
	}

	return entries, nil
}

// ownerFromPath returns the account a /home/<user>/... path belongs to, or ""
// when the path is not under a home.
func ownerFromPath(p string) string {
	const home = "/home/"
	if !strings.HasPrefix(p, home) {
		return ""
	}

	rest := p[len(home):]
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		return rest[:i]
	}

	return rest
}

func chownToOwner(file *os.File, owner string) error {
	u, err := user.Lookup(owner)
	if err != nil {
		return err
	}

	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return err
	}

	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return err
	}

	return file.Chown(uid, gid)
}

// validateID keeps an id to the hex the agent generates, so it can never walk
// out of the store directory.
func validateID(id string) error {
	if id == "" || len(id) > 64 {
		return fmt.Errorf("invalid quarantine id")
	}

	for _, c := range id {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return fmt.Errorf("invalid quarantine id")
		}
	}

	return nil
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}

	return hex.EncodeToString(b), nil
}

// moveFile renames src to dst, falling back to copy-and-remove across
// filesystems (quarantine and /home can be different mounts).
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}

	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)

		return err
	}

	if err := out.Close(); err != nil {
		return err
	}

	return os.Remove(src)
}

// isEmptyFile reports whether a directory entry is a regular file of no bytes.
func isEmptyFile(e os.DirEntry) bool {
	fi, err := e.Info()

	return err == nil && fi.Mode().IsRegular() && fi.Size() == 0
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}

	return s
}
