package actions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/wordpress"
)

// fakeSites records what the wordpress.* actions asked for.
type fakeSites struct {
	calls   []string
	site    wordpress.Site
	install wordpress.InstallOptions
	update  wordpress.UpdateOptions
	login   string
	roots   []string
	err     error
}

func (f *fakeSites) Install(_ context.Context, site wordpress.Site, opts wordpress.InstallOptions) (wordpress.Info, error) {
	f.calls, f.site, f.install = append(f.calls, "install"), site, opts

	return wordpress.Info{Version: "6.7.1"}, f.err
}

func (f *fakeSites) Info(_ context.Context, site wordpress.Site) (wordpress.Info, error) {
	f.calls, f.site = append(f.calls, "info"), site

	return wordpress.Info{Version: "6.7.1"}, f.err
}

func (f *fakeSites) Update(_ context.Context, site wordpress.Site, opts wordpress.UpdateOptions) (wordpress.Info, error) {
	f.calls, f.site, f.update = append(f.calls, "update"), site, opts

	return wordpress.Info{Version: "6.8"}, f.err
}

func (f *fakeSites) ResetPassword(_ context.Context, site wordpress.Site, login, _ string) error {
	f.calls, f.site, f.login = append(f.calls, "reset_password"), site, login

	return f.err
}

func (f *fakeSites) SetMaintenance(_ context.Context, site wordpress.Site, _ bool) error {
	f.calls, f.site = append(f.calls, "maintenance"), site

	return f.err
}

func (f *fakeSites) Delete(_ context.Context, site wordpress.Site) error {
	f.calls, f.site = append(f.calls, "delete"), site

	return f.err
}

func (f *fakeSites) Scan(_ context.Context, account wordpress.Account, roots []string) ([]wordpress.Found, error) {
	f.calls, f.roots = append(f.calls, "scan"), roots
	f.site = wordpress.Site{Account: account}

	return []wordpress.Found{{Root: roots[0], Version: "6.7.1"}}, f.err
}

func siteParams() map[string]any {
	return map[string]any{
		"username":    "budi",
		"root":        "domains/example.com/public_html",
		"path":        "blog",
		"php_version": "8.3",
	}
}

func installParams() map[string]any {
	params := siteParams()
	params["url"] = "https://example.com/blog"
	params["title"] = "Toko Budi — Blog"
	params["admin_user"] = "budiadmin"
	params["admin_email"] = "budi@example.com"
	params["admin_password"] = "Admin-Pass-1234"
	params["locale"] = "id_ID"
	params["version"] = ""
	params["db_name"] = "budi_wp1"
	params["db_user"] = "budi_wp1"
	params["db_password"] = "testdbpasswordxxxxxx"
	params["table_prefix"] = "wp_x7k2_"

	return params
}

func callWordpress(t *testing.T, system *fakeSystem, sites *fakeSites, method string, params map[string]any) (any, error) {
	t.Helper()

	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}

	m, ok := wordpressMethods(system, sites)[method]
	if !ok {
		t.Fatalf("method %s is not there", method)
	}

	if key, err := m.LockKey(raw); err == nil && key != "account:budi" {
		t.Fatalf("%s locks %q, want the account", method, key)
	}

	return m.Handler(context.Background(), raw)
}

func TestWordpressMethodsAreRegistered(t *testing.T) {
	registry := rpc.NewRegistry()
	Register(registry, Config{})

	for _, name := range []string{"wordpress.install", "wordpress.info", "wordpress.update", "wordpress.reset_password", "wordpress.maintenance", "wordpress.delete", "wordpress.scan"} {
		if !slices.Contains(registry.Names(), name) {
			t.Errorf("method %s is not registered", name)
		}
	}
}

func TestWordpressInstallGivesTheSiteItsAccount(t *testing.T) {
	system := newFakeSystem()
	system.addAccount("budi", 1001)
	sites := &fakeSites{}

	result, err := callWordpress(t, system, sites, "wordpress.install", installParams())
	if err != nil {
		t.Fatal(err)
	}

	if info, ok := result.(wordpress.Info); !ok || info.Version != "6.7.1" {
		t.Fatalf("result = %#v", result)
	}

	want := wordpress.Site{
		Account:    wordpress.Account{User: "budi", UID: 1001, GID: 1001, Home: "/home/budi"},
		Root:       "domains/example.com/public_html",
		Path:       "blog",
		PHPVersion: "8.3",
	}

	if sites.site != want {
		t.Fatalf("site = %+v, want %+v", sites.site, want)
	}

	if sites.install.DBName != "budi_wp1" || sites.install.AdminPassword != "Admin-Pass-1234" || sites.install.Locale != "id_ID" || sites.install.Title != "Toko Budi — Blog" {
		t.Fatalf("install options = %+v", sites.install)
	}
}

func TestWordpressMethodsRejectBadParams(t *testing.T) {
	cases := []struct {
		name   string
		method string
		change func(map[string]any)
	}{
		{"folder outside domains", "wordpress.info", func(p map[string]any) { p["root"] = "tmp/site" }},
		{"no folder", "wordpress.info", func(p map[string]any) { p["root"] = "" }},
		{"path climbing out", "wordpress.info", func(p map[string]any) { p["path"] = "../other" }},
		{"hidden path", "wordpress.info", func(p map[string]any) { p["path"] = ".trash" }},
		{"bad PHP version", "wordpress.info", func(p map[string]any) { p["php_version"] = "8.3; id" }},
		{"unknown param", "wordpress.info", func(p map[string]any) { p["shell"] = "/bin/sh" }},
		{"another account's database", "wordpress.install", func(p map[string]any) { p["db_name"] = "other_wp1" }},
		{"ftp url", "wordpress.install", func(p map[string]any) { p["url"] = "ftp://example.com" }},
		{"url with a user", "wordpress.install", func(p map[string]any) { p["url"] = "https://x@example.com" }},
		{"password with a newline", "wordpress.install", func(p map[string]any) { p["admin_password"] = "Admin-Pass-1234\n--evil" }},
		{"short password", "wordpress.install", func(p map[string]any) { p["admin_password"] = "short" }},
		{"unknown language", "wordpress.install", func(p map[string]any) { p["locale"] = "de_DE" }},
		{"admin user as a flag", "wordpress.install", func(p map[string]any) { p["admin_user"] = "--allow-root" }},
		{"bad table prefix", "wordpress.install", func(p map[string]any) { p["table_prefix"] = "wp" }},
		{"bad version", "wordpress.install", func(p map[string]any) { p["version"] = "latest; rm" }},
		{"plugin as a flag", "wordpress.update", func(p map[string]any) { p["plugins"] = []string{"--all"} }},
		{"login as a flag", "wordpress.reset_password", func(p map[string]any) { p["login"] = "-x"; p["password"] = "Admin-Pass-1234" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			system := newFakeSystem()
			system.addAccount("budi", 1001)
			sites := &fakeSites{}

			params := siteParams()
			if tc.method == "wordpress.install" {
				params = installParams()
			}

			tc.change(params)

			_, err := callWordpress(t, system, sites, tc.method, params)

			assertCode(t, err, rpc.CodeInvalidParams)

			if len(sites.calls) != 0 {
				t.Fatalf("bad params reached the sites: %v", sites.calls)
			}
		})
	}
}

func TestWordpressNeedsAnAccountRAYXOManages(t *testing.T) {
	sites := &fakeSites{}

	_, err := callWordpress(t, newFakeSystem(), sites, "wordpress.info", siteParams())

	assertCode(t, err, rpc.CodeActionFailed)

	if len(sites.calls) != 0 {
		t.Fatal("a missing account must not reach the sites")
	}
}

func TestWordpressPassesOnMessagesAboutTheSite(t *testing.T) {
	system := newFakeSystem()
	system.addAccount("budi", 1001)

	_, err := callWordpress(t, system, &fakeSites{err: &wordpress.Error{Message: "Error establishing a database connection."}}, "wordpress.info", siteParams())

	if agentErr := assertCode(t, err, rpc.CodeActionFailed); agentErr.Message != "Error establishing a database connection." {
		t.Fatalf("message = %q", agentErr.Message)
	}

	_, err = callWordpress(t, system, &fakeSites{err: errors.New("exec: /usr/bin/systemd-run: permission denied")}, "wordpress.info", siteParams())

	if agentErr := assertCode(t, err, rpc.CodeActionFailed); strings.Contains(agentErr.Message, "systemd-run") {
		t.Fatalf("a system detail leaked: %q", agentErr.Message)
	}
}

func TestWordpressScanLooksInTheDomainFolders(t *testing.T) {
	system := newFakeSystem()
	system.addAccount("budi", 1001)
	sites := &fakeSites{}

	result, err := callWordpress(t, system, sites, "wordpress.scan", map[string]any{
		"username": "budi",
		"roots":    []string{"domains/example.com/public_html", "domains/blog.example.com/public_html"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if sites.site.Account.Home != "/home/budi" || len(sites.roots) != 2 {
		t.Fatalf("scan ran for %+v in %v", sites.site.Account, sites.roots)
	}

	if got, ok := result.(map[string]any)["sites"].([]wordpress.Found); !ok || len(got) != 1 {
		t.Fatalf("result = %#v", result)
	}

	_, err = callWordpress(t, system, &fakeSites{}, "wordpress.scan", map[string]any{"username": "budi", "roots": []string{"../../etc"}})
	assertCode(t, err, rpc.CodeInvalidParams)
}

func TestWordpressUpdateNamesWhatToUpdate(t *testing.T) {
	system := newFakeSystem()
	system.addAccount("budi", 1001)
	sites := &fakeSites{}

	params := siteParams()
	params["core"] = true
	params["plugins"] = []string{"akismet", "contact-form-7"}
	params["all_themes"] = true

	if _, err := callWordpress(t, system, sites, "wordpress.update", params); err != nil {
		t.Fatal(err)
	}

	if !sites.update.Core || !sites.update.AllThemes || sites.update.AllPlugins || !slices.Equal(sites.update.Plugins, []string{"akismet", "contact-form-7"}) {
		t.Fatalf("update = %+v", sites.update)
	}
}
