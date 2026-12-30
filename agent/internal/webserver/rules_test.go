package webserver

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// location returns the block of vhost that starts with head, up to the brace
// that closes it.
func location(t *testing.T, vhost, head string) string {
	t.Helper()

	start := strings.Index(vhost, head)
	if start < 0 {
		t.Fatalf("there is no %q in:\n%s", head, vhost)
	}

	depth := 0

	for i, char := range vhost[start:] {
		switch char {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return vhost[start : start+i+1]
			}
		}
	}

	t.Fatalf("%q never ends in:\n%s", head, vhost)

	return ""
}

func assertBalanced(t *testing.T, name, content string) {
	t.Helper()

	if open, closed := strings.Count(content, "{"), strings.Count(content, "}"); open != closed {
		t.Errorf("%s has %d opening and %d closing braces:\n%s", name, open, closed, content)
	}

	if strings.Contains(content, "<no value>") || strings.Contains(content, "<nil>") {
		t.Errorf("%s has a value that is missing:\n%s", name, content)
	}
}

func TestHeadersReplaceThoseOfTheWebsite(t *testing.T) {
	env := newEnv(t)
	site := budiSite
	site.Headers = []HeaderRule{
		{Path: "/", Name: "X-Frame-Options", Value: "SAMEORIGIN"},
		{Path: "/", Name: "Permissions-Policy", Value: `geolocation=(self "https://maps.example.com")`},
		{Path: "/", Name: "X-Powered-By", Value: ""},
		{Path: "/", Name: "Cache-Control", Value: "no-store"},
	}
	env.mustApply(site)

	vhost := env.read(env.nginxVhost("budi", "example.com"))
	assertBalanced(t, "vhost", vhost)
	assertContains(t, "vhost", vhost,
		"proxy_hide_header X-Frame-Options;\n    add_header X-Frame-Options \"SAMEORIGIN\" always;\n",
		`add_header Permissions-Policy "geolocation=(self \"https://maps.example.com\")" always;`,
		// Without a value, the header the website sends goes, and none comes.
		"proxy_hide_header X-Powered-By;\n",
		// An error page is never kept as long as the page it stands in for.
		"add_header Cache-Control \"no-store\";\n",
	)
	assertNotContains(t, "vhost", vhost, "add_header X-Powered-By", "map $uri")
}

func TestAHeaderOfAPathLeavesTheRestOfTheWebsiteAlone(t *testing.T) {
	env := newEnv(t)
	env.writeCertificate("example.com", "example.com")

	site := budiSite
	site.SSL = true
	site.Headers = []HeaderRule{
		{Path: "/fonts", Name: "Access-Control-Allow-Origin", Value: "*"},
		{Path: "/fonts/own.set", Name: "access-control-allow-origin", Value: "https://example.org"},
	}
	env.mustApply(site)

	vhost := env.read(env.nginxVhost("budi", "example.com"))
	variable := "$rayxo_" + siteKey("example.com") + "_h0"

	assertBalanced(t, "vhost", vhost)
	assertContains(t, "vhost", vhost,
		"map $uri "+variable+" {\n    default $upstream_http_access_control_allow_origin;\n"+
			`    "~^/fonts/own\.set(?:/|$)" "https://example.org";`+"\n"+
			`    "~^/fonts(?:/|$)" "*";`+"\n}",
	)

	// Over HTTP and over HTTPS.
	if count := strings.Count(vhost, " "+variable+" always;"); count != 2 {
		t.Errorf("the header is added %d times, want 2:\n%s", count, vhost)
	}
}

func TestAPathLeadsToAnotherWebsiteOfTheAccount(t *testing.T) {
	env := newEnv(t)
	env.writeCertificate("example.com", "example.com")
	env.writeCertificate("api.example.com", "api.example.com")

	site := budiSite
	site.SSL = true
	site.Routes = []Route{{Path: "/api", Target: "api.example.com"}, {Path: "/api/v2", Target: "new.example.com"}}
	env.mustApply(site)

	vhost := env.read(env.nginxVhost("budi", "example.com"))
	assertBalanced(t, "vhost", vhost)

	dir := env.cfg.NginxDir + "/budi/"
	assertContains(t, "vhost", vhost,
		// A pattern, so a website that is gone does not stop Nginx.
		"\n        root /nonexistent;\n        include "+dir+"route.api.example.com.in[c];\n    }",
		"\n        root /nonexistent;\n        include "+dir+"route-tls.api.example.com.in[c];\n    }",
	)

	// The longer path first, and after the hidden files.
	order := []string{`location ~ /\.(?!well-known`, "location ~ ^/api/v2(?:/|$)", "location ~ ^/api(?:/|$)", `location ~* \.(?:css|`}
	for i := 1; i < len(order); i++ {
		if strings.Index(vhost, order[i-1]) > strings.Index(vhost, order[i]) {
			t.Errorf("%q must come before %q:\n%s", order[i-1], order[i], vhost)
		}
	}

	// What the other website answers: Apache, by its own name.
	api := budiSite
	api.Domain = "api.example.com"
	api.SSL = true
	api.PHPSettings = map[string]string{"post_max_size": "512M", "upload_max_filesize": "512M"}
	env.mustApply(api)

	for file, proxy := range map[string]string{
		"route.api.example.com.inc":     "proxy_pass http://127.0.0.1:8080;",
		"route-tls.api.example.com.inc": "proxy_pass https://rayxo_apache_tls;",
	} {
		content := env.read(dir + file)
		assertBalanced(t, file, content)
		assertContains(t, file, content, proxy, "client_max_body_size 512m;",
			"proxy_set_header Host api.example.com;\n        proxy_set_header X-Forwarded-Host $host;")
		assertNotContains(t, file, content, "header Host $host;")
	}

	// A website without HTTPS has no Apache over TLS to ask.
	api.SSL = false
	env.mustApply(api)
	assertContains(t, "route", env.read(dir+"route-tls.api.example.com.inc"), "proxy_pass http://127.0.0.1:8080;")
}

func TestAPathLeadsToAnApp(t *testing.T) {
	env := newEnv(t)
	app := budiSite
	app.NodeApp = true
	app.AppMaxBodyMB = 900
	app.AppTimeout = 1800
	app.AppStreaming = true
	app.Routes = []Route{{Path: "/back", Target: "other.example.com"}}
	app.StaticFolders = []StaticFolder{{Path: "/_next/static", Folder: ".next/static", CacheSeconds: 31536000}}
	env.mustApply(app)

	for _, name := range []string{"%s.conf", "route.%s.inc", "route-tls.%s.inc"} {
		content := env.read(env.cfg.NginxDir + "/budi/" + fmt.Sprintf(name, "example.com"))
		assertBalanced(t, name, content)
		assertContains(t, name, content,
			"proxy_pass http://unix:/run/rayxo-nodeapp/budi/example.com.sock:;",
			"client_max_body_size 900m;",
			"proxy_read_timeout 1800s;",
			"proxy_buffering off;",
			"proxy_set_header Host $host;",
			"alias /home/budi/domains/example.com/public_html/.next/static/$rayxo_static;\n        disable_symlinks if_not_owner;",
		)
	}

	// A route never leads on to a third website, or two of them could send a
	// request around in circles.
	assertContains(t, "vhost", env.read(env.nginxVhost("budi", "example.com")), "route.other.example.com.in[c]")
	assertNotContains(t, "route", env.read(env.cfg.NginxDir+"/budi/route.example.com.inc"), "other.example.com", "include")
}

func TestAWebsiteAtItsLimitIsAlsoStoppedThroughAnotherWebsite(t *testing.T) {
	env := newEnv(t)
	site := budiSite
	site.Suspended = true
	env.mustApply(site)

	route := env.read(env.cfg.NginxDir + "/budi/route.example.com.inc")
	assertContains(t, "route", route, "return 503 ")
	assertNotContains(t, "route", route, "proxy_pass")
}

func TestStaticFoldersAreOnlyForApps(t *testing.T) {
	env := newEnv(t)
	site := budiSite
	site.StaticFolders = []StaticFolder{{Path: "/files", Folder: "files", CacheSeconds: 3600}}
	env.mustApply(site)

	assertNotContains(t, "vhost", env.read(env.nginxVhost("budi", "example.com")), "rayxo_static", "alias ", "max-age")
}

func TestStaticFoldersAreKeptByBrowsersAndNeverSendPHP(t *testing.T) {
	env := newEnv(t)
	site := budiSite
	site.PythonApp = true
	site.StaticFolders = []StaticFolder{
		{Path: "/static", Folder: "app/static", CacheSeconds: 86400},
		{Path: "/build", Folder: "build", CacheSeconds: 31536000},
		{Path: "/media", Folder: "media"},
		{Path: "/own", Folder: "own", CacheSeconds: 3600},
	}
	site.Headers = []HeaderRule{{Path: "/own", Name: "cache-control", Value: "no-cache"}}
	env.mustApply(site)

	vhost := env.read(env.nginxVhost("budi", "example.com"))
	assertBalanced(t, "vhost", vhost)
	assertContains(t, "vhost", vhost,
		`"~^/static(?:/|$)" "public, max-age=86400";`,
		`"~^/build(?:/|$)" "public, max-age=31536000, immutable";`,
		// The owner's own header for the same path goes first.
		`"~^/own(?:/|$)" "no-cache";`,
		`location ~ ^/static/(?!(?i:.*\.(?:php[0-9]?|phtml|phar)(?:/|$)))(?<rayxo_static>.+)$ {`,
	)
	assertNotContains(t, "vhost", vhost, "max-age=3600", `"~^/media`)
}

// Nginx answers from one location only: a rule that covers a folder with a
// password must ask for it itself, or it would open that folder.
func TestRulesKeepTheLoginsOfProtectedFolders(t *testing.T) {
	env := newEnv(t)
	login := []ProtectedUser{{Name: "siti", Hash: "$6$abc$" + strings.Repeat("a", 86)}}

	site := budiSite
	site.NodeApp = true
	site.ProtectedDirectories = []ProtectedDirectory{
		{Path: "/api/private", Realm: "Private", Users: login},
		{Path: "/Assets", Realm: "Assets", Users: login},
	}
	site.Routes = []Route{{Path: "/api", Target: "api.example.com"}, {Path: "/open", Target: "api.example.com"}}
	site.StaticFolders = []StaticFolder{{Path: "/assets/img", Folder: "img"}, {Path: "/api/private/files", Folder: "files"}}
	env.mustApply(site)

	vhost := env.read(env.nginxVhost("budi", "example.com"))
	assertBalanced(t, "vhost", vhost)

	// Below the route: that part asks.
	api := location(t, vhost, "location ~ ^/api(?:/|$) {")
	assertContains(t, "/api", api, "location ~* ^/api/private(?:/|$) {\n            auth_basic \"Private\";")

	if strings.Count(api, "include ") != 2 || strings.Count(api, "auth_basic \"") != 1 {
		t.Errorf("/api must lead to the website with and without the login:\n%s", api)
	}

	// Around the rule, in any case, as the app may answer both: all of it asks.
	assertContains(t, "/assets/img", location(t, vhost, "location ~ ^/assets/img/"), `auth_basic "Assets";`)
	assertContains(t, "/api/private/files", location(t, vhost, "location ~ ^/api/private/files/"), `auth_basic "Private";`)
	assertNotContains(t, "/open", location(t, vhost, "location ~ ^/open(?:/|$) {"), "auth_basic")

	// Before the rules: an app may read a backslash as a slash.
	if strings.Index(vhost, `location ~ \\\\ {`) > strings.Index(vhost, "location ~ ^/open") {
		t.Errorf("addresses with a backslash must be refused before the rules:\n%s", vhost)
	}

	// Through another website the login stays too.
	for _, name := range []string{"route.", "route-tls."} {
		route := env.read(env.cfg.NginxDir + "/budi/" + name + "example.com.inc")
		assertContains(t, name, route, `location ~ \\\\ {`)
		assertContains(t, name, location(t, route, "location ~* ^/api/private(?:/|$) {"), `auth_basic "Private";`, "proxy_pass")
	}
}

// A PHP website compares its own folders by case, but an app that answers a
// path of it may not, nor tell a backslash from a slash.
func TestAPathAnAppMayAnswerKeepsItsLoginsInAnyCase(t *testing.T) {
	env := newEnv(t)

	site := budiSite
	site.ProtectedDirectories = []ProtectedDirectory{{Path: "/api/private", Realm: "Private", Users: []ProtectedUser{{Name: "siti", Hash: "$6$abc$" + strings.Repeat("a", 86)}}}}
	site.Routes = []Route{{Path: "/api", Target: "app.example.com"}, {Path: "/open", Target: "app.example.com"}}
	env.mustApply(site)

	vhost := env.read(env.nginxVhost("budi", "example.com"))
	api := location(t, vhost, "location ~ ^/api(?:/|$) {")
	assertContains(t, "/api", api, `location ~ \\\\ {`, "location ~* ^/api/private(?:/|$) {")

	if strings.Index(api, `location ~ \\\\ {`) > strings.Index(api, "location ~* ^/api/private") {
		t.Errorf("addresses with a backslash must be refused before the folder is looked for:\n%s", api)
	}

	assertNotContains(t, "/open", location(t, vhost, "location ~ ^/open(?:/|$) {"), `\\\\`)
}

// Every vhost of an account includes suspended*.inc, which stops all its
// websites: no website may have a file of its own by such a name.
func TestAWebsiteNamedSuspendedDoesNotSuspendItsAccount(t *testing.T) {
	env := newEnv(t)

	site := budiSite
	site.Domain = "suspended.example.com"
	site.CustomNginx = "location = /mine { return 204; }"
	env.mustApply(site)

	assertContains(t, "vhost", env.read(env.nginxVhost("budi", site.Domain)), "include "+env.cfg.NginxDir+"/budi/suspended*.inc;")

	for _, dir := range []string{env.cfg.NginxDir, env.cfg.ApacheDir} {
		if matches, err := filepath.Glob(dir + "/budi/suspended*.inc"); err != nil || len(matches) > 0 {
			t.Errorf("%v would be read by every website of the account (%v)", matches, err)
		}
	}
}

func TestAWholeWebsiteBehindALoginStaysBehindIt(t *testing.T) {
	env := newEnv(t)
	site := budiSite
	site.ProtectedDirectories = []ProtectedDirectory{{Path: "/", Realm: "Staff", Users: []ProtectedUser{{Name: "siti", Hash: "$6$abc$" + strings.Repeat("a", 86)}}}}
	site.Routes = []Route{{Path: "/api", Target: "api.example.com"}}
	env.mustApply(site)

	assertContains(t, "/api", location(t, env.read(env.nginxVhost("budi", "example.com")), "location ~ ^/api(?:/|$) {"),
		`auth_basic "Staff";`, "auth_basic_user_file "+env.cfg.NginxDir+"/budi/example.com@")
	assertContains(t, "route", location(t, env.read(env.cfg.NginxDir+"/budi/route.example.com.inc"), "location ~ ^/ {"), `auth_basic "Staff";`)
}

func TestTheAdministratorsAdditionsForOneWebsite(t *testing.T) {
	env := newEnv(t)
	env.writeCertificate("example.com", "example.com")

	site := budiSite
	site.SSL = true
	site.ForceHTTPS = true
	site.CustomNginx = "location = /ws {\n    proxy_pass http://127.0.0.1:6001;\n}"
	site.CustomApache = "LimitRequestBody 0"
	env.mustApply(site)

	nginx, apache := env.cfg.NginxDir+"/budi/custom.example.com.inc", env.cfg.ApacheDir+"/budi/custom.example.com.inc"

	if got := env.read(nginx); got != site.CustomNginx+"\n" {
		t.Errorf("%s = %q", nginx, got)
	}

	if got := env.read(apache); got != "LimitRequestBody 0\n" {
		t.Errorf("%s = %q", apache, got)
	}

	for _, path := range []string{nginx, apache} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}

		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s may be read by others: %v", path, info.Mode())
		}
	}

	// Once: port 80 only sends visitors to HTTPS. After the hidden files,
	// before what the website itself answers.
	vhost := env.read(env.nginxVhost("budi", "example.com"))
	if strings.Count(vhost, "include "+nginx+";") != 1 {
		t.Errorf("the additions must be in the HTTPS server only:\n%s", vhost)
	}

	if include := strings.Index(vhost, "include "+nginx); include < strings.Index(vhost, `location ~ /\.(?!`) || include > strings.Index(vhost, `location ~* \.(?:css`) {
		t.Errorf("the additions are in the wrong place:\n%s", vhost)
	}

	// Apache serves the website twice, over HTTP and TLS.
	if strings.Count(env.read(env.apacheVhost("budi", "example.com")), "Include "+apache+"\n") != 2 {
		t.Errorf("both of Apache's vhosts need the additions")
	}

	// Taken out again, nothing of them stays.
	site.CustomNginx, site.CustomApache = " \n", ""
	env.mustApply(site)
	env.assertMissing(nginx, apache)
	assertNotContains(t, "vhost", env.read(env.nginxVhost("budi", "example.com")), "custom.example.com")
}

func TestARejectedAdditionIsUndoneAndExplained(t *testing.T) {
	env := newEnv(t)
	env.mustApply(budiSite)

	before := env.read(env.nginxVhost("budi", "example.com"))
	site := budiSite
	site.CustomNginx = "nonsense"
	env.runner.fail = []string{"nginx -t"}

	_, err := env.apply(site)

	rejected, ok := err.(*RejectedError)
	if !ok || rejected.Unit != "nginx" || rejected.Output != "syntax error" {
		t.Fatalf("apply = %#v, want a RejectedError with what Nginx said", err)
	}

	if env.read(env.nginxVhost("budi", "example.com")) != before {
		t.Error("the vhost changed although Nginx refused it")
	}

	env.assertMissing(env.cfg.NginxDir + "/budi/custom.example.com.inc")
}

func TestRemovingADomainRemovesItsRuleFiles(t *testing.T) {
	env := newEnv(t)
	site := budiSite
	site.CustomNginx, site.CustomApache = "# nginx", "# apache"
	env.mustApply(site)

	files := []string{
		env.cfg.NginxDir + "/budi/route.example.com.inc", env.cfg.NginxDir + "/budi/route-tls.example.com.inc",
		env.cfg.NginxDir + "/budi/custom.example.com.inc", env.cfg.ApacheDir + "/budi/custom.example.com.inc",
	}

	// A refused removal puts them back, still for root only.
	env.runner.fail = []string{"nginx -t"}
	if err := env.manager.RemoveDomain(t.Context(), "budi", "example.com"); err == nil {
		t.Fatal("the removal must fail")
	}

	for _, path := range files {
		env.read(path)
	}

	if info, err := os.Stat(files[2]); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%s came back as %v (%v)", files[2], info.Mode(), err)
	}

	env.runner.fail = nil
	if err := env.manager.RemoveDomain(t.Context(), "budi", "example.com"); err != nil {
		t.Fatal(err)
	}

	env.assertMissing(files...)
}

func TestTheCheckForDriftCoversTheRuleFiles(t *testing.T) {
	env := newEnv(t)
	site := budiSite
	site.CustomNginx = "# nginx"
	env.mustApply(site)

	env.write(env.cfg.NginxDir+"/budi/custom.example.com.inc", "# changed by hand\n")
	env.write(env.cfg.NginxDir+"/budi/route.example.com.inc", "")

	report, err := env.manager.CheckDomain(site)
	if err != nil {
		t.Fatal(err)
	}

	var kinds []string
	for _, target := range report.Targets {
		if target.Drifted {
			kinds = append(kinds, target.Kind)
		}
	}

	if got := strings.Join(kinds, " "); got != "nginx-route custom-config" {
		t.Errorf("drift = %q", got)
	}
}

func TestInvalidRulesAreRefused(t *testing.T) {
	set := func(change func(*Site)) Site {
		site := budiSite
		change(&site)

		return site
	}
	header := func(path, name, value string) Site {
		return set(func(s *Site) { s.Headers = []HeaderRule{{Path: path, Name: name, Value: value}} })
	}
	route := func(path, target string) Site {
		return set(func(s *Site) { s.Routes = []Route{{Path: path, Target: target}} })
	}
	static := func(path, folder string) Site {
		return set(func(s *Site) { s.NodeApp = true; s.StaticFolders = []StaticFolder{{Path: path, Folder: folder}} })
	}

	for name, site := range map[string]Site{
		"a quote that ends the value":       header("/", "X-Test", "a\\\"; root /etc; #"),
		"a variable":                        header("/", "X-Test", "$http_cookie"),
		"a second line":                     header("/", "X-Test", "a\nroot /etc;"),
		"a character beyond ASCII":          header("/", "X-Test", "é"),
		"a value with a space at its end":   header("/", "X-Test", "a "),
		"a value that is too long":          header("/", "X-Test", strings.Repeat("a", 2000)),
		"a name longer than Nginx's table":  header("/", "X-"+strings.Repeat("a", 45), "1"),
		"a name with a space":               header("/", "X Test", "a"),
		"a name with a semicolon":           header("/", "X;", "a"),
		"a cookie":                          header("/", "Set-Cookie", "a=b"),
		"the length":                        header("/", "content-LENGTH", "1"),
		"Nginx's own":                       header("/", "X-Accel-Redirect", "/etc"),
		"a path that is configuration":      header("/a { }", "X-Test", "a"),
		"a path without a slash":            header("a", "X-Test", "a"),
		"the same header twice":             set(func(s *Site) { s.Headers = []HeaderRule{{"/", "X-A", "1"}, {"/", "x-a", "2"}} }),
		"too many headers":                  set(func(s *Site) { s.Headers = make([]HeaderRule, MaxHeaderRules+1) }),
		"a route of the whole website":      route("/", "api.example.com"),
		"a route to a hidden path":          route("/.well-known", "api.example.com"),
		"a route with a regular expression": route("/a.*(b)", "api.example.com"),
		"a route to itself":                 route("/api", "example.com"),
		"a route to a file":                 route("/api", "../siti/shop.com"),
		"a route to an address":             route("/api", "127.0.0.1"),
		"a path used twice":                 set(func(s *Site) { s.Routes = []Route{{"/a", "b.com"}, {"/a", "c.com"}} }),
		"a path that is a route and static": set(func(s *Site) {
			s.Routes, s.StaticFolders = []Route{{"/a", "b.com"}}, []StaticFolder{{Path: "/a", Folder: "a"}}
		}),
		"the document root itself":     static("/a", ""),
		"the folder it is in":          static("/a", "."),
		"a folder above":               static("/a", "../../other.com/public_html"),
		"a folder of the server":       static("/a", "/etc"),
		"the history of the code":      static("/a", "app/.git"),
		"a folder with configuration":  static("/a", "a;b"),
		"a static folder for all":      static("/", "a"),
		"files kept for over a year":   set(func(s *Site) { s.StaticFolders = []StaticFolder{{"/a", "a", 31536001}} }),
		"an upload that is too large":  set(func(s *Site) { s.AppMaxBodyMB = 1025 }),
		"no time to answer":            set(func(s *Site) { s.AppTimeout = 9 }),
		"too much time to answer":      set(func(s *Site) { s.AppTimeout = 3601 }),
		"additions that are not text":  set(func(s *Site) { s.CustomNginx = "a\x00b" }),
		"additions that are too large": set(func(s *Site) { s.CustomApache = strings.Repeat("#", MaxCustomConfig+1) }),
		"rules of a forward": set(func(s *Site) {
			s.Kind, s.Parent, s.Headers = KindForward, "main.com", []HeaderRule{{"/", "X-A", "1"}}
		}),
		"an alias that leads to its website": set(func(s *Site) {
			s.Kind, s.Parent, s.Routes = KindAlias, "main.com", []Route{{"/a", "main.com"}}
		}),
	} {
		if err := validateRules(site); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestVhostsShowsWhatIsOnTheServer(t *testing.T) {
	env := newEnv(t)
	env.mustApply(budiSite)

	nginx, apache, err := env.manager.Vhosts("budi", "example.com")
	if err != nil || !strings.Contains(nginx, "server_name example.com") || !strings.Contains(apache, "ServerName example.com") {
		t.Fatalf("Vhosts = %q, %q, %v", nginx, apache, err)
	}

	if nginx, apache, err := env.manager.Vhosts("budi", "none.com"); err != nil || nginx != "" || apache != "" {
		t.Errorf("Vhosts of a missing website = %q, %q, %v", nginx, apache, err)
	}

	if _, _, err := env.manager.Vhosts("budi", "../../passwd"); err == nil {
		t.Error("a path was accepted for a domain")
	}
}

func TestReverbAnswersItsPathsOfTheWebsite(t *testing.T) {
	proxy := "proxy_pass http://unix:/run/rayxo-worker/budi/12.sock:;"

	for name, change := range map[string]func(*Site){
		"PHP website": func(*Site) {},
		"Node.js app": func(s *Site) { s.NodeApp = true },
	} {
		t.Run(name, func(t *testing.T) {
			env := newEnv(t)
			env.writeCertificate("example.com", "example.com")

			site := budiSite
			site.SSL = true
			site.WorkerRoutes = []WorkerRoute{{Path: "/app", Worker: 12}, {Path: "/apps", Worker: 12}}
			site.ProtectedDirectories = []ProtectedDirectory{{Path: "/apps/secret", Realm: "Login", Users: []ProtectedUser{{Name: "sari", Hash: "$6$abc$" + strings.Repeat("a", 86)}}}}
			change(&site)
			env.mustApply(site)

			vhost := env.read(env.nginxVhost("budi", "example.com"))
			assertBalanced(t, "vhost", vhost)

			// Over HTTP and over HTTPS.
			if count := strings.Count(vhost, "location ~ ^/app(?:/|$) {"); count != 2 {
				t.Errorf("/app leads to Reverb %d times:\n%s", count, vhost)
			}

			assertContains(t, "/app", location(t, vhost, "location ~ ^/app(?:/|$) {"), proxy,
				"proxy_set_header Upgrade $http_upgrade;", "proxy_set_header Connection $connection_upgrade;")

			// A folder that asks for a password still does.
			apps := location(t, vhost, "location ~ ^/apps(?:/|$) {")
			assertContains(t, "/apps", location(t, apps, "location ~* "), `auth_basic "Login";`, proxy)
			assertContains(t, "/apps", apps, `location ~ \\\\ {`)

			// The website itself still answers the rest.
			assertNotContains(t, "/", location(t, vhost, "location / {"), "rayxo-worker")
		})
	}
}

func TestWorkerRoutesAreChecked(t *testing.T) {
	for name, change := range map[string]func(*Site){
		"the whole website": func(s *Site) { s.WorkerRoutes = []WorkerRoute{{"/", 12}} },
		"a path of Nginx":   func(s *Site) { s.WorkerRoutes = []WorkerRoute{{"/a {}", 12}} },
		"a path used twice": func(s *Site) { s.WorkerRoutes = []WorkerRoute{{"/app", 12}, {"/app", 13}} },
		"a path of a route": func(s *Site) { s.WorkerRoutes, s.Routes = []WorkerRoute{{"/app", 12}}, []Route{{"/app", "b.com"}} },
		"no process":        func(s *Site) { s.WorkerRoutes = []WorkerRoute{{"/app", 0}} },
		"too many": func(s *Site) {
			for i := range MaxWorkerRoutes + 1 {
				s.WorkerRoutes = append(s.WorkerRoutes, WorkerRoute{fmt.Sprintf("/a%d", i), 12})
			}
		},
		"a forwarding domain": func(s *Site) { s.Kind, s.Parent, s.WorkerRoutes = KindForward, "main.com", []WorkerRoute{{"/app", 12}} },
	} {
		site := budiSite
		change(&site)

		if err := validateRules(site); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
