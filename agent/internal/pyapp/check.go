package pyapp

import (
	"strings"

	"rayxo/agent/internal/drift"
)

// Check reports whether a domain's Python app systemd unit and environment
// file on disk differ from what RAYXO would write, without changing them.
func (m *Manager) Check(app App) (drift.Report, error) {
	unit, err := m.renderUnit(app)
	if err != nil {
		return drift.Report{}, err
	}

	var report drift.Report
	// The env file holds the account's own secrets, so its diff is masked; the
	// systemd unit has none.
	report.Add(drift.CompareFileMasked("python-env", m.envPath(app.Domain), m.renderEnv(app), maskEnv))
	report.Add(drift.CompareFile("python-unit", m.unitPath(app.Domain), unit))

	return report, nil
}

// publicEnvKeys are the variables RAYXO itself sets, which are safe to show in
// a drift diff; every other line is an account-supplied value and is hidden.
var publicEnvKeys = func() map[string]bool {
	keys := map[string]bool{}

	for _, pair := range defaultEnv {
		keys[pair[0]] = true
	}

	for _, key := range controlledEnvKeys {
		keys[key] = true
	}

	return keys
}()

// maskEnv hides the value of every account-supplied environment variable so a
// drift diff shown in the panel never leaks a secret the account set. RAYXO's
// own defaults stay visible, even when the account set its own value for
// one (such as WEB_CONCURRENCY), which holds no secret.
func maskEnv(line string) string {
	if line == "" || strings.HasPrefix(line, "#") {
		return line
	}

	key, _, ok := strings.Cut(line, "=")
	if !ok || publicEnvKeys[key] {
		return line
	}

	return key + "=(redacted)"
}
