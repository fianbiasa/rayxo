// Package infopage writes the page visitors see at the host name of a DNS
// server (setup.sh --mode dns-server): whose server it is, its name and
// address as a nameserver, and whether it answers.
//
// The agent writes it, not the panel: when the database is down, the panel
// and PowerDNS both stop, and the page has to say so. It is a plain file that
// Nginx serves, so a visitor never reaches the panel or the agent. It names no
// domain, no hosting server, no version and not where the panel is.
package infopage

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"rayxo/agent/internal/validate"
)

const (
	// MaxName is the most characters of a business name.
	MaxName = 80
	// MaxWebsite is the most characters of a website's address.
	MaxWebsite = 200
)

// Settings are what the page shows, chosen in the panel.
type Settings struct {
	// Hostname and Address are the server's name and public IPv4 address as
	// a nameserver.
	Hostname string `json:"hostname"`
	Address  string `json:"address"`
	// Name is the hosting business; without one the page shows only the
	// server. Website is where its name links to.
	Name    string `json:"name"`
	Website string `json:"website"`
	// Locale is the page's language, one of those in texts.
	Locale string `json:"locale"`
}

// Validate returns an error unless the settings can be shown as they are.
func (s Settings) Validate() error {
	if err := validate.Domain(s.Hostname); err != nil {
		return fmt.Errorf("hostname: %w", err)
	}

	if s.Address != "" {
		if address, err := netip.ParseAddr(s.Address); err != nil || address.Zone() != "" {
			return errors.New("the address is not an IP address")
		}
	}

	if utf8.RuneCountInString(s.Name) > MaxName {
		return fmt.Errorf("the name is longer than %d characters", MaxName)
	}

	if !utf8.ValidString(s.Name) || strings.ContainsFunc(s.Name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return errors.New("the name has characters that cannot be shown")
	}

	if s.Website != "" {
		if utf8.RuneCountInString(s.Website) > MaxWebsite {
			return fmt.Errorf("the website is longer than %d characters", MaxWebsite)
		}

		website, err := url.Parse(s.Website)
		if err != nil || (website.Scheme != "https" && website.Scheme != "http") || website.Hostname() == "" || website.User != nil {
			return errors.New("the website is not an http or https address")
		}
	}

	if _, known := texts[s.Locale]; !known {
		return fmt.Errorf("the page is not available in %q", s.Locale)
	}

	return nil
}

// Config says where the page is and how to tell whether the server answers.
type Config struct {
	// SettingsFile keeps the settings, so the page stays right without the
	// panel; it is missing on a hosting server, which has no such page.
	SettingsFile string
	// Page is the file Nginx serves.
	Page string
	// Answers returns an error unless the DNS server answers as it should.
	Answers func(ctx context.Context) error
	// Retry is how long after a failed check it is asked once more, so that
	// PowerDNS restarting does not show as trouble.
	Retry time.Duration
	// Now and Zone are the time of a check and the server's timezone.
	Now    func() time.Time
	Zone   func() *time.Location
	Logger *slog.Logger
}

// DefaultConfig returns the page setup.sh has Nginx serve.
func DefaultConfig(answers func(ctx context.Context) error) Config {
	return Config{
		SettingsFile: "/etc/rayxo/dns-info-page.json",
		Page:         "/var/www/rayxo-dns-info/index.html",
		Answers:      answers,
		Retry:        5 * time.Second,
		Now:          time.Now,
		Zone:         serverZone,
	}
}

// Manager writes the page.
type Manager struct {
	cfg Config
	// mu is held while the settings or the page are written.
	mu sync.Mutex
}

// New returns a Manager for cfg.
func New(cfg Config) *Manager {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	return &Manager{cfg: cfg}
}

// Apply keeps the settings and writes the page with them.
func (m *Manager) Apply(ctx context.Context, settings Settings) error {
	if err := settings.Validate(); err != nil {
		return err
	}

	content, err := json.Marshal(settings)
	if err != nil {
		return err
	}

	answers := m.answers(ctx)

	m.mu.Lock()
	defer m.mu.Unlock()

	if err := replaceFile(m.cfg.SettingsFile, content, 0o600); err != nil {
		return fmt.Errorf("keep the settings of the information page: %w", err)
	}

	return m.write(settings, answers)
}

// Refresh checks the DNS server and writes the page again. Without settings
// there is no page, and nothing is checked.
func (m *Manager) Refresh(ctx context.Context) error {
	if _, err := os.Stat(m.cfg.SettingsFile); errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	answers := m.answers(ctx)

	m.mu.Lock()
	defer m.mu.Unlock()

	// Read only now: Apply may have changed them during the check.
	content, err := os.ReadFile(m.cfg.SettingsFile)
	if err != nil {
		return err
	}

	var settings Settings
	if err := json.Unmarshal(content, &settings); err != nil {
		return fmt.Errorf("read %s: %w", m.cfg.SettingsFile, err)
	}

	if err := settings.Validate(); err != nil {
		return fmt.Errorf("read %s: %w", m.cfg.SettingsFile, err)
	}

	return m.write(settings, answers)
}

// Watch refreshes the page now and every interval until ctx is cancelled.
func (m *Manager) Watch(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		checkCtx, cancel := context.WithTimeout(ctx, interval)
		err := m.Refresh(checkCtx)

		cancel()

		if err != nil && ctx.Err() == nil {
			m.cfg.Logger.Error("the information page could not be written", "error", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// answers reports whether the DNS server answers, asked twice before saying
// that it does not.
func (m *Manager) answers(ctx context.Context) bool {
	err := m.cfg.Answers(ctx)
	if err == nil {
		return true
	}

	select {
	case <-ctx.Done():
	case <-time.After(m.cfg.Retry):
		if err = m.cfg.Answers(ctx); err == nil {
			return true
		}
	}

	m.cfg.Logger.Warn("the DNS server does not answer as it should", "error", err)

	return false
}

//go:embed page.html
var pageSource string

var page = template.Must(template.New("page").Parse(pageSource))

// text is the wording of the page in one language.
type text struct {
	Server, Working, WorkingDetail, Trouble, TroubleDetail string
	Nameserver, Address, Checked, Website, Footer          string
}

var texts = map[string]text{
	"en": {
		Server:        "DNS server",
		Working:       "DNS is working normally",
		WorkingDetail: "This server answers for the domains that use it as a nameserver.",
		Trouble:       "DNS is having trouble",
		TroubleDetail: "This server did not answer the latest check. Domains usually keep working through the other nameserver.",
		Nameserver:    "Nameserver",
		Address:       "IP address",
		Checked:       "Last checked",
		Website:       "Website",
		Footer:        "Checked automatically every minute.",
	},
	"id": {
		Server:        "Server DNS",
		Working:       "DNS beroperasi normal",
		WorkingDetail: "Server ini menjawab untuk domain yang memakainya sebagai nameserver.",
		Trouble:       "DNS sedang bermasalah",
		TroubleDetail: "Server ini tidak menjawab pengecekan terakhir. Domain biasanya tetap bisa dibuka lewat nameserver yang lain.",
		Nameserver:    "Nameserver",
		Address:       "Alamat IP",
		Checked:       "Terakhir dicek",
		Website:       "Website",
		Footer:        "Dicek otomatis setiap menit.",
	},
}

// write renders the page. The caller holds mu.
func (m *Manager) write(settings Settings, answers bool) error {
	now := m.cfg.Now().In(m.cfg.Zone())

	website := ""
	if parsed, err := url.Parse(settings.Website); err == nil {
		website = parsed.Host
	}

	var content bytes.Buffer
	if err := page.Execute(&content, map[string]any{
		"Settings":    settings,
		"Text":        texts[settings.Locale],
		"Answers":     answers,
		"WebsiteHost": website,
		"Checked":     now.Format("2006-01-02 15:04 MST"),
		"CheckedISO":  now.Format(time.RFC3339),
	}); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(m.cfg.Page), 0o755); err != nil {
		return err
	}

	return replaceFile(m.cfg.Page, content.Bytes(), 0o644)
}

// serverZone is the server's timezone as it is now: the panel can change it
// while the agent runs, and time.Local is read only once.
func serverZone() *time.Location {
	content, err := os.ReadFile("/etc/localtime")
	if err != nil {
		return time.UTC
	}

	zone, err := time.LoadLocationFromTZData("Local", content)
	if err != nil {
		return time.UTC
	}

	return zone
}

// replaceFile puts content in the file at path in one step.
func replaceFile(path string, content []byte, mode fs.FileMode) error {
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}

	defer os.Remove(file.Name())
	defer file.Close()

	if err := file.Chmod(mode); err != nil {
		return err
	}

	if _, err := file.Write(content); err != nil {
		return err
	}

	if err := file.Close(); err != nil {
		return err
	}

	return os.Rename(file.Name(), path)
}
