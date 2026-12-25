package webserver

import (
	"strings"
	"testing"
)

// A domain running a Node.js app is reverse-proxied straight to the app on its
// per-account unix socket, with the headers a WebSocket upgrade needs, lets
// uploads up to a PHP website's size through, and gets no PHP pool and no
// Apache vhost.
func TestApplyNodeAppProxiesToTheAppAndWritesNoApache(t *testing.T) {
	env := newEnv(t)

	site := budiSite
	site.NodeApp = true

	if _, err := env.apply(site); err != nil {
		t.Fatalf("apply failed: %v", err)
	}

	nginx := env.read(env.nginxVhost("budi", "example.com"))

	assertContains(t, "nginx vhost", nginx,
		"server_name example.com www.example.com;",
		"\n    client_max_body_size 256m;\n",
		"location / {\n        proxy_pass http://unix:/run/rayxo-nodeapp/budi/example.com.sock:;",
		"proxy_http_version 1.1;",
		"proxy_set_header Upgrade $http_upgrade;",
		"proxy_set_header Connection $connection_upgrade;",
		"location ~ /\\.(?!well-known(?:/|$)) {",
		"include "+env.cfg.NginxDir+"/budi/suspended*.inc;",
	)

	// It is not served by Apache/PHP: no proxy to Apache and no PHP handler.
	assertNotContains(t, "nginx vhost", nginx,
		"rayxo_apache_tls", "127.0.0.1:8080", "@apache", "fastcgi", "root /home", "<no value>",
	)

	if open, close := strings.Count(nginx, "{"), strings.Count(nginx, "}"); open != close {
		t.Fatalf("unbalanced braces (%d/%d):\n%s", open, close, nginx)
	}

	// No Apache vhost and no PHP-FPM pool for a Node.js app.
	env.assertMissing(env.apacheVhost("budi", "example.com"))
	env.assertMissing(env.poolFile("budi", "8.4"))
}

// Over HTTPS the domain's app is reached the same way: Nginx terminates TLS and
// proxies to the app on its unix socket (there is no Apache-over-TLS upstream).
// A larger POST limit of the website raises the body limit, as for PHP.
func TestApplyNodeAppFollowsTheWebsitesPOSTLimit(t *testing.T) {
	env := newEnv(t)

	site := budiSite
	site.NodeApp = true
	site.PHPSettings = map[string]string{"post_max_size": "512M", "upload_max_filesize": "512M"}

	if _, err := env.apply(site); err != nil {
		t.Fatalf("apply failed: %v", err)
	}

	assertContains(t, "nginx vhost", env.read(env.nginxVhost("budi", "example.com")), "client_max_body_size 512m;")
}

func TestApplyNodeAppOverHTTPSStillProxiesToTheApp(t *testing.T) {
	env := newEnv(t)
	env.writeCertificate("example.com", "example.com")

	site := budiSite
	site.NodeApp = true
	site.SSL = true

	if _, err := env.apply(site); err != nil {
		t.Fatalf("apply failed: %v", err)
	}

	nginx := env.read(env.nginxVhost("budi", "example.com"))

	if strings.Count(nginx, "proxy_pass http://unix:/run/rayxo-nodeapp/budi/example.com.sock:;") != 2 {
		t.Fatalf("both the HTTP and HTTPS servers should proxy to the app:\n%s", nginx)
	}

	assertContains(t, "nginx vhost", nginx, "listen 443 ssl http2;")
	assertNotContains(t, "nginx vhost", nginx, "rayxo_apache_tls")
}

// An alias of a domain that runs a Node.js app shows that domain's website, so
// it proxies to the parent's app socket: the alias has no app (and so no
// socket) of its own.
func TestApplyNodeAppAliasProxiesToTheAppOfItsParent(t *testing.T) {
	env := newEnv(t)

	alias := budiSite
	alias.Domain = "example.net"
	alias.Kind = KindAlias
	alias.Parent = "example.com"
	alias.NodeApp = true

	if _, err := env.apply(alias); err != nil {
		t.Fatalf("apply failed: %v", err)
	}

	nginx := env.read(env.nginxVhost("budi", "example.net"))

	assertContains(t, "nginx vhost", nginx,
		"server_name example.net www.example.net;",
		"location / {\n        proxy_pass http://unix:/run/rayxo-nodeapp/budi/example.com.sock:;",
	)
	assertNotContains(t, "nginx vhost", nginx, "example.net.sock")
}

// The folders the panel shows as protected ask for their login in front of an
// app too: Nginx checks it, on both ports, before the app sees the request.
func TestProtectedDirectoriesAskForALoginInFrontOfAnApp(t *testing.T) {
	for name, app := range map[string]func(*Site){
		"nodeapp": func(site *Site) { site.NodeApp = true },
		"pyapp":   func(site *Site) { site.PythonApp = true },
	} {
		t.Run(name, func(t *testing.T) {
			env := newEnv(t)
			env.writeCertificate("example.com", "example.com")

			site := budiSite
			site.SSL = true
			site.ProtectedDirectories = []ProtectedDirectory{{Path: "/admin.v2", Realm: "Admin area", Users: []ProtectedUser{{Name: "budi", Hash: testHash}}}}
			app(&site)

			if _, err := env.apply(site); err != nil {
				t.Fatalf("apply failed: %v", err)
			}

			file := env.manager.htpasswdFile("budi", "example.com", "/admin.v2")
			if got := env.read(file); got != "budi:"+testHash+"\n" {
				t.Fatalf("user file = %q", got)
			}

			nginx := env.read(env.nginxVhost("budi", "example.com"))

			// In any case, as apps answer /Admin like /admin, and not through
			// a backslash, which many read as a slash.
			assertInOrder(t, nginx,
				"location ~ /\\.(?!well-known(?:/|$)) {",
				"location ~ \\\\\\\\ {\n        return 400;\n    }",
				"    location ~* ^/admin\\.v2(?:/|$) {\n"+
					"        auth_basic \"Admin area\";\n"+
					"        auth_basic_user_file "+file+";\n",
				"        proxy_pass http://unix:/run/rayxo-"+name+"/budi/example.com.sock:;",
				"\n    location / {\n",
				"listen 443 ssl http2;",
				"    location ~* ^/admin\\.v2(?:/|$) {\n        auth_basic \"Admin area\";\n",
				"\n    location / {\n",
			)

			if strings.Count(nginx, "{") != strings.Count(nginx, "}") {
				t.Fatalf("unbalanced braces:\n%s", nginx)
			}

			site.ProtectedDirectories = nil
			if _, err := env.apply(site); err != nil {
				t.Fatalf("apply failed: %v", err)
			}

			assertNotContains(t, "nginx vhost", env.read(env.nginxVhost("budi", "example.com")), "auth_basic", "return 400")
			env.assertMissing(file)
		})
	}
}
