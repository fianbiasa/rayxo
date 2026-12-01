package wordpress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"rayxo/agent/internal/database"
	"rayxo/agent/internal/files"
)

const (
	// replaceTimeout bounds one search-replace through a site's database.
	replaceTimeout = 30 * time.Minute
	// workFolder is where a database dump waits on its way from one
	// database of the account to another.
	workFolder = ".rayxo-wordpress"
	// backupsFolder is the folder of the home backups are kept in.
	backupsFolder = "backups"
)

// cloneSkips are what a staging copy leaves out of a site's folder: the
// folders RAYXO puts in every website, and a maintenance switch.
var cloneSkips = []string{".well-known", "cgi-bin", ".maintenance"}

// pushSkips are what pushing a staging copy leaves alone in the site's
// folder: the same, and the site's own wp-config.php with its own
// database.
var pushSkips = []string{".well-known", "cgi-bin", ".maintenance", "wp-config.php"}

var (
	// urlDefinePattern is a WP_HOME or WP_SITEURL set to a plain string in
	// wp-config.php; one set from code is left as it is.
	urlDefinePattern = regexp.MustCompile(`define\(\s*['"](?:WP_HOME|WP_SITEURL)['"]\s*,\s*(?:'[^'\\]*'|"[^"\\$]*")\s*\)`)
	visibilityValue  = regexp.MustCompile(`^[0-9]{1,2}$`)
)

// Databases dumps and loads the databases of accounts;
// *database.Manager is one.
type Databases interface {
	Export(ctx context.Context, user, name string, out io.Writer) error
	Import(ctx context.Context, as database.Identity, user, name, file string) error
}

// CloneOptions say how a staging copy of a site is made.
type CloneOptions struct {
	// URL is the address the copy answers on, such as
	// http://staging.example.com.
	URL string
	// SourceDatabase is the site's database; Database, DatabaseUser and
	// DatabasePassword are the copy's own.
	SourceDatabase   string
	Database         string
	DatabaseUser     string
	DatabasePassword string
	// Exclude are folders inside the site's folder that belong to
	// something else (another site, another website), relative to it.
	Exclude []string
}

// PushOptions say how a staging copy replaces its site.
type PushOptions struct {
	// Database is the copy's database, LiveDatabase the site's.
	Database     string
	LiveDatabase string
	// Exclude are folders inside the site's folder that belong to
	// something else, relative to it; pushing leaves them alone.
	Exclude []string
	// Snapshot is the backup of the site taken before anything changes.
	Snapshot Snapshot
}

// Snapshot is a backup of a site in the account's ~/backups, in the format
// of its other backups, so it is restored like them.
type Snapshot struct {
	// Name is the file's name in ~/backups.
	Name string
	// Manifest and Settings are what the panel puts at the start of every
	// backup of the account.
	Manifest []byte
	Settings []byte
}

// Clone makes target a staging copy of source. The files of source (but for
// the folders opts.Exclude names) are copied into target's folder, which
// must be empty or hold only what RAYXO puts in a new website, and its
// database into the copy's own. The copy's wp-config.php is pointed at
// that database and marked as staging, its addresses are changed to
// opts.URL, and search engines are asked to stay away. The source is only
// read.
func (m *Manager) Clone(ctx context.Context, source, target Site, opts CloneOptions) (Info, error) {
	for _, site := range []Site{source, target} {
		if err := m.checkPHP(site); err != nil {
			return Info{}, err
		}
	}

	sourceURL, err := m.homeURL(ctx, source)
	if err != nil {
		return Info{}, err
	}

	targetURL := strings.TrimRight(opts.URL, "/")

	defaultIndex, err := m.prepareFolder(ctx, target)
	if err != nil {
		return Info{}, err
	}

	if err := m.mirror(ctx, source.Account, source.Folder(), target.Folder(), append(slices.Clone(opts.Exclude), cloneSkips...), false); err != nil {
		return Info{}, err
	}

	if err := m.pointConfig(ctx, target, opts, sourceURL, targetURL); err != nil {
		return Info{}, err
	}

	if _, err := m.wp(ctx, target, quickTimeout, nil, "config", "set", "WP_ENVIRONMENT_TYPE", "staging", "--type=constant"); err != nil {
		return Info{}, err
	}

	if err := m.copyDatabase(ctx, source.Account, opts.SourceDatabase, opts.Database); err != nil {
		return Info{}, err
	}

	if err := m.replaceURL(ctx, target, sourceURL, targetURL); err != nil {
		return Info{}, err
	}

	if _, err := m.wpQuiet(ctx, target, "option", "update", "blog_public", "0"); err != nil {
		return Info{}, err
	}

	if defaultIndex && m.isDefaultIndex(ctx, target) {
		if err := m.removePaths(ctx, target.Account, []string{target.Folder() + "/index.html"}); err != nil {
			slog.Warn("could not remove the default index.html", "user", target.Account.User, "folder", target.Folder(), "error", err)
		}
	}

	return m.Info(ctx, target)
}

// Push makes live what its staging copy is. First a snapshot of live (its
// folder and database) goes to ~/backups; then the copy's database
// replaces live's, with the copy's addresses changed back to live's and
// live's search engine setting kept, and the copy's files replace live's,
// apart from live's wp-config.php and the folders opts.Exclude names.
// Should a step after the snapshot fail, the error names the snapshot to
// restore.
func (m *Manager) Push(ctx context.Context, staging, live Site, opts PushOptions) (Info, error) {
	for _, site := range []Site{staging, live} {
		if err := m.checkPHP(site); err != nil {
			return Info{}, err
		}
	}

	stagingURL, err := m.homeURL(ctx, staging)
	if err != nil {
		return Info{}, err
	}

	liveURL, err := m.homeURL(ctx, live)
	if err != nil {
		return Info{}, err
	}

	visibility, err := m.wpQuiet(ctx, live, "option", "get", "blog_public")
	if err != nil {
		return Info{}, err
	}

	if err := m.snapshot(ctx, live, opts.LiveDatabase, opts.Snapshot); err != nil {
		return Info{}, err
	}

	if err := m.goLive(ctx, staging, live, opts, stagingURL, liveURL, firstLine(visibility)); err != nil {
		return Info{}, errorf("%s; the site as it was before is in %s/%s", publicMessage(err), backupsFolder, opts.Snapshot.Name)
	}

	return m.Info(ctx, live)
}

func (m *Manager) goLive(ctx context.Context, staging, live Site, opts PushOptions, stagingURL, liveURL, visibility string) error {
	if err := m.copyDatabase(ctx, live.Account, opts.Database, opts.LiveDatabase); err != nil {
		return err
	}

	if err := m.replaceURL(ctx, live, stagingURL, liveURL); err != nil {
		return err
	}

	if !visibilityValue.MatchString(visibility) {
		visibility = "1"
	}

	if _, err := m.wpQuiet(ctx, live, "option", "update", "blog_public", visibility); err != nil {
		return err
	}

	if err := m.mirror(ctx, live.Account, staging.Folder(), live.Folder(), append(slices.Clone(opts.Exclude), pushSkips...), true); err != nil {
		return err
	}

	if _, err := m.wpQuiet(ctx, live, "cache", "flush"); err != nil {
		slog.Warn("could not flush the cache of a pushed WordPress site", "user", live.Account.User, "folder", live.Folder(), "error", err)
	}

	return nil
}

// RemoveFolder removes folder, relative to the home, with all it holds:
// the website folder of a deleted staging copy.
func (m *Manager) RemoveFolder(ctx context.Context, account Account, folder string) error {
	return m.removePaths(ctx, account, []string{folder})
}

// homeURL is the address site answers on, without a trailing slash.
func (m *Manager) homeURL(ctx context.Context, site Site) (string, error) {
	out, err := m.wpQuiet(ctx, site, "option", "get", "home")
	if err != nil {
		return "", err
	}

	home := strings.TrimRight(firstLine(out), "/")
	if !strings.HasPrefix(home, "http://") && !strings.HasPrefix(home, "https://") {
		return "", errorf("the address of the site in %s is not an http or https URL", site.Folder())
	}

	return home, nil
}

// pointConfig points the wp-config.php of site at its own database, and its
// WP_HOME and WP_SITEURL, when set to an address, at its own address.
func (m *Manager) pointConfig(ctx context.Context, site Site, opts CloneOptions, fromURL, toURL string) error {
	path := site.Folder() + "/wp-config.php"

	var config files.Content

	err := m.cfg.Files.Run(ctx, site.Account.files(), files.OpRead, files.PathParams{Path: path}, nil, &config)

	var failure *files.Error
	if errors.As(err, &failure) && failure.Reason == files.ReasonNotFound {
		return errorf("the site keeps its wp-config.php outside its folder; move it into %s to make a staging copy", path)
	}

	if err != nil {
		return err
	}

	content, err := setConfigValues(config.Content, map[string]string{
		"DB_NAME":     opts.Database,
		"DB_USER":     opts.DatabaseUser,
		"DB_PASSWORD": opts.DatabasePassword,
	})
	if err != nil {
		return err
	}

	content = urlDefinePattern.ReplaceAllStringFunc(content, func(define string) string {
		for _, pair := range urlPairs(fromURL, toURL) {
			define = strings.ReplaceAll(define, pair[0], pair[1])
		}

		return define
	})

	var written files.Content

	return m.cfg.Files.Run(ctx, site.Account.files(), files.OpWrite, files.WriteParams{Path: path, Content: content, Version: config.Version}, nil, &written)
}

// setConfigValues sets the string constants of wp-config.php to values,
// each defined once with a plain string. The values are names and a
// password of letters, digits and underscores, so they need no escaping.
func setConfigValues(config string, values map[string]string) (string, error) {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}

	slices.Sort(names)

	for _, name := range names {
		pattern := regexp.MustCompile(`define\(\s*['"]` + name + `['"]\s*,\s*(?:'(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*")\s*\)`)

		if count := len(pattern.FindAllStringIndex(config, -1)); count != 1 {
			return "", errorf("wp-config.php does not set %s in the usual way (found %d times), so the copy cannot be given its own database", name, count)
		}

		config = pattern.ReplaceAllLiteralString(config, "define( '"+name+"', '"+values[name]+"' )")
	}

	return config, nil
}

// replaceURL changes the addresses in site's database from one URL to
// another: with either scheme, and with their slashes escaped too, as
// JSON keeps them (page builders do).
func (m *Manager) replaceURL(ctx context.Context, site Site, from, to string) error {
	for _, pair := range urlPairs(from, to) {
		if _, err := m.wp(ctx, site, replaceTimeout, nil, append(skipLoading(),
			"search-replace", pair[0], pair[1],
			"--all-tables-with-prefix", "--skip-columns=guid", "--report-changed-only", "--format=count",
		)...); err != nil {
			return err
		}
	}

	return nil
}

// urlPairs are what replacing URL from with to replaces: from with either
// scheme, plain and with escaped slashes.
func urlPairs(from, to string) [][2]string {
	rest := strings.TrimPrefix(strings.TrimPrefix(from, "https://"), "http://")

	var pairs [][2]string

	for _, scheme := range []string{"https://", "http://"} {
		old := scheme + rest
		if old == to {
			continue
		}

		pairs = append(pairs, [2]string{old, to}, [2]string{escapeSlashes(old), escapeSlashes(to)})
	}

	return pairs
}

func escapeSlashes(url string) string {
	return strings.ReplaceAll(url, "/", `\/`)
}

// copyDatabase loads database from of the account into its database to,
// replacing the tables to has of the same names. The dump waits in a
// working folder of the home, written and read as the account.
func (m *Manager) copyDatabase(ctx context.Context, account Account, from, to string) error {
	if err := m.mkdir(ctx, account, workFolder); err != nil {
		return err
	}

	defer m.removeQuietly(ctx, account, workFolder)

	dump := workFolder + "/" + from + ".sql"
	if err := m.dump(ctx, account, from, dump); err != nil {
		return err
	}

	identity := database.Identity{UID: account.UID, GID: account.GID, Home: account.Home}

	err := m.cfg.Databases.Import(ctx, identity, account.User, to, account.Home+"/"+dump)

	var failure *database.ImportError
	if errors.As(err, &failure) {
		return errorf("the database could not be copied: %s", failure.Message)
	}

	return err
}

// dump writes database name of the account to path in its home, as the
// account, with every DEFINER made the user the dump is loaded as (see
// database.RewriteDefiners).
func (m *Manager) dump(ctx context.Context, account Account, name, path string) error {
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}

	exported := make(chan error, 1)

	go func() {
		raw, rawWriter := io.Pipe()

		go func() {
			rawWriter.CloseWithError(m.cfg.Databases.Export(ctx, account.User, name, rawWriter))
		}()

		err := database.RewriteDefiners(raw, writer)
		_ = raw.CloseWithError(err)
		exported <- errors.Join(err, writer.Close())
	}()

	var entry files.Entry

	written := m.cfg.Files.Run(ctx, account.files(), files.OpUpload, files.UploadParams{Path: path, Overwrite: true}, reader, &entry)
	_ = reader.Close()

	if err := <-exported; err != nil {
		return fmt.Errorf("dump database %s: %w", name, err)
	}

	return written
}

// snapshot writes a backup of site and its database to
// ~/backups/<snapshot.Name>, as a backup of the account the panel can
// restore: the manifest and settings the panel sent, the dump, and the
// site's folder.
func (m *Manager) snapshot(ctx context.Context, site Site, databaseName string, snapshot Snapshot) error {
	account := site.Account

	m.removeQuietly(ctx, account, files.BackupFolder)
	defer m.removeQuietly(ctx, account, files.BackupFolder)

	for _, folder := range []string{backupsFolder, files.BackupFolder, files.BackupFolder + "/databases"} {
		if err := m.mkdir(ctx, account, folder); err != nil {
			return err
		}
	}

	for path, content := range map[string][]byte{files.BackupManifest: snapshot.Manifest, files.BackupSettings: snapshot.Settings} {
		if err := m.write(ctx, account, path, content); err != nil {
			return err
		}
	}

	if err := m.dump(ctx, account, databaseName, files.BackupFolder+"/databases/"+databaseName+".sql"); err != nil {
		return err
	}

	var packed files.Entry

	return m.cfg.Files.Run(ctx, account.files(), files.OpBackupPack, files.BackupPackParams{
		Paths:       []string{files.BackupFolder, site.Folder()},
		Destination: backupsFolder + "/" + snapshot.Name,
	}, nil, &packed)
}

// mirror makes folder destination of the account hold what folder source
// does (see files.Home.Mirror).
func (m *Manager) mirror(ctx context.Context, account Account, source, destination string, exclude []string, deleteExtra bool) error {
	var result files.MirrorResult

	return m.cfg.Files.Run(ctx, account.files(), files.OpMirror, files.MirrorParams{
		Source:      source,
		Destination: destination,
		Exclude:     exclude,
		Delete:      deleteExtra,
	}, nil, &result)
}

// mkdir makes folder in the account's home unless it is there.
func (m *Manager) mkdir(ctx context.Context, account Account, folder string) error {
	err := m.cfg.Files.Run(ctx, account.files(), files.OpMkdir, files.PathParams{Path: folder}, nil, nil)

	var failure *files.Error
	if errors.As(err, &failure) && failure.Reason == files.ReasonExists {
		return nil
	}

	return err
}

// write writes content to path in the account's home, as the account.
func (m *Manager) write(ctx context.Context, account Account, path string, content []byte) error {
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}

	copied := make(chan error, 1)

	go func() {
		_, err := writer.Write(content)
		copied <- errors.Join(err, writer.Close())
	}()

	var entry files.Entry

	err = m.cfg.Files.Run(ctx, account.files(), files.OpUpload, files.UploadParams{Path: path, Overwrite: true}, reader, &entry)
	_ = reader.Close()

	return errors.Join(err, <-copied)
}

// removeQuietly removes a working folder for good; a failure is only
// logged.
func (m *Manager) removeQuietly(ctx context.Context, account Account, folder string) {
	if err := m.removePaths(context.WithoutCancel(ctx), account, []string{folder}); err != nil {
		slog.Warn("could not remove a working folder", "user", account.User, "folder", folder, "error", err)
	}
}

// publicMessage is what the account may read of err: a failure about its
// own site or files. Anything else is logged and named only generally.
func publicMessage(err error) string {
	var site *Error
	if errors.As(err, &site) {
		return site.Message
	}

	var failure *files.Error
	if errors.As(err, &failure) {
		return failure.Message
	}

	slog.Error("pushing a WordPress staging copy failed", "error", err)

	return "pushing the copy failed (the agent log has the details)"
}
