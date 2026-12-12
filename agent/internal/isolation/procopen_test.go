//go:build integration && linux

package isolation

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The PHP functions that start programs. A website's PHP may call none of
// them, except proc_open on a website that turns it on.
var programFunctions = []string{"exec", "passthru", "shell_exec", "system", "proc_open", "popen", "pcntl_exec"}

// procOpenProbe is what probe.php reports: which program functions the
// website's PHP may call, and what a program it started with proc_open
// printed.
type procOpenProbe struct {
	Callable map[string]bool `json:"callable"`
	Ran      string          `json:"ran"`
	Error    string          `json:"error"`
}

// TestProcOpenIsAllowedOnlyOnTheWebsiteThatTurnsItOn turns proc_open on for
// one website and proves that its PHP can start a program with it, while a
// second website of the same account, served by the same PHP-FPM master,
// still cannot, and that the other program functions stay off on both.
func TestProcOpenIsAllowedOnlyOnTheWebsiteThatTurnsItOn(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	version := newestPHP(t)
	site := createAccount(t, "proc"+randomHex(t, 3), version)

	// A second website of the same account; deleting the account removes it.
	other := site
	other.domain = "other-" + site.domain

	if _, err := callAgent("web.apply_domain", map[string]any{
		"username":    other.Username,
		"domain":      other.domain,
		"php_version": version,
	}); err != nil {
		t.Fatalf("web.apply_domain %s: %v", other.domain, err)
	}

	waitForWebsite(t, other.domain)

	for _, website := range []account{site, other} {
		writeAs(t, website, filepath.Join(website.docroot(), "probe.php"), probePHP(t))
		refuseProgramFunctions(t, website.domain, "before proc_open is turned on", probeUntil(t, website.domain, answered), "")
	}

	if t.Failed() {
		t.Fatal("the checks below would prove nothing while PHP may start programs before proc_open is turned on")
	}

	if _, err := callAgent("web.apply_domain", map[string]any{
		"username":    site.Username,
		"domain":      site.domain,
		"php_version": version,
		"proc_open":   true,
	}); err != nil {
		t.Fatalf("turn proc_open on for %s: %v", site.domain, err)
	}

	on := probeUntil(t, site.domain, mayProcOpen)
	if on.Ran != "proc-open-ran" {
		t.Errorf("%s's PHP may call proc_open, but the program it started printed %q (error %q)", site.domain, on.Ran, on.Error)
	}

	refuseProgramFunctions(t, site.domain, "with only proc_open turned on", on, "proc_open")

	// The master has reloaded the pools of both websites by now.
	refuseProgramFunctions(t, other.domain, "though only "+site.domain+" turned proc_open on", probeUntil(t, other.domain, answered), "")
}

// refuseProgramFunctions fails the test for every program function but
// allowed that probe says domain's PHP may call.
func refuseProgramFunctions(t *testing.T, domain, when string, probe procOpenProbe, allowed string) {
	t.Helper()

	for _, function := range programFunctions {
		if function != allowed && probe.Callable[function] {
			t.Errorf("%s's PHP may call %s %s", domain, function, when)
		}
	}
}

// probePHP is a script that reports, as JSON, which program functions its
// PHP may call, and starts /bin/echo with proc_open when it may.
func probePHP(t *testing.T) string {
	t.Helper()

	functions, err := json.Marshal(programFunctions)
	if err != nil {
		t.Fatal(err)
	}

	return fmt.Sprintf(`<?php
$disabled = array_map('trim', explode(',', (string) ini_get('disable_functions')));
$report = ['callable' => [], 'ran' => '', 'error' => ''];
foreach (%s as $function) {
    $report['callable'][$function] = function_exists($function) && ! in_array($function, $disabled, true);
}
if ($report['callable']['proc_open']) {
    $process = @proc_open(['/bin/echo', 'proc-open-ran'], [1 => ['pipe', 'w']], $pipes);
    if ($process === false) {
        $report['error'] = error_get_last()['message'] ?? 'proc_open failed';
    } else {
        $report['ran'] = trim((string) stream_get_contents($pipes[1]));
        fclose($pipes[1]);
        proc_close($process);
    }
}
header('Content-Type: application/json');
echo json_encode($report);
`, functions)
}

// probeUntil asks domain's probe.php until its report satisfies ready, for
// at most 30 seconds: the agent returns before PHP-FPM has reloaded the
// account's pools, and until then a website answers with its old pool, or
// not at all.
func probeUntil(t *testing.T, domain string, ready func(procOpenProbe) bool) procOpenProbe {
	t.Helper()

	deadline := time.Now().Add(30 * time.Second)

	for {
		probe, err := tryProbe(domain)
		if err == nil && ready(probe) {
			return probe
		}

		if time.Now().After(deadline) {
			if err == nil {
				err = fmt.Errorf("it still reports %+v", probe)
			}

			t.Fatalf("%s/probe.php after 30 seconds: %v", domain, err)
		}

		time.Sleep(250 * time.Millisecond)
	}
}

// answered accepts any report.
func answered(procOpenProbe) bool {
	return true
}

// mayProcOpen accepts a report in which PHP may call proc_open.
func mayProcOpen(probe procOpenProbe) bool {
	return probe.Callable["proc_open"]
}

// tryProbe asks domain's probe.php for its report once.
func tryProbe(domain string) (procOpenProbe, error) {
	var probe procOpenProbe

	status, _, body, err := tryFetch("http://" + domain + "/probe.php")
	if err != nil {
		return probe, err
	}

	if status != http.StatusOK {
		return probe, fmt.Errorf("answered %d: %s", status, excerpt(body))
	}

	if err := json.Unmarshal([]byte(body), &probe); err != nil {
		return probe, fmt.Errorf("%w: %s", err, excerpt(body))
	}

	return probe, nil
}
