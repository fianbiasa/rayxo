//go:build integration && linux

package isolation

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"
)

// What the WordPress block editor saves: its blocks are HTML comments, which
// the CRS's rule 941180 takes for an XSS attempt.
const blockContent = "<!-- wp:paragraph -->\n<p>Saved from the block editor</p>\n<!-- /wp:paragraph -->"

// TestTheWAFLetsTheWordPressEditorSave turns the web application firewall on
// and proves that WordPress's block editor can save through it: the CRS's
// WordPress exclusions and RAYXO's rules for the rest of the editor's content
// (setup.sh's modsec_wordpress_rules) are in effect. The website has no
// WordPress, so a save the firewall lets through gets the website's own 404,
// one it refuses the firewall's 403. A comment with the same content and an
// attack must still be refused.
func TestTheWAFLetsTheWordPressEditorSave(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	site := createAccount(t, "waf"+randomHex(t, 3), newestPHP(t))

	previous := wafMode(t)

	t.Cleanup(func() {
		if _, err := callAgent("waf.apply", map[string]any{"mode": previous}); err != nil {
			t.Errorf("put the WAF back to %q: %v; set it again in Server Settings", previous, err)
		}
	})

	if _, err := callAgent("waf.apply", map[string]any{"mode": "on"}); err != nil {
		t.Fatalf("waf.apply on: %v", err)
	}

	attack := "/?q=" + url.QueryEscape("<script>alert(document.cookie)</script>")
	waitForRefusal(t, site.domain, attack)

	content := jsonBody(t, map[string]any{"content": blockContent})
	widget := jsonBody(t, map[string]any{"instance": map[string]any{"raw": map[string]any{"content": blockContent}}})

	saves := []struct {
		what, path string
		body       []byte
	}{
		{"a post (the CRS's own exclusions)", "/wp-json/wp/v2/posts/1/autosaves", content},
		{"a page", "/wp-json/wp/v2/pages/2", content},
		{"a custom post type", "/wp-json/wp/v2/travel-package/3", content},
		{"a reusable block", "/wp-json/wp/v2/blocks/4", content},
		{"a template", "/wp-json/wp/v2/templates/twentytwentyfive//home", content},
		{"a navigation menu", "/wp-json/wp/v2/navigation/5", content},
		{"a block widget", "/wp-json/wp/v2/widgets/block-2", widget},
		{"a custom post type without pretty permalinks", "/index.php?rest_route=/wp/v2/travel-package/3", content},
	}

	for _, save := range saves {
		status := postJSON(t, site.domain, save.path, save.body)
		t.Logf("saving %s: POST %s -> %d", save.what, save.path, status)

		if status == http.StatusForbidden || status >= http.StatusInternalServerError {
			t.Errorf("saving %s (POST %s) got %d; want the website's own answer (404), not the WAF's 403", save.what, save.path, status)
		}
	}

	if status := postJSON(t, site.domain, "/wp-json/wp/v2/comments", content); status != http.StatusForbidden {
		t.Errorf("a comment with the same content got %d; want 403: anyone may post a comment, so the WAF still checks it", status)
	}

	if status, _ := get(t, site.domain, attack); status != http.StatusForbidden {
		t.Errorf("GET %s got %d; want the WAF's 403", attack, status)
	}
}

// wafMode is the server-wide WAF mode: off, detection or on.
func wafMode(t *testing.T) string {
	t.Helper()

	result, err := callAgent("waf.status", map[string]any{})
	if err != nil {
		t.Fatalf("waf.status: %v", err)
	}

	var status struct {
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(result, &status); err != nil || status.Mode == "" {
		t.Fatalf("waf.status: %s (%v)", result, err)
	}

	return status.Mode
}

// waitForRefusal waits until the WAF refuses path on domain: Apache reloads
// in the background after waf.apply returns. After the first refusal it
// waits a little longer, for Apache's old workers to finish.
func waitForRefusal(t *testing.T, domain, path string) {
	t.Helper()

	deadline := time.Now().Add(30 * time.Second)

	for {
		status, _, _, err := tryFetch("http://" + domain + path)
		if err == nil && status == http.StatusForbidden {
			time.Sleep(500 * time.Millisecond)

			return
		}

		if time.Now().After(deadline) {
			t.Fatalf("GET %s still answers %d (%v) 30 seconds after the WAF was turned on", path, status, err)
		}

		time.Sleep(250 * time.Millisecond)
	}
}

func jsonBody(t *testing.T, value any) []byte {
	t.Helper()

	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	return body
}

// postJSON sends body to path on domain as JSON, the way the block editor
// saves, and returns the status.
func postJSON(t *testing.T, domain, path string, body []byte) int {
	t.Helper()

	request, err := http.NewRequest(http.MethodPost, "http://"+domain+path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}

	request.Header.Set("Content-Type", "application/json")

	response, err := webClient().Do(request)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer response.Body.Close()

	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))

	return response.StatusCode
}
