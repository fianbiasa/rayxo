package infopage

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// server is a DNS server whose checks go as the test says.
type server struct {
	manager *Manager
	config  Config
	// failures is how many of the next checks fail.
	failures int
	checks   int
	now      time.Time
}

func newServer(t *testing.T) *server {
	t.Helper()

	dir := t.TempDir()
	s := &server{now: time.Date(2026, 12, 24, 12, 5, 0, 0, time.UTC)}
	s.config = Config{
		SettingsFile: filepath.Join(dir, "dns-info-page.json"),
		Page:         filepath.Join(dir, "www", "index.html"),
		Answers: func(context.Context) error {
			s.checks++

			if s.failures > 0 {
				s.failures--

				return errors.New("no answer")
			}

			return nil
		},
		Now:    func() time.Time { return s.now },
		Zone:   func() *time.Location { return time.FixedZone("WIB", 7*3600) },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	s.manager = New(s.config)

	return s
}

func (s *server) page(t *testing.T) string {
	t.Helper()

	content, err := os.ReadFile(s.config.Page)
	if err != nil {
		t.Fatal(err)
	}

	return string(content)
}

func example() Settings {
	return Settings{Hostname: "ns1.example.net", Address: "192.0.2.1", Name: "Contoh Hosting", Website: "https://www.example.net/id", Locale: "id"}
}

func TestThePageShowsWhoseServerItIs(t *testing.T) {
	s := newServer(t)

	if err := s.manager.Apply(context.Background(), example()); err != nil {
		t.Fatal(err)
	}

	page := s.page(t)
	for _, want := range []string{
		`<html lang="id">`, "<h1>Contoh Hosting</h1>", "DNS beroperasi normal", "ns1.example.net", "192.0.2.1",
		`<a href="https://www.example.net/id" rel="noopener"`, ">www.example.net</a", "2026-12-24 19:05 WIB", `content="noindex, nofollow"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}

	// Nginx has to read the page, and only root the settings.
	for path, mode := range map[string]os.FileMode{s.config.Page: 0o644, s.config.SettingsFile: 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}

		if info.Mode().Perm() != mode {
			t.Errorf("%s has mode %v", filepath.Base(path), info.Mode())
		}
	}

	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(s.config.Page), ".*")); len(leftovers) > 0 {
		t.Errorf("left behind: %v", leftovers)
	}
}

func TestThePageWithoutABusinessShowsTheServer(t *testing.T) {
	s := newServer(t)

	if err := s.manager.Apply(context.Background(), Settings{Hostname: "ns1.example.net", Locale: "en"}); err != nil {
		t.Fatal(err)
	}

	page := s.page(t)
	if !strings.Contains(page, "<h1>ns1.example.net</h1>") || !strings.Contains(page, "DNS is working normally") {
		t.Error("the page does not show the server")
	}

	for _, unwanted := range []string{"IP address", "Website", "<a "} {
		if strings.Contains(page, unwanted) {
			t.Errorf("the page has an empty %q", unwanted)
		}
	}
}

func TestThePageFollowsTheDNSServer(t *testing.T) {
	s := newServer(t)

	if err := s.manager.Apply(context.Background(), example()); err != nil {
		t.Fatal(err)
	}

	refresh := func(failures int) string {
		s.failures = failures
		s.now = s.now.Add(time.Minute)

		if err := s.manager.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}

		return s.page(t)
	}

	// Once is PowerDNS restarting.
	if page := refresh(1); !strings.Contains(page, "DNS beroperasi normal") || !strings.Contains(page, "19:06 WIB") {
		t.Error("one failed check shows as trouble, or the time stands still")
	}

	if page := refresh(2); !strings.Contains(page, "DNS sedang bermasalah") || strings.Contains(page, "beroperasi normal") {
		t.Error("a DNS server that does not answer is not in trouble")
	}

	if page := refresh(0); !strings.Contains(page, "DNS beroperasi normal") {
		t.Error("the page stays in trouble")
	}
}

func TestAHostingServerHasNoPage(t *testing.T) {
	s := newServer(t)

	if err := s.manager.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(s.config.Page); !errors.Is(err, os.ErrNotExist) || s.checks != 0 {
		t.Errorf("page: %v, %d checks", err, s.checks)
	}
}

func TestSettingsAreShownAsText(t *testing.T) {
	s := newServer(t)
	settings := example()
	settings.Name = `<script>alert("x")</script> & Co`
	settings.Website = `https://example.net/?a="><b>`

	if err := s.manager.Apply(context.Background(), settings); err != nil {
		t.Fatal(err)
	}

	page := s.page(t)
	if strings.Contains(page, "<script") || strings.Contains(page, "<b>") {
		t.Error("the settings add markup to the page")
	}

	if !strings.Contains(page, "&lt;script&gt;") {
		t.Error("the name is not shown as it is")
	}
}

func TestSettingsThatCannotBeShownAreRefused(t *testing.T) {
	s := newServer(t)

	for name, change := range map[string]func(*Settings){
		"no hostname":             func(v *Settings) { v.Hostname = "" },
		"path as hostname":        func(v *Settings) { v.Hostname = "../etc" },
		"name as address":         func(v *Settings) { v.Address = "example.net" },
		"long name":               func(v *Settings) { v.Name = strings.Repeat("a", MaxName+1) },
		"name over two lines":     func(v *Settings) { v.Name = "Contoh\nHosting" },
		"script as website":       func(v *Settings) { v.Website = "javascript:alert(1)" },
		"website without a host":  func(v *Settings) { v.Website = "https:///id" },
		"website with a password": func(v *Settings) { v.Website = "https://a:b@example.net" },
		"long website":            func(v *Settings) { v.Website = "https://example.net/" + strings.Repeat("a", MaxWebsite) },
		"unknown language":        func(v *Settings) { v.Locale = "xx" },
	} {
		settings := example()
		change(&settings)

		if err := s.manager.Apply(context.Background(), settings); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	if _, err := os.Stat(s.config.SettingsFile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("refused settings were kept: %v", err)
	}
}

func TestEveryLanguageHasEveryText(t *testing.T) {
	for locale, wording := range texts {
		fields := reflect.ValueOf(wording)
		for i := range fields.NumField() {
			if fields.Field(i).String() == "" {
				t.Errorf("%s has no %s", locale, fields.Type().Field(i).Name)
			}
		}
	}
}
