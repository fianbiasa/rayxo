package wordpress

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/accountcmd"
	"rayxo/agent/internal/files"
)

// reply is what a fake WP-CLI command prints and how it exits.
type reply struct {
	stdout string
	stderr string
	code   int
}

// fakeCommands plays WP-CLI (and find): each run is matched on the words
// after the global flags.
type fakeCommands struct {
	runs    []accountcmd.Command
	replies map[string]reply
	// inDir are replies for runs in one folder, before replies.
	inDir map[string]map[string]reply
	// events, when set, gets "wp <key>" for every run.
	events *[]string
}

func (f *fakeCommands) Run(_ context.Context, cmd accountcmd.Command) (accountcmd.Result, error) {
	f.runs = append(f.runs, cmd)

	if f.events != nil {
		*f.events = append(*f.events, "wp "+f.key(cmd))
	}

	r, ok := f.inDir[cmd.Dir][f.key(cmd)]
	if !ok {
		r = f.replies[f.key(cmd)]
	}

	return accountcmd.Result{Stdout: []byte(r.stdout), Stderr: []byte(r.stderr), ExitCode: r.code}, nil
}

// key is the command without its flags, except --all: "core version",
// "plugin update --all", and so on; "find" for a scan.
func (f *fakeCommands) key(cmd accountcmd.Command) string {
	if cmd.Program == "/usr/bin/find" {
		return "find"
	}

	var words []string

	for _, arg := range cmd.Args[1:] {
		if strings.HasPrefix(arg, "--") && arg != "--all" {
			continue
		}

		words = append(words, arg)
	}

	return strings.Join(words, " ")
}

func (f *fakeCommands) ran(key string) bool {
	return slices.ContainsFunc(f.runs, func(cmd accountcmd.Command) bool { return f.key(cmd) == key })
}

func (f *fakeCommands) run(key string) accountcmd.Command {
	for _, cmd := range f.runs {
		if f.key(cmd) == key {
			return cmd
		}
	}

	return accountcmd.Command{}
}

// fakeFiles plays the files helper over an in-memory home.
type fakeFiles struct {
	listings map[string][]files.Entry
	contents map[string]string
	removed  []string
	made     []string
	// written holds what OpWrite and OpUpload stored, by path.
	written map[string]string
	mirrors []files.MirrorParams
	packs   []files.BackupPackParams
	// failOp makes an op fail.
	failOp string
	// events, when set, gets "<op> <path>" for every run.
	events *[]string
}

func (f *fakeFiles) Run(_ context.Context, account files.Account, op string, params any, data *os.File, result any) error {
	if account.Home != "/home/budi" || account.UID != 1001 {
		return errors.New("the files helper must run as the site's account")
	}

	if f.events != nil {
		*f.events = append(*f.events, op+" "+describeParams(params))
	}

	if op == f.failOp {
		return &files.Error{Reason: files.ReasonNoSpace, Message: "the disk quota is used up"}
	}

	if f.written == nil {
		f.written = map[string]string{}
	}

	switch op {
	case files.OpWrite:
		write := params.(files.WriteParams)
		f.written[write.Path] = write.Content

		return fill(result, files.Content{Size: int64(len(write.Content))})
	case files.OpUpload:
		content, err := io.ReadAll(data)
		if err != nil {
			return err
		}

		f.written[params.(files.UploadParams).Path] = string(content)

		return fill(result, files.Entry{Name: params.(files.UploadParams).Path})
	case files.OpMirror:
		f.mirrors = append(f.mirrors, params.(files.MirrorParams))

		return fill(result, files.MirrorResult{Copied: 3})
	case files.OpBackupPack:
		f.packs = append(f.packs, params.(files.BackupPackParams))

		return fill(result, files.Entry{Name: params.(files.BackupPackParams).Destination})
	}

	switch op {
	case files.OpList:
		path := params.(files.PathParams).Path

		entries, ok := f.listings[path]
		if !ok {
			return &files.Error{Reason: files.ReasonNotFound, Message: path + " does not exist"}
		}

		return fill(result, files.Listing{Path: path, Entries: entries})
	case files.OpRead:
		path := params.(files.PathParams).Path

		content, ok := f.contents[path]
		if !ok {
			return &files.Error{Reason: files.ReasonNotFound, Message: path + " does not exist"}
		}

		return fill(result, files.Content{Content: content, Size: int64(len(content))})
	case files.OpMkdir:
		f.made = append(f.made, params.(files.PathParams).Path)

		return nil
	case files.OpRemove:
		outcome := files.Outcome{Done: []string{}, Failed: []files.Failure{}}

		for _, path := range params.(files.PathsParams).Paths {
			f.removed = append(f.removed, path)
			outcome.Done = append(outcome.Done, path)
		}

		return fill(result, outcome)
	}

	return errors.New("unexpected op " + op)
}

// describeParams is the path an op works on, for the events of a test.
func describeParams(params any) string {
	switch p := params.(type) {
	case files.PathParams:
		return p.Path
	case files.PathsParams:
		return strings.Join(p.Paths, ",")
	case files.WriteParams:
		return p.Path
	case files.UploadParams:
		return p.Path
	case files.MirrorParams:
		return p.Source + ">" + p.Destination
	case files.BackupPackParams:
		return p.Destination
	}

	return ""
}

func fill(result any, value any) error {
	if result == nil {
		return nil
	}

	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, result)
}

const defaultIndex = "<h1>example.com is ready</h1>\n<p>This website is set up and working. Upload your files.</p>"

func budiSite(path string) Site {
	return Site{
		Account:    Account{User: "budi", UID: 1001, GID: 1001, Home: "/home/budi"},
		Root:       "domains/example.com/public_html",
		Path:       path,
		PHPVersion: "8.3",
	}
}

// infoReplies are WP-CLI's answers about a healthy site.
func infoReplies() map[string]reply {
	return map[string]reply{
		"core version":               {stdout: "6.7.1\n"},
		"option get siteurl":         {stdout: "https://example.com\n"},
		"core check-update":          {stdout: `[{"version":"6.8.1","update_type":"major"},{"version":"6.7.2","update_type":"minor"}]`},
		"plugin list":                {stdout: `[{"name":"akismet","title":"Akismet","status":"inactive","version":"5.3","update_version":"5.4"},{"name":"hello","title":"Hello Dolly","status":"inactive","version":"1.7.2","update_version":""}]`},
		"theme list":                 {stdout: `[{"name":"twentytwentyfive","title":"Twenty Twenty-Five","status":"active","version":"1.0","update_version":null}]`},
		"user list":                  {stdout: `[{"ID":1,"user_login":"owner","user_email":"owner@example.com"}]`},
		"maintenance-mode is-active": {code: 1},
	}
}

func newManager(commands *fakeCommands, fs *fakeFiles, installed bool) *Manager {
	return New(Config{
		Commands:     commands,
		Files:        fs,
		PHPInstalled: func(string) bool { return installed },
	})
}

func installOptions() InstallOptions {
	return InstallOptions{
		URL:           "https://example.com",
		Title:         "Toko Budi",
		AdminUser:     "budiadmin",
		AdminEmail:    "budi@example.com",
		AdminPassword: "admin-Secret-123",
		Locale:        "id_ID",
		DBName:        "budi_wp1",
		DBUser:        "budi_wp1",
		DBPassword:    "dbSecret0123456789",
		TablePrefix:   "wp_ab12_",
	}
}

func TestInstallRunsWPCLIAsTheAccountWithItsSecretsOnStdin(t *testing.T) {
	commands := &fakeCommands{replies: infoReplies()}
	fs := &fakeFiles{
		listings: map[string][]files.Entry{"domains/example.com/public_html": {
			{Name: ".well-known", Type: files.TypeDirectory},
			{Name: "index.html", Type: files.TypeFile},
		}},
		contents: map[string]string{"domains/example.com/public_html/index.html": defaultIndex},
	}

	info, err := newManager(commands, fs, true).Install(context.Background(), budiSite(""), installOptions())
	if err != nil {
		t.Fatal(err)
	}

	if info.Version != "6.7.1" || info.CoreUpdate != "6.8.1" {
		t.Fatalf("info = %+v", info)
	}

	order := []string{"core download", "config create", "core install"}
	for i, key := range order {
		if commands.key(commands.runs[i]) != key {
			t.Fatalf("run %d = %q, want %q", i, commands.key(commands.runs[i]), key)
		}
	}

	download := commands.run("core download")
	if download.Program != "/usr/bin/php8.3" || download.Args[0] != "/usr/local/bin/wp" ||
		download.User != "budi" || download.UID != 1001 || download.Dir != "/home/budi/domains/example.com/public_html" ||
		!slices.Contains(download.Args, "--path=/home/budi/domains/example.com/public_html") ||
		!slices.Contains(download.Args, "--locale=id_ID") {
		t.Fatalf("core download ran as %+v", download)
	}

	if !slices.Contains(download.Env, "WP_CLI_CACHE_DIR=/home/budi/.wp-cli/cache") {
		t.Fatalf("env = %v", download.Env)
	}

	if got := string(commands.run("config create").Stdin); got != "dbSecret0123456789\n" {
		t.Fatalf("config create stdin = %q, want the database password", got)
	}

	if got := string(commands.run("core install").Stdin); got != "admin-Secret-123\n" {
		t.Fatalf("core install stdin = %q, want the admin password", got)
	}

	for _, run := range commands.runs {
		for _, arg := range run.Args {
			if strings.Contains(arg, "Secret") {
				t.Fatalf("a password leaked into the arguments: %q", arg)
			}
		}
	}

	if !slices.Contains(fs.removed, "domains/example.com/public_html/index.html") {
		t.Fatalf("removed %v, want the default index.html gone", fs.removed)
	}
}

func TestInstallRefusesAFolderThatIsNotEmpty(t *testing.T) {
	commands := &fakeCommands{replies: infoReplies()}
	fs := &fakeFiles{
		listings: map[string][]files.Entry{"domains/example.com/public_html": {
			{Name: "index.php", Type: files.TypeFile},
		}},
	}

	_, err := newManager(commands, fs, true).Install(context.Background(), budiSite(""), installOptions())

	var failure *Error
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "not empty") || !strings.Contains(failure.Message, "index.php") {
		t.Fatalf("err = %v, want a not-empty error naming index.php", err)
	}

	if len(commands.runs) != 0 {
		t.Fatalf("WP-CLI ran %d times for a folder in use", len(commands.runs))
	}
}

func TestInstallKeepsAnIndexHTMLThatIsNotRAYXOs(t *testing.T) {
	commands := &fakeCommands{replies: infoReplies()}
	fs := &fakeFiles{
		listings: map[string][]files.Entry{"domains/example.com/public_html": {
			{Name: "index.html", Type: files.TypeFile},
		}},
		contents: map[string]string{"domains/example.com/public_html/index.html": "<h1>My own page</h1>"},
	}

	if _, err := newManager(commands, fs, true).Install(context.Background(), budiSite(""), installOptions()); err == nil {
		t.Fatal("an index.html the account wrote must not be replaced")
	}
}

func TestInstallCreatesAMissingFolder(t *testing.T) {
	commands := &fakeCommands{replies: infoReplies()}
	fs := &fakeFiles{}

	if _, err := newManager(commands, fs, true).Install(context.Background(), budiSite("blog/news"), installOptions()); err != nil {
		t.Fatal(err)
	}

	want := []string{"domains/example.com/public_html/blog", "domains/example.com/public_html/blog/news"}
	if !slices.Equal(fs.made, want) {
		t.Fatalf("made %v, want %v", fs.made, want)
	}

	if dir := commands.run("core download").Dir; dir != "/home/budi/domains/example.com/public_html/blog/news" {
		t.Fatalf("WP-CLI ran in %s", dir)
	}
}

func TestInstallRemovesWhatItPutThereWhenAStepFails(t *testing.T) {
	replies := infoReplies()
	replies["core install"] = reply{stderr: "Warning: something\nError: The 'admin_email' parameter is invalid.\n", code: 1}
	commands := &fakeCommands{replies: replies}
	fs := &fakeFiles{
		listings: map[string][]files.Entry{"domains/example.com/public_html": {{Name: "index.html", Type: files.TypeFile}}},
		contents: map[string]string{"domains/example.com/public_html/index.html": defaultIndex},
	}

	_, err := newManager(commands, fs, true).Install(context.Background(), budiSite(""), installOptions())

	var failure *Error
	if !errors.As(err, &failure) || failure.Message != "The 'admin_email' parameter is invalid." {
		t.Fatalf("err = %v, want WP-CLI's own message", err)
	}

	if !slices.Contains(fs.removed, "domains/example.com/public_html/wp-config.php") ||
		!slices.Contains(fs.removed, "domains/example.com/public_html/wp-admin") {
		t.Fatalf("removed %v, want the half-done install gone", fs.removed)
	}

	if slices.Contains(fs.removed, "domains/example.com/public_html/index.html") {
		t.Fatal("the default page must stay when the install failed")
	}
}

func TestInstallNeedsTheDomainsPHPVersion(t *testing.T) {
	commands := &fakeCommands{replies: infoReplies()}

	_, err := newManager(commands, &fakeFiles{}, false).Install(context.Background(), budiSite(""), installOptions())

	var failure *Error
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "PHP 8.3 is not installed") {
		t.Fatalf("err = %v", err)
	}

	if len(commands.runs) != 0 {
		t.Fatal("nothing may run without the PHP version")
	}
}

func TestInfoReadsTheSiteWithoutLoadingItsPlugins(t *testing.T) {
	commands := &fakeCommands{replies: infoReplies()}

	info, err := newManager(commands, &fakeFiles{}, true).Info(context.Background(), budiSite(""))
	if err != nil {
		t.Fatal(err)
	}

	want := Info{
		Version:    "6.7.1",
		SiteURL:    "https://example.com",
		CoreUpdate: "6.8.1",
		Plugins: []Extension{
			{Name: "akismet", Title: "Akismet", Status: "inactive", Version: "5.3", Update: "5.4"},
			{Name: "hello", Title: "Hello Dolly", Status: "inactive", Version: "1.7.2"},
		},
		Themes:      []Extension{{Name: "twentytwentyfive", Title: "Twenty Twenty-Five", Status: "active", Version: "1.0"}},
		Admins:      []Admin{{ID: 1, Login: "owner", Email: "owner@example.com"}},
		Maintenance: false,
	}

	got, _ := json.Marshal(info)
	expected, _ := json.Marshal(want)

	if string(got) != string(expected) {
		t.Fatalf("info:\n got %s\nwant %s", got, expected)
	}

	for _, run := range commands.runs {
		if !slices.Contains(run.Args, "--skip-plugins") || !slices.Contains(run.Args, "--skip-themes") {
			t.Fatalf("%q loaded the site's plugins or themes", commands.key(run))
		}
	}
}

func TestInfoWithoutACoreUpdate(t *testing.T) {
	replies := infoReplies()
	replies["core check-update"] = reply{stdout: "Success: WordPress is at the latest version.\n"}
	replies["maintenance-mode is-active"] = reply{code: 0}

	info, err := newManager(&fakeCommands{replies: replies}, &fakeFiles{}, true).Info(context.Background(), budiSite(""))
	if err != nil {
		t.Fatal(err)
	}

	if info.CoreUpdate != "" || !info.Maintenance {
		t.Fatalf("info = %+v, want no core update and maintenance on", info)
	}
}

func TestUpdateGoesOnAfterAPartFails(t *testing.T) {
	replies := infoReplies()
	replies["plugin update akismet"] = reply{stderr: "Error: Could not update akismet.\n", code: 1}
	commands := &fakeCommands{replies: replies}

	info, err := newManager(commands, &fakeFiles{}, true).Update(context.Background(), budiSite(""), UpdateOptions{
		Core:      true,
		Plugins:   []string{"akismet"},
		AllThemes: true,
	})

	var failure *Error
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "Could not update akismet.") {
		t.Fatalf("err = %v", err)
	}

	for _, key := range []string{"core update", "core update-db", "plugin update akismet", "theme update --all"} {
		if !commands.ran(key) {
			t.Fatalf("%q did not run", key)
		}
	}

	if info.Version != "6.7.1" {
		t.Fatalf("info after the update = %+v", info)
	}
}

func TestResetPasswordSendsItOnStdin(t *testing.T) {
	commands := &fakeCommands{replies: map[string]reply{}}

	if err := newManager(commands, &fakeFiles{}, true).ResetPassword(context.Background(), budiSite(""), "owner", "New-Secret-123"); err != nil {
		t.Fatal(err)
	}

	run := commands.run("user update owner")
	if string(run.Stdin) != "New-Secret-123\n" || !slices.Contains(run.Args, "--prompt=user_pass") || !slices.Contains(run.Args, "--skip-email") {
		t.Fatalf("user update ran as %+v", run)
	}
}

func TestSetMaintenanceOnlyChangesWhatDiffers(t *testing.T) {
	commands := &fakeCommands{replies: map[string]reply{"maintenance-mode is-active": {code: 1}}}
	manager := newManager(commands, &fakeFiles{}, true)

	if err := manager.SetMaintenance(context.Background(), budiSite(""), false); err != nil {
		t.Fatal(err)
	}

	if commands.ran("maintenance-mode deactivate") {
		t.Fatal("maintenance was off already")
	}

	if err := manager.SetMaintenance(context.Background(), budiSite(""), true); err != nil {
		t.Fatal(err)
	}

	if !commands.ran("maintenance-mode activate") {
		t.Fatal("maintenance was not turned on")
	}
}

func TestDeleteRemovesOnlyWordPresssFiles(t *testing.T) {
	fs := &fakeFiles{
		listings: map[string][]files.Entry{"domains/example.com/public_html/blog": {}},
		contents: map[string]string{
			"domains/example.com/public_html/blog/.htaccess": "# BEGIN WordPress\nRewriteEngine On\n# END WordPress\n",
		},
	}

	if err := newManager(&fakeCommands{}, fs, true).Delete(context.Background(), budiSite("blog")); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"domains/example.com/public_html/blog/wp-content",
		"domains/example.com/public_html/blog/wp-config.php",
		"domains/example.com/public_html/blog/.htaccess",
		"domains/example.com/public_html/blog",
	} {
		if !slices.Contains(fs.removed, want) {
			t.Fatalf("removed %v, want %s", fs.removed, want)
		}
	}

	for _, path := range fs.removed {
		if !strings.HasPrefix(path, "domains/example.com/public_html/blog") {
			t.Fatalf("removed %s outside the site", path)
		}
	}
}

func TestDeleteKeepsAnHtaccessWithOtherRules(t *testing.T) {
	fs := &fakeFiles{
		contents: map[string]string{
			"domains/example.com/public_html/.htaccess": "Redirect 301 /old /new\n# BEGIN WordPress\nRewriteEngine On\n# END WordPress\n",
		},
	}

	if err := newManager(&fakeCommands{}, fs, true).Delete(context.Background(), budiSite("")); err != nil {
		t.Fatal(err)
	}

	if slices.Contains(fs.removed, "domains/example.com/public_html/.htaccess") {
		t.Fatal("an .htaccess with the account's own rules must stay")
	}

	if slices.Contains(fs.removed, "domains/example.com/public_html") {
		t.Fatal("the domain's own folder must stay")
	}
}

func TestScanFindsSitesInTheirDeepestDomainFolder(t *testing.T) {
	commands := &fakeCommands{replies: map[string]reply{"find": {stdout: strings.Join([]string{
		"/home/budi/domains/example.com/public_html/wp-includes/version.php",
		"/home/budi/domains/example.com/public_html/blog/wp-includes/version.php",
		"/home/budi/domains/example.com/public_html/shop/wp-includes/version.php",
		"/home/budi/domains/example.com/public_html/.hidden/wp-includes/version.php",
	}, "\n") + "\n", code: 1}}}
	fs := &fakeFiles{contents: map[string]string{
		"domains/example.com/public_html/wp-includes/version.php":      "<?php\n$wp_version = '6.7.1';\n",
		"domains/example.com/public_html/wp-config.php":                "<?php\ndefine( 'DB_NAME', 'budi_wp1' );\ndefine( 'DB_PASSWORD', 'secret' );\n",
		"domains/example.com/public_html/blog/wp-includes/version.php": "<?php\n$wp_version = '6.5';\n",
	}}

	account := Account{User: "budi", UID: 1001, GID: 1001, Home: "/home/budi"}
	roots := []string{"domains/example.com/public_html", "domains/example.com/public_html/shop"}

	found, err := newManager(commands, fs, true).Scan(context.Background(), account, roots)
	if err != nil {
		t.Fatal(err)
	}

	want := []Found{
		{Root: "domains/example.com/public_html", Version: "6.7.1", DBName: "budi_wp1"},
		{Root: "domains/example.com/public_html", Path: "blog", Version: "6.5"},
		{Root: "domains/example.com/public_html/shop"},
	}

	got, _ := json.Marshal(found)
	expected, _ := json.Marshal(want)

	if string(got) != string(expected) {
		t.Fatalf("found:\n got %s\nwant %s", got, expected)
	}

	find := commands.run("find")
	if find.User != "budi" || find.Dir != "/home/budi" || !slices.Contains(find.Args, "/home/budi/domains/example.com/public_html") {
		t.Fatalf("find ran as %+v", find)
	}
}

func TestWPErrorsFallBackToTheExitCode(t *testing.T) {
	err := wpError(accountcmd.Result{Stderr: []byte("PHP Fatal error: boom\n"), ExitCode: 255})
	if err.Message != "WP-CLI failed with exit code 255" {
		t.Fatalf("message = %q", err.Message)
	}
}

func TestValidNames(t *testing.T) {
	for _, path := range []string{"", "blog", "blog/news", "my-site_2"} {
		if !ValidSubPath(path) {
			t.Errorf("%q must be a valid folder", path)
		}
	}

	for _, path := range []string{"../x", "a/b/c", ".hidden", "a//b", "/abs", "a b"} {
		if ValidSubPath(path) {
			t.Errorf("%q must not be a valid folder", path)
		}
	}

	if !ValidSlug("contact-form-7") || ValidSlug("--all") || ValidSlug("Bad Slug") {
		t.Fatal("slug check is off")
	}
}
