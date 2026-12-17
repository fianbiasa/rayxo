package webserver

import (
	"strings"
	"testing"

	"rayxo/agent/internal/pyapp"
)

// A domain running a Python app is reverse-proxied straight to gunicorn on its
// per-account unix socket, lets uploads up to a PHP website's size through,
// and gets no PHP pool and no Apache vhost.
func TestApplyPythonAppProxiesToTheAppAndWritesNoApache(t *testing.T) {
	env := newEnv(t)

	site := budiSite
	site.PythonApp = true

	if _, err := env.apply(site); err != nil {
		t.Fatalf("apply failed: %v", err)
	}

	nginx := env.read(env.nginxVhost("budi", "example.com"))

	assertContains(t, "nginx vhost", nginx,
		"server_name example.com www.example.com;",
		"\n    client_max_body_size 256m;\n",
		"location / {\n        proxy_pass http://unix:/run/rayxo-pyapp/budi/example.com.sock:;",
		"proxy_set_header Upgrade $http_upgrade;",
		"proxy_set_header X-Forwarded-Proto $scheme;",
		"location ~ /\\.(?!well-known(?:/|$)) {",
		"include "+env.cfg.NginxDir+"/budi/suspended*.inc;",
	)

	assertNotContains(t, "nginx vhost", nginx,
		"rayxo_apache_tls", "127.0.0.1:8080", "@apache", "fastcgi", "root /home", "rayxo-nodeapp", "<no value>",
	)

	if open, close := strings.Count(nginx, "{"), strings.Count(nginx, "}"); open != close {
		t.Fatalf("unbalanced braces (%d/%d):\n%s", open, close, nginx)
	}

	env.assertMissing(env.apacheVhost("budi", "example.com"))
	env.assertMissing(env.poolFile("budi", "8.4"))

	// The drift check expects the same: no Apache vhost and no pool.
	report, err := env.manager.CheckDomain(site)
	if err != nil {
		t.Fatal(err)
	}

	if report.Drifted() {
		t.Fatalf("a freshly applied Python app site reported drift: %+v", report.Targets)
	}
}

// A larger POST limit of the website raises the body limit, as for PHP.
func TestApplyPythonAppFollowsTheWebsitesPOSTLimit(t *testing.T) {
	env := newEnv(t)

	site := budiSite
	site.PythonApp = true
	site.PHPSettings = map[string]string{"post_max_size": "512M", "upload_max_filesize": "512M"}

	if _, err := env.apply(site); err != nil {
		t.Fatalf("apply failed: %v", err)
	}

	assertContains(t, "nginx vhost", env.read(env.nginxVhost("budi", "example.com")), "client_max_body_size 512m;")
}

// An alias of a domain that runs a Python app proxies to the parent's socket.
func TestApplyPythonAppAliasProxiesToTheAppOfItsParent(t *testing.T) {
	env := newEnv(t)

	alias := budiSite
	alias.Domain = "example.net"
	alias.Kind = KindAlias
	alias.Parent = "example.com"
	alias.PythonApp = true

	if _, err := env.apply(alias); err != nil {
		t.Fatalf("apply failed: %v", err)
	}

	nginx := env.read(env.nginxVhost("budi", "example.net"))

	assertContains(t, "nginx vhost", nginx, "proxy_pass http://unix:/run/rayxo-pyapp/budi/example.com.sock:;")
	assertNotContains(t, "nginx vhost", nginx, "example.net.sock")
}

// A domain too long for a socket address gets the hashed name gunicorn binds.
func TestApplyPythonAppOfALongDomainProxiesToTheHashedSocket(t *testing.T) {
	env := newEnv(t)

	site := budiSite
	site.Domain = strings.Repeat("sub.", 20) + "example.com"
	site.PythonApp = true

	if _, err := env.apply(site); err != nil {
		t.Fatalf("apply failed: %v", err)
	}

	socket := pyapp.SocketPath(pyapp.SocketRoot, "budi", site.Domain)
	if !strings.Contains(socket, "/h-") {
		t.Fatalf("test domain should be long enough for a hashed socket, got %s", socket)
	}

	assertContains(t, "nginx vhost", env.read(env.nginxVhost("budi", site.Domain)), "proxy_pass http://unix:"+socket+":;")
}

// A domain runs one kind of app.
func TestSiteRunsOneKindOfApp(t *testing.T) {
	site := budiSite
	site.NodeApp = true
	site.PythonApp = true

	if err := site.Validate(); err == nil {
		t.Fatal("a site running both a Node.js and a Python app should be refused")
	}
}

// A Node.js app keeps Nginx's own body limit: its vhost is the one it always
// had.
func TestApplyNodeAppSetsNoBodyLimit(t *testing.T) {
	env := newEnv(t)

	site := budiSite
	site.NodeApp = true

	if _, err := env.apply(site); err != nil {
		t.Fatalf("apply failed: %v", err)
	}

	assertNotContains(t, "nginx vhost", env.read(env.nginxVhost("budi", "example.com")), "client_max_body_size")
}
