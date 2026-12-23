package terminal

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"sync"
	"time"
)

// tickets are the terminals the panel asked for that no browser opened yet.
// They live in memory only: after a restart of the agent the browser asks the
// panel for a new one.
type tickets struct {
	ttl time.Duration
	now func() time.Time

	mu sync.Mutex
	// open is keyed by the hash of each token, so looking one up tells
	// nothing about the others through its timing.
	open map[[sha256.Size]byte]ticket
}

type ticket struct {
	account string
	origin  string
	expires time.Time
}

// issue returns a new token that opens one terminal of account, from a page
// of origin, until it expires.
func (t *tickets) issue(account, origin string) (string, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}

	token := base64.RawURLEncoding.EncodeToString(secret)
	now := t.now()

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.open == nil {
		t.open = map[[sha256.Size]byte]ticket{}
	}

	for key, old := range t.open {
		if !now.Before(old.expires) {
			delete(t.open, key)
		}
	}

	t.open[sha256.Sum256([]byte(token))] = ticket{account: account, origin: origin, expires: now.Add(t.ttl)}

	return token, nil
}

// redeem returns whose terminal token opens. A token is gone once it was
// shown, also when it came from another origin than the panel's page.
func (t *tickets) redeem(token, origin string) (account string, ok bool) {
	key := sha256.Sum256([]byte(token))

	t.mu.Lock()
	defer t.mu.Unlock()

	found, ok := t.open[key]
	if !ok {
		return "", false
	}

	delete(t.open, key)

	if found.origin != origin || !t.now().Before(found.expires) {
		return "", false
	}

	return found.account, true
}
