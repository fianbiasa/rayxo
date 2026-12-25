//go:build integration && linux

package isolation

import (
	"bufio"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// nodeServer is an app that says what it was asked for, and by which name;
// /stream answers in two pieces, three seconds apart.
const nodeServer = `const http = require('http');
http.createServer((request, response) => {
    if (request.url === '/stream') {
        response.write('first\n');
        setTimeout(() => response.end('last\n'), 3000);
        return;
    }
    response.setHeader('X-Frame-Options', 'ALLOWALL');
    response.end('app ' + request.url + ' host=' + request.headers.host);
}).listen(process.env.PORT);
`

// requestReport says how PHP was asked: by which name, for what, and whether
// the visitor uses HTTPS.
const requestReport = `<?php
header('X-Frame-Options: ALLOWALL');
header('X-Powered-By: test');
echo 'host=', $_SERVER['HTTP_HOST'], ' forwarded=', $_SERVER['HTTP_X_FORWARDED_HOST'] ?? '-', ' uri=', $_SERVER['REQUEST_URI'], ' https=', $_SERVER['HTTPS'] ?? 'off';
`

// TestWebsitesAnswerTheWayTheirOwnersSet gives real websites Nginx rules
// through the agent, the way the panel does, and proves that their headers
// reach PHP pages and static files alike, that a path another website answers
// gets there with the address unchanged, over HTTP and HTTPS, and never opens
// a folder with a password or shows PHP as text, that an app's static folder
// comes from disk without letting a link lead out of the account, and that an
// administrator's own configuration is used, or refused with the reason and
// without harm.
func TestWebsitesAnswerTheWayTheirOwnersSet(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	version := newestPHP(t)
	site := createAccount(t, "rule"+randomHex(t, 3), version)
	stranger := createAccount(t, "strg"+randomHex(t, 3), version)

	// The websites a path leads to; deleting the account removes them.
	api, app := site, site
	// By a name like that of the file that suspends an account, which its
	// vhosts include.
	api.domain = "suspended." + site.domain
	app.domain = "app-" + site.domain

	for _, website := range []account{api, app} {
		if _, err := callAgent("web.apply_domain", map[string]any{"username": website.Username, "domain": website.domain, "php_version": version}); err != nil {
			t.Fatalf("web.apply_domain %s: %v", website.domain, err)
		}

		waitForWebsite(t, website.domain)
	}

	apply := func(t *testing.T, website account, params map[string]any) {
		t.Helper()

		full := map[string]any{"username": website.Username, "domain": website.domain, "php_version": version}
		for key, value := range params {
			full[key] = value
		}

		if _, err := callAgent("web.apply_domain", full); err != nil {
			t.Fatalf("web.apply_domain %s: %v", website.domain, err)
		}
	}

	writeAs(t, site, filepath.Join(site.docroot(), "page.php"), requestReport)
	writeAs(t, site, filepath.Join(site.docroot(), "style.css"), "body {}")
	writeAs(t, api, filepath.Join(api.docroot(), "index.php"), requestReport)
	writeAs(t, api, filepath.Join(api.docroot(), ".htaccess"), "RewriteEngine On\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteRule ^ index.php [L]\n")

	// What must never be seen: the source of the first website's own PHP, at
	// the path another one answers.
	leak := "rayxo-source-" + randomHex(t, 8)
	writeAs(t, site, filepath.Join(mkdirAs(t, site, filepath.Join(site.docroot(), "api")), "config.php"), "<?php // "+leak+"\n")

	hashed, err := exec.Command("openssl", "passwd", "-6", "a-test-password").Output()
	if err != nil {
		t.Fatal(err)
	}

	hash := strings.TrimSpace(string(hashed))

	t.Run("headers", func(t *testing.T) {
		longest := "X-" + strings.Repeat("a", 44)

		apply(t, site, map[string]any{"headers": []map[string]any{
			{"path": "/", "name": "X-Frame-Options", "value": "DENY"},
			{"path": "/", "name": "X-Powered-By", "value": ""},
			// The longest name Nginx has room for.
			{"path": "/", "name": longest, "value": "1"},
			{"path": "/page.php", "name": longest, "value": "2"},
			{"path": "/style.css", "name": "Access-Control-Allow-Origin", "value": `"quoted"; {braces} #hash`},
		}})

		waitForHeader(t, "http://"+site.domain+"/page.php", "X-Frame-Options", "DENY")

		for path, cors := range map[string]string{"/page.php": "", "/style.css": `"quoted"; {braces} #hash`, "/missing.png": ""} {
			_, header, _ := request(t, site.domain, path)
			if got := header.Values("X-Frame-Options"); len(got) != 1 || got[0] != "DENY" {
				t.Errorf("%s: X-Frame-Options = %q, want DENY once", path, got)
			}

			if got := header.Get("Access-Control-Allow-Origin"); got != cors {
				t.Errorf("%s: Access-Control-Allow-Origin = %q, want %q", path, got, cors)
			}

			if got := header.Get("X-Powered-By"); got != "" {
				t.Errorf("%s still says X-Powered-By: %q", path, got)
			}
		}
	})

	t.Run("a path another website answers", func(t *testing.T) {
		rules := map[string]any{
			"routes": []map[string]any{{"path": "/api", "target": api.domain}, {"path": "/gone", "target": "gone-" + site.domain}},
			"protected_directories": []map[string]any{
				{"path": "/api/private", "realm": "Private", "users": []map[string]any{{"name": "siti", "hash": hash}}},
			},
		}
		apply(t, site, rules)

		want := "host=" + api.domain + " forwarded=" + site.domain + " uri=/api/users?a=1&b=%20 https=off"
		waitForAnswer(t, site.domain, "/api/users?a=1&b=%20", http.StatusOK, want)

		// PHP of the first website under that path: the other one answers.
		if _, body := get(t, site.domain, "/api/config.php"); strings.Contains(body, leak) {
			t.Error("/api/config.php shows the source of the first website's PHP")
		}

		// The rest is still the first website's own.
		if _, body := get(t, site.domain, "/page.php"); !strings.HasPrefix(body, "host="+site.domain+" ") {
			t.Errorf("/page.php = %q", excerpt(body))
		}

		for _, path := range []string{"/api/private", "/api/private/x", "//api/private/x", "/api/./private/x", "/api/x/../private/y", "/api/%70rivate/x"} {
			if status, body := get(t, site.domain, path); status != http.StatusUnauthorized {
				t.Errorf("%s => %d without a password: %q", path, status, excerpt(body))
			}
		}

		// A website that is not there answers nothing, least of all the files
		// of the first one.
		writeAs(t, site, filepath.Join(mkdirAs(t, site, filepath.Join(site.docroot(), "gone")), "config.php"), "<?php // "+leak+"\n")

		if status, body := get(t, site.domain, "/gone/config.php"); status != http.StatusNotFound || strings.Contains(body, leak) {
			t.Errorf("/gone/config.php => %d %q, want 404", status, excerpt(body))
		}

		// The other website reached its limit: through this path too.
		apply(t, api, map[string]any{"suspended": true})
		waitForAnswer(t, site.domain, "/api/users", http.StatusServiceUnavailable, "")
		apply(t, api, nil)
		waitForAnswer(t, site.domain, "/api/users", http.StatusOK, "host="+api.domain)
	})

	t.Run("over HTTPS", func(t *testing.T) {
		certificate, key := selfSignedCertificate(t, site.domain, api.domain)

		for _, website := range []account{api, site} {
			if _, err := callAgent("ssl.install", map[string]any{"username": website.Username, "domain": website.domain, "certificate": string(certificate), "private_key": string(key)}); err != nil {
				t.Fatalf("ssl.install %s: %v", website.domain, err)
			}
		}

		secure := map[string]any{"ssl": true, "certificate": "custom", "routes": []map[string]any{{"path": "/api", "target": api.domain}}}
		apply(t, site, secure)

		// First to a website without HTTPS of its own, then with it, when
		// Apache is asked over TLS and tells PHP so.
		waitForBody(t, "https://"+site.domain+"/api/a", "host="+api.domain)
		apply(t, api, map[string]any{"ssl": true, "certificate": "custom"})
		waitForBody(t, "https://"+site.domain+"/api/b", "uri=/api/b https=on")
	})

	t.Run("an app", func(t *testing.T) {
		if _, err := os.Stat("/usr/bin/node"); err != nil {
			t.Skip("Node.js is not installed")
		}

		writeAs(t, app, filepath.Join(app.docroot(), "server.js"), nodeServer)
		static := mkdirAs(t, app, filepath.Join(mkdirAs(t, app, filepath.Join(app.docroot(), ".next")), "static"))
		writeAs(t, app, filepath.Join(static, "chunk-1a2b.js"), "from disk")
		writeAs(t, app, filepath.Join(static, "config.php"), "<?php // "+leak+"\n")
		writeAs(t, app, filepath.Join(app.docroot(), ".next", "secret.json"), leak)

		theirs := filepath.Join(stranger.docroot(), "secret.txt")
		writeAs(t, stranger, theirs, leak)
		symlinkAs(t, app, theirs, filepath.Join(static, "link.txt"))
		symlinkAs(t, app, stranger.docroot(), filepath.Join(static, "folder"))

		if _, err := callAgentWithin(5*time.Minute, "nodeapp.provision", map[string]any{"username": app.Username, "domain": app.domain, "entry": "server.js", "env": map[string]string{}}); err != nil {
			t.Fatalf("nodeapp.provision: %v", err)
		}

		t.Cleanup(func() {
			if _, err := callAgent("nodeapp.deprovision", map[string]any{"username": app.Username, "domain": app.domain}); err != nil {
				t.Errorf("nodeapp.deprovision: %v", err)
			}
		})

		apply(t, app, map[string]any{
			"node_app":       true,
			"headers":        []map[string]any{{"path": "/", "name": "X-Frame-Options", "value": "DENY"}},
			"static_folders": []map[string]any{{"path": "/_next/static", "folder": ".next/static", "cache_seconds": 31536000}},
			"app_streaming":  true, "app_timeout": 60, "app_max_body_mb": 2,
		})
		apply(t, site, map[string]any{
			"routes": []map[string]any{{"path": "/live", "target": app.domain}},
			"protected_directories": []map[string]any{
				{"path": "/live/private", "realm": "Private", "users": []map[string]any{{"name": "siti", "hash": hash}}},
			},
		})

		waitForAnswer(t, app.domain, "/hello", http.StatusOK, "app /hello host="+app.domain)
		// Through the first website, an app is asked by that one's name.
		waitForAnswer(t, site.domain, "/live/x", http.StatusOK, "app /live/x host="+site.domain)

		// An app may take these for the folder with the password.
		for path, want := range map[string]int{
			"/live/private/x": http.StatusUnauthorized, "/live/PRIVATE/x": http.StatusUnauthorized, "/live/%50rivate": http.StatusUnauthorized,
			"/live/private%5cx": http.StatusBadRequest, "/live/x%5c..%5cprivate/y": http.StatusBadRequest,
		} {
			if status, body := get(t, site.domain, path); status != want {
				t.Errorf("%s => %d %q, want %d", path, status, excerpt(body), want)
			}
		}

		status, header, body := request(t, app.domain, "/_next/static/chunk-1a2b.js")
		if status != http.StatusOK || body != "from disk" || header.Get("Cache-Control") != "public, max-age=31536000, immutable" || header.Get("X-Frame-Options") != "DENY" {
			t.Errorf("the static file => %d %q %v", status, excerpt(body), header)
		}

		for _, path := range []string{
			"/_next/static/config.php", "/_next/static/config.PHP", "/_next/static/config.php/x",
			"/_next/static/link.txt", "/_next/static/folder/secret.txt",
			"/_next/static/../secret.json", "/_next/static/%2e%2e/secret.json", "/_next/static/..%2fsecret.json",
		} {
			if _, body := get(t, app.domain, path); strings.Contains(body, leak) {
				t.Errorf("%s shows what it must not", path)
			}
		}

		if took := firstPiece(t, "http://"+app.domain+"/stream"); took > 2*time.Second {
			t.Errorf("the first piece of a streamed answer took %s", took)
		}

		response, err := webClient().Post("http://"+app.domain+"/", "text/plain", strings.NewReader(strings.Repeat("a", 3<<20)))
		if err != nil {
			t.Fatal(err)
		}

		_ = response.Body.Close()

		if response.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("3 MB with a limit of 2 => %d, want 413", response.StatusCode)
		}
	})

	t.Run("the administrator's own configuration", func(t *testing.T) {
		own := map[string]any{
			"custom_nginx":      "location = /from-nginx {\n    return 200 'own nginx';\n}",
			"custom_apache":     "Redirect 302 /from-apache /page.php",
			"explain_rejection": true,
		}
		apply(t, site, own)
		waitForAnswer(t, site.domain, "/from-nginx", http.StatusOK, "own nginx")

		if status, header, _ := request(t, site.domain, "/from-apache"); status != http.StatusFound || !strings.HasSuffix(header.Get("Location"), "/page.php") {
			t.Errorf("/from-apache => %d to %q", status, header.Get("Location"))
		}

		for _, path := range []string{"/etc/nginx/rayxo/", "/etc/apache2/rayxo/"} {
			if got := statOf(t, path+site.Username+"/custom."+site.domain+".inc"); got != "600 root" {
				t.Errorf("%s: %s, want 600 owned by root", path, got)
			}
		}

		// A brace too many cannot leave the website's server block, and what
		// a server refuses changes nothing.
		for wrong, reason := range map[string]map[string]string{
			"}\nserver { listen 81; }": {"custom_nginx": "unexpected \"}\""},
			"nonsense on;":             {"custom_nginx": "unknown directive"},
			"Nonsense On":              {"custom_apache": "Invalid command"},
		} {
			for field, says := range reason {
				params := map[string]any{"username": site.Username, "domain": site.domain, "php_version": version, "explain_rejection": true, field: wrong}

				if _, err := callAgent("web.apply_domain", params); err == nil || !strings.Contains(err.Error(), says) {
					t.Errorf("%s %q => %v, want the reason %q", field, wrong, err, says)
				}
			}
		}

		if status, body := get(t, site.domain, "/from-nginx"); status != http.StatusOK || body != "own nginx" {
			t.Errorf("after a refused change /from-nginx => %d %q", status, body)
		}
	})

	if out, err := exec.Command("nginx", "-t").CombinedOutput(); err != nil {
		t.Errorf("nginx -t: %v\n%s", err, out)
	}
}

// waitForHeader waits until url answers with the header: Nginx takes a moment
// to use a new configuration after the agent returned.
func waitForHeader(t *testing.T, url, name, want string) {
	t.Helper()

	waitUntil(t, url+" to send "+name+": "+want, func() bool {
		_, header, _, err := tryFetch(url)

		return err == nil && header.Get(name) == want
	})
}

// waitForBody waits until the answer of url holds want.
func waitForBody(t *testing.T, url, want string) {
	t.Helper()

	last := ""

	defer func() {
		if t.Failed() {
			t.Logf("%s last answered %q", url, excerpt(last))
		}
	}()

	waitUntil(t, url+" to answer "+want, func() bool {
		_, _, body, err := tryFetch(url)
		last = body

		return err == nil && strings.Contains(body, want)
	})
}

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()

	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(250 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited 20 seconds for %s", what)
		}
	}
}

// firstPiece is how long the first line of an answer takes.
func firstPiece(t *testing.T, url string) time.Duration {
	t.Helper()

	started := time.Now()

	response, err := webClient().Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	line, err := bufio.NewReader(response.Body).ReadString('\n')
	if err != nil || line != "first\n" {
		t.Fatalf("%s: %q, %v", url, line, err)
	}

	return time.Since(started)
}
