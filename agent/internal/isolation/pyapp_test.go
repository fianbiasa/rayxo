//go:build integration && linux

package isolation

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"rayxo/agent/internal/client"
	"rayxo/agent/internal/pyapp"
)

// flaskApp is a WSGI app that says which variable it read and which gunicorn
// master runs it.
const flaskApp = `import os

from flask import Flask

app = Flask(__name__)


@app.get("/")
def index():
    return f"flask {os.environ.get('GREETING', '')} master={os.getppid()}"
`

// fastAPIApp is an ASGI app that says which variable it read.
const fastAPIApp = `import os

from fastapi import FastAPI

app = FastAPI()


@app.get("/")
def index():
    return {"app": "fastapi", "greeting": os.environ.get("GREETING", "")}
`

// pythonApp is one website of the test account and the app it runs.
type pythonApp struct {
	site     account
	kind     string
	module   string
	files    map[string]string
	greeting string
	// answer is what the app's home page holds once it serves.
	answer string
}

// TestPythonAppsServeTheirDomains runs a Flask (WSGI) and a FastAPI (ASGI)
// app as one hosting account, through the agent the way the panel does
// (virtualenv, service, website), and proves that each answers on its domain
// with the variable it was given, that a restart starts a new gunicorn, that a
// suspended account's apps stop and its domains answer 503 until it is
// unsuspended, that the account can make a virtualenv and use pip in its SSH
// jail, that turning an app off gives the domain back to PHP, and that
// deleting the account leaves no socket folder in /run.
func TestPythonAppsServeTheirDomains(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	version := newestPHP(t)
	username := "py" + randomHex(t, 3)

	// Runs after the account.delete that createAccount registers (cleanups run
	// last first), once the apps are gone too, as the panel deletes them.
	t.Cleanup(func() {
		if _, err := os.Lstat("/run/rayxo-pyapp/" + username); !os.IsNotExist(err) {
			t.Errorf("/run/rayxo-pyapp/%s is still there after the account was deleted (%v)", username, err)
		}
	})

	site := createAccount(t, username, version)

	// The ASGI app gets a website of its own; deleting the account removes it.
	asgiSite := site
	asgiSite.domain = "asgi-" + site.domain

	if _, err := callAgent("web.apply_domain", map[string]any{
		"username":    asgiSite.Username,
		"domain":      asgiSite.domain,
		"php_version": version,
	}); err != nil {
		t.Fatalf("web.apply_domain %s: %v", asgiSite.domain, err)
	}

	waitForWebsite(t, asgiSite.domain)

	flask := pythonApp{
		site:   site,
		kind:   "wsgi",
		module: "app:app",
		files:  map[string]string{"requirements.txt": "flask\n", "app.py": flaskApp},
		// Spaces at the ends and a backslash, which systemd would change in
		// an unquoted value, so RAYXO quotes it; inside the double quotes,
		// the quotes, the $ signs and the backticks must then be escaped.
		greeting: " wsgi-" + randomHex(t, 4) + ` "q" 'a' \b $HOME ${PATH} ` + "`id` ",
	}
	flask.answer = "flask " + flask.greeting + " master="

	fastAPI := pythonApp{
		site:   asgiSite,
		kind:   "asgi",
		module: "main:app",
		files:  map[string]string{"requirements.txt": "fastapi\n", "main.py": fastAPIApp},
		// What systemd keeps in an unquoted value, so RAYXO leaves it
		// unquoted: quotes inside it and a $ it does not expand.
		greeting: "asgi-" + randomHex(t, 4) + ` it's "$HOME"`,
	}

	greeting, err := json.Marshal(fastAPI.greeting)
	if err != nil {
		t.Fatal(err)
	}

	fastAPI.answer = `"greeting":` + string(greeting)

	apps := []pythonApp{flask, fastAPI}

	for _, app := range apps {
		startPythonApp(t, app, version)
	}

	if t.Failed() {
		t.Fatal("the apps do not serve, so the checks below would prove nothing")
	}

	// The env file holds the account's secrets: only its own user reads it.
	for _, app := range apps {
		env := "/etc/rayxo-pyapp/" + app.site.domain + ".env"
		if got := statOf(t, env); got != "600 "+app.site.Username {
			t.Errorf("%s is %s, want 600 owned by %s", env, got, app.site.Username)
		}
	}

	// Only the account and Nginx may enter the folder of its sockets.
	if got := statOf(t, "/run/rayxo-pyapp/"+site.Username); got != "3772 root" {
		t.Errorf("/run/rayxo-pyapp/%s is %s, want 3772 owned by root", site.Username, got)
	}

	noLinkLeadsNginxElsewhere(t, flask)
	restartPythonApp(t, flask)
	suspendStopsPythonApps(t, site, apps)
	pipWorksInTheJail(t, site)
	turnPythonAppOff(t, flask, version)
}

// startPythonApp sets the app up the way the panel does: the account's files,
// then its virtualenv, then its service, and only once it runs the website
// that proxies to it.
func startPythonApp(t *testing.T, app pythonApp, phpVersion string) {
	t.Helper()

	for name, content := range app.files {
		writeAs(t, app.site, filepath.Join(app.site.docroot(), name), content)
	}

	params := map[string]any{"username": app.site.Username, "domain": app.site.domain, "type": app.kind}

	// pip downloads the app's packages: give it the time the panel does.
	if _, err := callAgentWithin(30*time.Minute, "pyapp.venv", params); err != nil {
		t.Errorf("pyapp.venv %s: %v", app.site.domain, err)

		return
	}

	params["module"] = app.module
	params["env"] = map[string]string{"GREETING": app.greeting}

	if _, err := callAgent("pyapp.provision", params); err != nil {
		t.Errorf("pyapp.provision %s: %v", app.site.domain, err)

		return
	}

	t.Cleanup(func() {
		if _, err := callAgent("pyapp.deprovision", map[string]any{"username": app.site.Username, "domain": app.site.domain}); err != nil {
			t.Errorf("pyapp.deprovision %s: %v", app.site.domain, err)
		}
	})

	if _, err := callAgent("web.apply_domain", map[string]any{
		"username":    app.site.Username,
		"domain":      app.site.domain,
		"php_version": phpVersion,
		"python_app":  true,
	}); err != nil {
		t.Errorf("web.apply_domain %s with its Python app: %v", app.site.domain, err)

		return
	}

	body := waitForAnswer(t, app.site.domain, "/", http.StatusOK, app.answer)
	t.Logf("%s (%s) answers: %s", app.site.domain, app.kind, body)
}

// noLinkLeadsNginxElsewhere puts a link to a socket of the server, which only
// Nginx may use, where the app listens. Nginx has to refuse it: the website of
// an account may not reach what the account itself cannot, such as the app of
// another account. The restart that follows makes the app's own socket again.
func noLinkLeadsNginxElsewhere(t *testing.T, app pythonApp) {
	t.Helper()

	const elsewhere = "/run/rayxo/terminal.sock"

	if _, err := os.Stat(elsewhere); err != nil {
		t.Fatalf("no socket to link to: %v", err)
	}

	runAs(t, app.site, "ln", "-sfn", elsewhere, pyapp.SocketPath(pyapp.SocketRoot, app.site.Username, app.site.domain))

	if status, body := get(t, app.site.domain, "/"); status != http.StatusBadGateway {
		t.Errorf("a link of the account led Nginx to %s, which answers %d: %s", elsewhere, status, body)
	}
}

// restartPythonApp restarts the app and proves a new gunicorn master serves
// it afterwards.
func restartPythonApp(t *testing.T, app pythonApp) {
	t.Helper()

	before := mainPID(t, app.site.domain)

	if _, err := callAgent("pyapp.restart", map[string]any{"username": app.site.Username, "domain": app.site.domain}); err != nil {
		t.Fatalf("pyapp.restart %s: %v", app.site.domain, err)
	}

	after := mainPID(t, app.site.domain)
	if after == 0 || after == before {
		t.Errorf("after a restart the app of %s runs as pid %d, before as %d", app.site.domain, after, before)
	}

	// The worker that answers is a child of the new master.
	waitForAnswer(t, app.site.domain, "/", http.StatusOK, app.answer+strconv.Itoa(after))
}

// suspendStopsPythonApps suspends the account: its apps stop and its domains
// answer 503, until it is unsuspended and they serve again.
func suspendStopsPythonApps(t *testing.T, site account, apps []pythonApp) {
	t.Helper()

	if _, err := callAgent("account.suspend", map[string]any{"username": site.Username}); err != nil {
		t.Fatalf("account.suspend %s: %v", site.Username, err)
	}

	for _, app := range apps {
		waitForAnswer(t, app.site.domain, "/", http.StatusServiceUnavailable, "")

		if state := unitState(app.site.domain); state == "active" {
			t.Errorf("the app of %s still runs while its account is suspended", app.site.domain)
		}
	}

	if _, err := callAgent("account.unsuspend", map[string]any{"username": site.Username}); err != nil {
		t.Fatalf("account.unsuspend %s: %v", site.Username, err)
	}

	for _, app := range apps {
		waitForAnswer(t, app.site.domain, "/", http.StatusOK, app.answer)
	}
}

// pipWorksInTheJail turns SSH on for the account and makes a virtualenv and
// installs a package with pip inside its jail, the way it would over SSH.
func pipWorksInTheJail(t *testing.T, site account) {
	t.Helper()

	if _, err := callAgent("account.set_ssh", map[string]any{"username": site.Username, "enabled": true}); err != nil {
		t.Fatalf("account.set_ssh %s: %v", site.Username, err)
	}

	t.Cleanup(func() {
		if _, err := callAgent("account.set_ssh", map[string]any{"username": site.Username, "enabled": false}); err != nil {
			t.Errorf("turn SSH off for %s: %v", site.Username, err)
		}
	})

	venv := filepath.Join(site.Home, "jail-venv")

	inJail(t, site, "/usr/bin/python3", "-m", "venv", venv)
	inJail(t, site, venv+"/bin/python3", "-m", "pip", "install", "--no-input", "--disable-pip-version-check", "--progress-bar", "off", "six")

	if out := inJail(t, site, venv+"/bin/python3", "-c", "import six; print('six', six.__version__)"); !strings.HasPrefix(out, "six ") {
		t.Errorf("the package pip installed in the jail does not import: %s", out)
	}
}

// turnPythonAppOff gives the domain back to PHP the way the panel does: the
// website first, then the app's service.
func turnPythonAppOff(t *testing.T, app pythonApp, phpVersion string) {
	t.Helper()

	if _, err := callAgent("web.apply_domain", map[string]any{
		"username":    app.site.Username,
		"domain":      app.site.domain,
		"php_version": phpVersion,
	}); err != nil {
		t.Fatalf("web.apply_domain %s back to PHP: %v", app.site.domain, err)
	}

	if _, err := callAgent("pyapp.deprovision", map[string]any{"username": app.site.Username, "domain": app.site.domain}); err != nil {
		t.Fatalf("pyapp.deprovision %s: %v", app.site.domain, err)
	}

	writeAs(t, app.site, filepath.Join(app.site.docroot(), "back.php"), "<?php echo 'php-' . PHP_MAJOR_VERSION;")
	waitForAnswer(t, app.site.domain, "/back.php", http.StatusOK, "php-")

	if _, err := os.Stat("/etc/systemd/system/rayxo-pyapp-" + app.site.domain + ".service"); !os.IsNotExist(err) {
		t.Errorf("the unit of %s's app is still there after it was turned off (%v)", app.site.domain, err)
	}
}

// waitForAnswer asks domain for path until it answers status with a body
// that holds want, for at most a minute: the web servers reload in the
// background after the agent returns, and an app may take a moment to start.
func waitForAnswer(t *testing.T, domain, path string, status int, want string) string {
	t.Helper()

	deadline := time.Now().Add(time.Minute)

	for {
		got, _, body, err := tryFetch("http://" + domain + path)
		if err == nil && got == status && strings.Contains(body, want) {
			// Nginx's old workers may still take a connection or two.
			time.Sleep(300 * time.Millisecond)

			return body
		}

		if time.Now().After(deadline) {
			t.Fatalf("%s%s answers %d %q (%v) after a minute, want %d with %q", domain, path, got, excerpt(body), err, status, want)
		}

		time.Sleep(500 * time.Millisecond)
	}
}

// mainPID is the pid of the gunicorn master of domain's app.
func mainPID(t *testing.T, domain string) int {
	t.Helper()

	out, err := exec.Command("systemctl", "show", "--property=MainPID", "--value", "rayxo-pyapp-"+domain+".service").Output()
	if err != nil {
		t.Fatalf("systemctl show %s: %v", domain, err)
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("MainPID of %s: %v", domain, err)
	}

	return pid
}

// unitState is the ActiveState of domain's app.
func unitState(domain string) string {
	out, _ := exec.Command("systemctl", "is-active", "rayxo-pyapp-"+domain+".service").Output()

	return strings.TrimSpace(string(out))
}

// statOf is the octal mode and owner of path.
func statOf(t *testing.T, path string) string {
	t.Helper()

	out, err := exec.Command("stat", "-c", "%a %U", path).Output()
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}

	return strings.TrimSpace(string(out))
}

// inJail runs a program as the account inside its SSH jail, as a login there
// would, and fails the test when it does not succeed.
func inJail(t *testing.T, as account, program string, args ...string) string {
	t.Helper()

	command := append([]string{
		"--userspec=" + strconv.Itoa(as.UID) + ":" + strconv.Itoa(as.GID),
		filepath.Join("/var/lib/rayxo/jail", as.Username),
		"/usr/bin/env", "-i", "HOME=" + as.Home, "PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8",
		program,
	}, args...)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	out, err := exec.CommandContext(ctx, "chroot", command...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s in the jail of %s: %v\n%s", program, strings.Join(args, " "), as.Username, err, out)
	}

	return strings.TrimSpace(string(out))
}

// callAgentWithin is callAgent with a timeout of its own, for a method that
// may run long.
func callAgentWithin(timeout time.Duration, method string, params any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	result, err := client.Call(ctx, *socketPath, method, params)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}

	return result, nil
}
