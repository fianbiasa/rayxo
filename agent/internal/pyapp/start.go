package pyapp

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	// probeTimeout bounds one request to the app.
	probeTimeout = 5 * time.Second
	// maxProbeBody is how much of a header or an answer the probe reads.
	maxProbeBody = 64 << 10
	// maxMessage bounds what an error shows of the app's own output.
	maxMessage = 300
	// journalLines is how much of the app's journal a failed start is read
	// from.
	journalLines = "200"
)

var (
	// gunicornPrefix starts every line gunicorn logs: [time] [pid] [LEVEL].
	gunicornPrefix = regexp.MustCompile(`^\[[^\]]*\] \[[0-9]+\] \[[A-Z]+\] `)
	// exceptionLine is the last line of a Python traceback, such as
	// "ModuleNotFoundError: No module named 'flask'".
	exceptionLine = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*(Error|Exception|Exit|Interrupt)(: .*)?$`)
)

// startNoise are lines of a failed start that say nothing about why: gunicorn
// starting and stopping, the head of a traceback, and systemd's own lines
// about the service.
var startNoise = []string{
	"Starting gunicorn", "Listening at:", "Using worker:", "Booting worker", "Worker exiting",
	"Worker (pid:", "Shutting down: Master", "Reason: ", "Exception in worker process",
	"Traceback (most recent call last)", "Handling signal",
	"Main process exited", "Failed with result", "Scheduled restart job", "Start request repeated",
	"Started ", "Starting ", "Stopped ", "Stopping ", "Deactivated successfully", "Consumed ",
}

// waitForStart waits until the app of domain answers an HTTP request on its
// socket. It fails as soon as the service stops or systemd restarts it, with
// the line of its output that says why; an app still starting when
// StartTimeout passes is left to finish, as a large app may take its time to
// load while its service stays up. An app of a suspended account does not
// start at all, so there is nothing to wait for.
func (m *Manager) waitForStart(ctx context.Context, user, domain string, since time.Time) error {
	if m.suspended(user) {
		return nil
	}

	unit := m.unitName(domain)
	socket := m.socketPath(user, domain)

	_, baseline, err := m.serviceState(ctx, unit)
	if err != nil {
		return err
	}

	deadline := time.Now().Add(m.cfg.StartTimeout)

	for {
		probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
		probeErr := m.cfg.Probe(probeCtx, socket, domain)

		cancel()

		if probeErr == nil {
			return nil
		}

		state, restarts, err := m.serviceState(ctx, unit)
		if err != nil {
			return err
		}

		if state != "active" || restarts > baseline {
			return m.startFailure(ctx, unit, since)
		}

		if time.Now().After(deadline) {
			slog.Warn("Python app still starting; not waiting for it any longer", "domain", domain, "error", probeErr)

			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.cfg.PollInterval):
		}
	}
}

// serviceState reads the service's ActiveState and how often systemd has
// restarted it on its own.
func (m *Manager) serviceState(ctx context.Context, unit string) (string, int, error) {
	out, err := m.cfg.Run(ctx, systemctlProgram, "show", "--property=ActiveState,NRestarts", unit)
	if err != nil {
		return "", 0, fmt.Errorf("systemctl show %s: %w", unit, err)
	}

	state, restarts := "", 0

	for line := range strings.Lines(string(out)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")

		switch key {
		case "ActiveState":
			state = value
		case "NRestarts":
			restarts, _ = strconv.Atoi(value)
		}
	}

	return state, restarts, nil
}

// startFailure is the error of an app that stopped right after it started,
// with the line of its journal since then that says why.
func (m *Manager) startFailure(ctx context.Context, unit string, since time.Time) error {
	out, err := m.cfg.Run(ctx, journalctlProgram,
		"--unit="+unit,
		"--since=@"+strconv.FormatInt(since.Unix()-1, 10),
		"--no-pager", "--output=cat", "--lines="+journalLines,
	)
	if err != nil {
		slog.Warn("could not read the journal of a Python app", "unit", unit, "error", err)
	}

	if line := startMessage(string(out)); line != "" {
		return errorf("the Python app stopped right after it started: %s", line)
	}

	return errorf("the Python app stopped right after it started")
}

// startMessage picks the line of a failed start's journal that says why: the
// last line of a Python traceback when there is one, such as
// "ModuleNotFoundError: No module named 'flask'", otherwise the last line that
// is not noise, such as gunicorn's "Failed to find attribute 'app' in
// 'main'.".
func startMessage(journal string) string {
	var exception, last string

	for raw := range strings.Lines(journal) {
		line := strings.TrimRight(raw, "\r\n")

		// The frames of a traceback are indented.
		if line == "" || line[0] == ' ' || line[0] == '\t' {
			continue
		}

		line = strings.TrimSpace(gunicornPrefix.ReplaceAllString(line, ""))
		if line == "" || noise(line) {
			continue
		}

		if exceptionLine.MatchString(line) {
			exception = line
		}

		last = line
	}

	if exception != "" {
		return clean(exception)
	}

	return clean(last)
}

func noise(line string) bool {
	for _, text := range startNoise {
		if strings.Contains(line, text) {
			return true
		}
	}

	return false
}

// clean makes text safe to show: no control characters, at most maxMessage
// runes.
func clean(text string) string {
	var b strings.Builder

	count := 0

	for _, r := range text {
		if count == maxMessage {
			b.WriteString("…")

			break
		}

		if unicode.IsControl(r) {
			continue
		}

		b.WriteRune(r)
		count++
	}

	return strings.TrimSpace(b.String())
}

// probe asks the app on socket for its home page as domain, once: any HTTP
// answer means it serves. Redirects are not followed, and only a little of
// the answer is read.
func probe(ctx context.Context, socket, domain string) error {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer

			return dialer.DialContext(ctx, "unix", socket)
		},
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: maxProbeBody,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+domain+"/", nil)
	if err != nil {
		return err
	}

	request.Header.Set("User-Agent", "rayxod (start check)")

	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxProbeBody))

	return nil
}
