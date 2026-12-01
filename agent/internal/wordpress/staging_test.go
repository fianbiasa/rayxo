package wordpress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/database"
	"rayxo/agent/internal/files"
)

// fakeDatabases plays MariaDB: it dumps what dumps holds and records the
// imports.
type fakeDatabases struct {
	dumps      map[string]string
	imports    []string
	failImport bool
	events     *[]string
}

func (d *fakeDatabases) Export(_ context.Context, user, name string, out io.Writer) error {
	if user != "budi" {
		return errors.New("dumped a database of another account")
	}

	_, err := io.WriteString(out, d.dumps[name])

	return err
}

func (d *fakeDatabases) Import(_ context.Context, as database.Identity, user, name, file string) error {
	entry := fmt.Sprintf("%d %s %s < %s", as.UID, user, name, file)
	d.imports = append(d.imports, entry)

	if d.events != nil {
		*d.events = append(*d.events, "import "+name)
	}

	if d.failImport {
		return &database.ImportError{Message: "ERROR 1114 (HY000): The table is full"}
	}

	return nil
}

const liveConfig = `<?php
define( 'DB_NAME', 'budi_wp1' );
define( 'DB_USER', "budi_wp1" );
define( 'DB_PASSWORD', 'old\'Secret' );
define( 'DB_HOST', 'localhost' );
define( 'WP_HOME', 'https://example.com' );
define( 'WP_SITEURL', 'https://example.com/wp' );
$table_prefix = 'wp_ab12_';
`

func stagingSite(path string) Site {
	site := budiSite(path)
	site.Root = "domains/staging.example.com/public_html"

	return site
}

func cloneOptions() CloneOptions {
	return CloneOptions{
		URL:              "http://staging.example.com/",
		SourceDatabase:   "budi_wp1",
		Database:         "budi_wp2",
		DatabaseUser:     "budi_wp2",
		DatabasePassword: "stagingSecret0123456789",
		Exclude:          []string{"blog"},
	}
}

func TestCloneCopiesTheSiteAndPointsTheCopyAtItsOwnDatabaseAndAddress(t *testing.T) {
	commands := &fakeCommands{
		replies: infoReplies(),
		inDir: map[string]map[string]reply{
			"/home/budi/domains/example.com/public_html": {"option get home": {stdout: "https://example.com/\n"}},
		},
	}
	fs := &fakeFiles{
		listings: map[string][]files.Entry{"domains/staging.example.com/public_html": {
			{Name: ".well-known", Type: files.TypeDirectory},
			{Name: "index.html", Type: files.TypeFile},
		}},
		contents: map[string]string{
			"domains/staging.example.com/public_html/index.html":    defaultIndex,
			"domains/staging.example.com/public_html/wp-config.php": liveConfig,
		},
	}
	databases := &fakeDatabases{dumps: map[string]string{
		"budi_wp1": "CREATE TABLE wp_ab12_posts (ID int);\n/*!50003 CREATE*/ /*!50017 DEFINER=`budi_wp1`@`localhost`*/ /*!50003 TRIGGER t BEFORE INSERT ON wp_ab12_posts FOR EACH ROW SET @x = 1 */;;\n",
	}}

	manager := newManager(commands, fs, true)
	manager.cfg.Databases = databases

	info, err := manager.Clone(context.Background(), budiSite(""), stagingSite(""), cloneOptions())
	if err != nil {
		t.Fatal(err)
	}

	if info.Version != "6.7.1" {
		t.Fatalf("info = %+v", info)
	}

	if len(fs.mirrors) != 1 {
		t.Fatalf("mirrors = %+v", fs.mirrors)
	}

	mirror := fs.mirrors[0]
	if mirror.Source != "domains/example.com/public_html" || mirror.Destination != "domains/staging.example.com/public_html" || mirror.Delete ||
		!slices.Contains(mirror.Exclude, "blog") || !slices.Contains(mirror.Exclude, ".well-known") || slices.Contains(mirror.Exclude, "wp-config.php") {
		t.Fatalf("mirror = %+v", mirror)
	}

	config := fs.written["domains/staging.example.com/public_html/wp-config.php"]
	for _, want := range []string{
		"define( 'DB_NAME', 'budi_wp2' )",
		"define( 'DB_USER', 'budi_wp2' )",
		"define( 'DB_PASSWORD', 'stagingSecret0123456789' )",
		"define( 'DB_HOST', 'localhost' )",
		"define( 'WP_HOME', 'http://staging.example.com' )",
		"define( 'WP_SITEURL', 'http://staging.example.com/wp' )",
	} {
		if !strings.Contains(config, want) {
			t.Errorf("wp-config.php of the copy lacks %s:\n%s", want, config)
		}
	}

	dump := fs.written[".rayxo-wordpress/budi_wp1.sql"]
	if !strings.Contains(dump, "DEFINER=CURRENT_USER") || strings.Contains(dump, "`budi_wp1`@") {
		t.Fatalf("the dump keeps its definers:\n%s", dump)
	}

	if !slices.Equal(databases.imports, []string{"1001 budi budi_wp2 < /home/budi/.rayxo-wordpress/budi_wp1.sql"}) {
		t.Fatalf("imports = %v", databases.imports)
	}

	var replaced []string

	for _, run := range commands.runs {
		if !slices.Contains(run.Args, "search-replace") {
			continue
		}

		if run.Dir != "/home/budi/domains/staging.example.com/public_html" {
			t.Fatalf("search-replace ran in %s", run.Dir)
		}

		at := slices.Index(run.Args, "search-replace")
		replaced = append(replaced, run.Args[at+1]+" > "+run.Args[at+2])
	}

	want := []string{
		"https://example.com > http://staging.example.com",
		`https:\/\/example.com > http:\/\/staging.example.com`,
		"http://example.com > http://staging.example.com",
		`http:\/\/example.com > http:\/\/staging.example.com`,
	}
	if !slices.Equal(replaced, want) {
		t.Fatalf("replaced %v, want %v", replaced, want)
	}

	for _, key := range []string{"config set WP_ENVIRONMENT_TYPE staging", "option update blog_public 0"} {
		if !commands.ran(key) {
			t.Errorf("%q did not run", key)
		}
	}

	for _, run := range commands.runs {
		if strings.Contains(strings.Join(run.Args, " "), "stagingSecret") {
			t.Fatalf("the database password went into the arguments: %v", run.Args)
		}
	}

	if !slices.Contains(fs.removed, "domains/staging.example.com/public_html/index.html") || !slices.Contains(fs.removed, ".rayxo-wordpress") {
		t.Fatalf("removed = %v, want the default page and the working folder", fs.removed)
	}
}

func TestCloneRefusesAConfigWithoutItsOwnDatabaseSettings(t *testing.T) {
	commands := &fakeCommands{replies: map[string]reply{"option get home": {stdout: "https://example.com\n"}}}
	fs := &fakeFiles{
		listings: map[string][]files.Entry{"domains/staging.example.com/public_html": {}},
		contents: map[string]string{
			"domains/staging.example.com/public_html/wp-config.php": "<?php\ndefine('DB_NAME', getenv('DB'));\n",
		},
	}

	manager := newManager(commands, fs, true)
	manager.cfg.Databases = &fakeDatabases{}

	_, err := manager.Clone(context.Background(), budiSite(""), stagingSite(""), cloneOptions())

	var site *Error
	if !errors.As(err, &site) || !strings.Contains(site.Message, "DB_NAME") {
		t.Fatalf("err = %v, want one naming DB_NAME", err)
	}

	if len(fs.written) != 0 {
		t.Fatalf("wrote %v", fs.written)
	}
}

func TestCloneNeedsWPConfigInTheSitesFolder(t *testing.T) {
	commands := &fakeCommands{replies: map[string]reply{"option get home": {stdout: "https://example.com\n"}}}
	fs := &fakeFiles{listings: map[string][]files.Entry{"domains/staging.example.com/public_html": {}}}

	manager := newManager(commands, fs, true)
	manager.cfg.Databases = &fakeDatabases{}

	_, err := manager.Clone(context.Background(), budiSite(""), stagingSite(""), cloneOptions())

	var site *Error
	if !errors.As(err, &site) || !strings.Contains(site.Message, "wp-config.php") {
		t.Fatalf("err = %v", err)
	}
}

func pushOptions() PushOptions {
	return PushOptions{
		Database:     "budi_wp2",
		LiveDatabase: "budi_wp1",
		Exclude:      []string{"blog"},
		Snapshot: Snapshot{
			Name:     "wordpress-example.com-2026-12-01-031500.tar.gz",
			Manifest: []byte(`{"format":1}`),
			Settings: []byte(`{"domains":[]}`),
		},
	}
}

func pushCommands(events *[]string) *fakeCommands {
	return &fakeCommands{
		replies: infoReplies(),
		inDir: map[string]map[string]reply{
			"/home/budi/domains/example.com/public_html": {
				"option get home":        {stdout: "https://example.com\n"},
				"option get blog_public": {stdout: "1\n"},
			},
			"/home/budi/domains/staging.example.com/public_html": {
				"option get home": {stdout: "http://staging.example.com\n"},
			},
		},
		events: events,
	}
}

func TestPushTakesASnapshotThenMakesTheSiteWhatItsCopyIs(t *testing.T) {
	var events []string

	commands := pushCommands(&events)
	fs := &fakeFiles{events: &events}
	databases := &fakeDatabases{dumps: map[string]string{"budi_wp1": "live dump\n", "budi_wp2": "staging dump\n"}, events: &events}

	manager := newManager(commands, fs, true)
	manager.cfg.Databases = databases

	if _, err := manager.Push(context.Background(), stagingSite(""), budiSite(""), pushOptions()); err != nil {
		t.Fatal(err)
	}

	if len(fs.packs) != 1 || fs.packs[0].Destination != "backups/wordpress-example.com-2026-12-01-031500.tar.gz" ||
		!slices.Equal(fs.packs[0].Paths, []string{files.BackupFolder, "domains/example.com/public_html"}) {
		t.Fatalf("packs = %+v", fs.packs)
	}

	if fs.written[files.BackupManifest] != `{"format":1}` || fs.written[files.BackupFolder+"/databases/budi_wp1.sql"] != "live dump\n" {
		t.Fatalf("the snapshot holds %v", fs.written)
	}

	if !slices.Equal(databases.imports, []string{"1001 budi budi_wp1 < /home/budi/.rayxo-wordpress/budi_wp2.sql"}) {
		t.Fatalf("imports = %v", databases.imports)
	}

	order := []string{
		"backup_pack backups/wordpress-example.com-2026-12-01-031500.tar.gz",
		"import budi_wp1",
		"wp search-replace http://staging.example.com https://example.com",
		"wp option update blog_public 1",
		"mirror domains/staging.example.com/public_html>domains/example.com/public_html",
		"wp cache flush",
	}

	last := -1

	for _, step := range order {
		at := slices.Index(events, step)
		if at <= last {
			t.Fatalf("%q is not in order in %v", step, events)
		}

		last = at
	}

	mirror := fs.mirrors[0]
	if !mirror.Delete || !slices.Contains(mirror.Exclude, "wp-config.php") || !slices.Contains(mirror.Exclude, "blog") {
		t.Fatalf("mirror = %+v", mirror)
	}

	if !slices.Contains(events, "wp search-replace https://staging.example.com https://example.com") {
		t.Fatalf("the https address of the copy was not replaced too: %v", events)
	}
}

func TestPushNamesTheSnapshotWhenALaterStepFails(t *testing.T) {
	commands := pushCommands(nil)
	fs := &fakeFiles{}
	databases := &fakeDatabases{dumps: map[string]string{}, failImport: true}

	manager := newManager(commands, fs, true)
	manager.cfg.Databases = databases

	_, err := manager.Push(context.Background(), stagingSite(""), budiSite(""), pushOptions())

	var site *Error
	if !errors.As(err, &site) || !strings.Contains(site.Message, "The table is full") ||
		!strings.Contains(site.Message, "backups/wordpress-example.com-2026-12-01-031500.tar.gz") {
		t.Fatalf("err = %v", err)
	}

	if len(fs.mirrors) != 0 {
		t.Fatal("the files were copied after the database failed")
	}
}

func TestPushChangesNothingWhenTheSnapshotFails(t *testing.T) {
	commands := pushCommands(nil)
	fs := &fakeFiles{failOp: files.OpBackupPack}
	databases := &fakeDatabases{dumps: map[string]string{}}

	manager := newManager(commands, fs, true)
	manager.cfg.Databases = databases

	_, err := manager.Push(context.Background(), stagingSite(""), budiSite(""), pushOptions())
	if err == nil || strings.Contains(err.Error(), "as it was before") {
		t.Fatalf("err = %v, want the snapshot's own failure", err)
	}

	if len(databases.imports) != 0 || len(fs.mirrors) != 0 {
		t.Fatal("the site changed although its snapshot failed")
	}
}

func TestUpdateCanKeepTheCoreToItsMajorVersion(t *testing.T) {
	commands := &fakeCommands{replies: infoReplies()}

	if _, err := newManager(commands, &fakeFiles{}, true).Update(context.Background(), budiSite(""), UpdateOptions{Core: true, CoreMinor: true}); err != nil {
		t.Fatal(err)
	}

	if run := commands.run("core update"); !slices.Contains(run.Args, "--minor") {
		t.Fatalf("core update ran with %v", run.Args)
	}
}

func TestSetConfigValues(t *testing.T) {
	config := "define('DB_NAME','a');\ndefine( \"DB_USER\" , \"b\" );\n"

	got, err := setConfigValues(config, map[string]string{"DB_NAME": "budi_wp2", "DB_USER": "budi_wp2"})
	if err != nil {
		t.Fatal(err)
	}

	if got != "define( 'DB_NAME', 'budi_wp2' );\ndefine( 'DB_USER', 'budi_wp2' );\n" {
		t.Fatalf("got %q", got)
	}

	if _, err := setConfigValues(config+"define('DB_NAME','again');", map[string]string{"DB_NAME": "x"}); err == nil {
		t.Fatal("a constant set twice was rewritten")
	}
}
