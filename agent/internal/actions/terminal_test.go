package actions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/sysuser"
	"rayxo/agent/internal/terminal"
)

// fakeTerminals gives every account the same ticket, or fails.
type fakeTerminals struct {
	asked []string
	err   error
}

func (f *fakeTerminals) Ticket(_ context.Context, name, origin string) (string, error) {
	f.asked = append(f.asked, name+" "+origin)

	return "t0ken", f.err
}

func askTicket(terminals terminalServer, raw string) (any, error) {
	return terminalMethods(terminals)["terminal.ticket"].Handler(context.Background(), json.RawMessage(raw))
}

func TestATerminalTicketIsForTheAccountAndThePanelsAddress(t *testing.T) {
	registry := rpc.NewRegistry()
	Register(registry, Config{})

	if !slices.Contains(registry.Names(), "terminal.ticket") {
		t.Error("terminal.ticket is not registered")
	}

	terminals := &fakeTerminals{}

	result, err := askTicket(terminals, `{"username":"budi","origin":"https://panel.test:2222"}`)
	if err != nil {
		t.Fatal(err)
	}

	if encoded, _ := json.Marshal(result); string(encoded) != `{"ticket":"t0ken"}` {
		t.Errorf("result = %s", encoded)
	}

	if !slices.Equal(terminals.asked, []string{"budi https://panel.test:2222"}) {
		t.Errorf("asked = %q", terminals.asked)
	}

	// Backups and deploys hold the account's lock for long; a terminal must
	// not wait for them.
	if terminalMethods(terminals)["terminal.ticket"].LockKey != nil {
		t.Error("terminal.ticket locks the account")
	}
}

func TestATerminalTicketThatIsRefusedSaysWhy(t *testing.T) {
	const params = `{"username":"budi","origin":"https://panel.test"}`

	for name, test := range map[string]struct {
		terminals terminalServer
		params    string
		code      int
	}{
		"a bad username":  {&fakeTerminals{}, `{"username":"../budi","origin":"https://panel.test"}`, rpc.CodeInvalidParams},
		"unknown params":  {&fakeTerminals{}, `{"username":"budi","origin":"https://panel.test","root":true}`, rpc.CodeInvalidParams},
		"a bad origin":    {&fakeTerminals{err: terminal.ErrOrigin}, params, rpc.CodeInvalidParams},
		"no SSH":          {&fakeTerminals{err: terminal.ErrNotAllowed}, params, rpc.CodeActionFailed},
		"too many":        {&fakeTerminals{err: terminal.ErrTooMany}, params, rpc.CodeBusy},
		"no terminals":    {nil, params, rpc.CodeActionFailed},
		"no such account": {&fakeTerminals{err: rpc.Errorf(rpc.CodeActionFailed, "account budi does not exist")}, params, rpc.CodeActionFailed},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := askTicket(test.terminals, test.params)
			assertCode(t, err, test.code)
		})
	}
}

func TestOnlyAccountsWithALoginShellHaveATerminal(t *testing.T) {
	system := newFakeSystem()
	system.addAccount("budi", 1001)
	system.addAccount("sari", 1002)
	system.users["deploy"] = sysuser.User{Name: "deploy", UID: 1000, GID: 1000, Home: "/home/deploy", Shell: loginShell}

	accounts := accountActions{system: system}

	// As account.set_ssh leaves it, and as it was before.
	if err := system.SetShell(t.Context(), "budi", loginShell); err != nil {
		t.Fatal(err)
	}

	if err := system.SetShell(t.Context(), "sari", noLoginShell); err != nil {
		t.Fatal(err)
	}

	account, err := accounts.terminalAccount(t.Context(), "budi")
	if want := (terminal.Account{Name: "budi", UID: 1001, GID: 1001, Home: "/home/budi"}); err != nil || account != want {
		t.Errorf("budi = %+v, %v", account, err)
	}

	for _, name := range []string{"sari", "nobody-here"} {
		if _, err := accounts.terminalAccount(t.Context(), name); !errors.Is(err, terminal.ErrNotAllowed) {
			t.Errorf("%s = %v, want ErrNotAllowed", name, err)
		}
	}

	for _, name := range []string{"deploy", "root"} {
		if account, err := accounts.terminalAccount(t.Context(), name); err == nil {
			t.Errorf("%s, no hosting account, gets %+v", name, account)
		}
	}
}
