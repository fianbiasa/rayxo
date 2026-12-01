package actions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/apps"
	"rayxo/agent/internal/rpc"
)

// fakeInstaller records what the app.* actions asked for.
type fakeInstaller struct {
	calls   []string
	account apps.Account
	opts    apps.InstallOptions
	folder  string
	err     error
}

func (f *fakeInstaller) Install(_ context.Context, account apps.Account, opts apps.InstallOptions) (apps.Installed, error) {
	f.calls, f.account, f.opts = append(f.calls, "install"), account, opts

	return apps.Installed{Version: "13.2.0"}, f.err
}

func (f *fakeInstaller) Delete(_ context.Context, account apps.Account, folder string) error {
	f.calls, f.account, f.folder = append(f.calls, "delete"), account, folder

	return f.err
}

func appInstallParamsFor() map[string]any {
	return map[string]any{
		"username":          "budi",
		"recipe":            "laravel",
		"folder":            "domains/example.com/laravel",
		"php_version":       "8.4",
		"url":               "https://example.com",
		"database":          "budi_app1",
		"database_user":     "budi_app1",
		"database_password": "testdbpasswordxxxxxx",
	}
}

func callApp(t *testing.T, system *fakeSystem, installer *fakeInstaller, method string, params map[string]any) (any, error) {
	t.Helper()

	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}

	m, ok := appMethods(system, installer)[method]
	if !ok {
		t.Fatalf("method %s is not there", method)
	}

	if key, err := m.LockKey(raw); err == nil && key != "account:budi" {
		t.Fatalf("%s locks %q, want the account", method, key)
	}

	return m.Handler(context.Background(), raw)
}

func TestAppMethodsAreRegistered(t *testing.T) {
	registry := rpc.NewRegistry()
	Register(registry, Config{})

	for _, name := range []string{"app.install", "app.delete"} {
		if !slices.Contains(registry.Names(), name) {
			t.Errorf("method %s is not registered", name)
		}
	}
}

func TestAppInstallGivesTheAppItsAccount(t *testing.T) {
	system := newFakeSystem()
	system.addAccount("budi", 1001)
	installer := &fakeInstaller{}

	result, err := callApp(t, system, installer, "app.install", appInstallParamsFor())
	if err != nil {
		t.Fatal(err)
	}

	if installed, ok := result.(apps.Installed); !ok || installed.Version != "13.2.0" {
		t.Fatalf("result = %#v", result)
	}

	if installer.account.Home != "/home/budi" || installer.account.UID != 1001 ||
		installer.opts.Folder != "domains/example.com/laravel" || installer.opts.Database != "budi_app1" || installer.opts.PHPVersion != "8.4" {
		t.Fatalf("installed %+v for %+v", installer.opts, installer.account)
	}

	params := appInstallParamsFor()
	params["database"], params["database_user"], params["database_password"] = "", "", ""

	if _, err := callApp(t, system, &fakeInstaller{}, "app.install", params); err != nil {
		t.Fatalf("an app without a database of its own was refused: %v", err)
	}
}

func TestAppMethodsRejectBadParams(t *testing.T) {
	cases := map[string]func(map[string]any){
		"the website folder":    func(p map[string]any) { p["folder"] = "domains/example.com/public_html" },
		"outside domains":       func(p map[string]any) { p["folder"] = "public_html/laravel" },
		"too deep":              func(p map[string]any) { p["folder"] = "domains/example.com/apps/laravel" },
		"unknown recipe":        func(p map[string]any) { p["recipe"] = "drupal" },
		"too old a PHP":         func(p map[string]any) { p["php_version"] = "8.2" },
		"half a database":       func(p map[string]any) { p["database_password"] = "" },
		"another account's db":  func(p map[string]any) { p["database"] = "other_app1" },
		"a quote in a password": func(p map[string]any) { p["database_password"] = strings.Repeat("x", 16) + "'" },
		"not a web address":     func(p map[string]any) { p["url"] = "file:///etc/passwd" },
		"unknown param":         func(p map[string]any) { p["shell"] = "/bin/sh" },
	}

	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			system := newFakeSystem()
			system.addAccount("budi", 1001)
			installer := &fakeInstaller{}

			params := appInstallParamsFor()
			change(params)

			_, err := callApp(t, system, installer, "app.install", params)
			assertCode(t, err, rpc.CodeInvalidParams)

			if len(installer.calls) != 0 {
				t.Fatalf("bad params reached the installer: %v", installer.calls)
			}
		})
	}
}

func TestAppDeleteRemovesTheAppsFolder(t *testing.T) {
	system := newFakeSystem()
	system.addAccount("budi", 1001)
	installer := &fakeInstaller{}

	if _, err := callApp(t, system, installer, "app.delete", map[string]any{"username": "budi", "folder": "domains/example.com/laravel"}); err != nil {
		t.Fatal(err)
	}

	if installer.folder != "domains/example.com/laravel" {
		t.Fatalf("removed %q", installer.folder)
	}

	_, err := callApp(t, system, &fakeInstaller{}, "app.delete", map[string]any{"username": "budi", "folder": "domains/example.com"})
	assertCode(t, err, rpc.CodeInvalidParams)
}

func TestAppErrorsKeepSystemDetailsOut(t *testing.T) {
	system := newFakeSystem()
	system.addAccount("budi", 1001)

	_, err := callApp(t, system, &fakeInstaller{err: &apps.Error{Message: "composer failed: Your requirements could not be resolved"}}, "app.install", appInstallParamsFor())
	if agentErr := assertCode(t, err, rpc.CodeActionFailed); !strings.Contains(agentErr.Message, "could not be resolved") {
		t.Fatalf("message = %q", agentErr.Message)
	}

	_, err = callApp(t, system, &fakeInstaller{err: errors.New("exec: /usr/bin/systemd-run: permission denied")}, "app.install", appInstallParamsFor())
	if agentErr := assertCode(t, err, rpc.CodeActionFailed); strings.Contains(agentErr.Message, "systemd-run") {
		t.Fatalf("a system detail leaked: %q", agentErr.Message)
	}
}
