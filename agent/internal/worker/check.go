package worker

import (
	"path/filepath"
	"strings"

	"rayxo/agent/internal/drift"
)

// Check reports whether the units and the environment file of a process
// differ from what RAYXO would write, without changing them.
func (m *Manager) Check(w Worker) (drift.Report, error) {
	var report drift.Report

	report.Add(drift.CompareFileMasked("worker-env", m.envPath(w.User, w.ID), m.renderEnv(w), maskCommand))

	for number := 1; number <= w.Copies; number++ {
		unit, err := m.renderUnit(w, number)
		if err != nil {
			return drift.Report{}, err
		}

		report.Add(drift.CompareFile("worker-unit", filepath.Join(m.cfg.UnitDir, unitName(w.User, w.ID, number)), unit))
	}

	extra, err := m.units(w.User, func(id, number int) bool { return id == w.ID && number > w.Copies })
	if err != nil {
		return drift.Report{}, err
	}

	for _, unit := range extra {
		report.Add(drift.CompareAbsent("worker-unit", filepath.Join(m.cfg.UnitDir, unit)))
	}

	return report, nil
}

// maskCommand hides the command, which may hold a password of the account.
func maskCommand(line string) string {
	if strings.HasPrefix(line, "RAYXO_COMMAND=") {
		return "RAYXO_COMMAND=(redacted)"
	}

	return line
}
