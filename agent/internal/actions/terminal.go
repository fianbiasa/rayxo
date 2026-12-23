package actions

import (
	"context"
	"encoding/json"
	"errors"

	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/sysuser"
	"rayxo/agent/internal/terminal"
	"rayxo/agent/internal/validate"
)

// terminalServer hands out the tickets of web terminals. *terminal.Server
// implements it.
type terminalServer interface {
	Ticket(ctx context.Context, name, origin string) (string, error)
}

// terminalTicketParams are the params of terminal.ticket: whose terminal, and
// the origin of the panel's page that will open it, such as
// https://panel.example.com:2222.
type terminalTicketParams struct {
	Username string `json:"username"`
	Origin   string `json:"origin"`
}

func (p terminalTicketParams) account() string { return p.Username }

func (p terminalTicketParams) validate() error {
	return validate.Username(p.Username)
}

// terminalMethods returns the web terminal methods by name. They do not lock
// the account: a terminal opens also while a backup or a Git deploy runs. What
// must not happen meanwhile, removing the account's jail, the jail's own gate
// keeps out (jail.Manager.Enter).
func terminalMethods(terminals terminalServer) map[string]rpc.Method {
	return map[string]rpc.Method{
		"terminal.ticket": {Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			params, err := decodeWebParams[terminalTicketParams](raw)
			if err != nil {
				return nil, err
			}

			if terminals == nil {
				return nil, rpc.Errorf(rpc.CodeActionFailed, "this server does not serve web terminals")
			}

			ticket, err := terminals.Ticket(ctx, params.Username, params.Origin)

			switch {
			case errors.Is(err, terminal.ErrOrigin):
				return nil, rpc.Errorf(rpc.CodeInvalidParams, "%q is %v", params.Origin, err)
			case errors.Is(err, terminal.ErrNotAllowed):
				return nil, rpc.Errorf(rpc.CodeActionFailed, "account %s has no SSH access", params.Username)
			case errors.Is(err, terminal.ErrTooMany):
				return nil, rpc.Errorf(rpc.CodeBusy, "%v", err)
			case err != nil:
				return nil, err
			}

			return map[string]any{"ticket": ticket}, nil
		}},
	}
}

// TerminalAccount returns the account called name when it may have a web
// terminal: one of rayxo's with SSH on, the ones sshd lets in to a shell.
// account.set_ssh gives an account its login shell last and takes it away
// first, and suspending takes it away before it removes the jail.
func TerminalAccount(ctx context.Context, name string) (terminal.Account, error) {
	return accountActions{system: sysuser.System{}}.terminalAccount(ctx, name)
}

func (a accountActions) terminalAccount(ctx context.Context, name string) (terminal.Account, error) {
	user, found, err := a.findAccount(ctx, name)
	if err != nil {
		return terminal.Account{}, err
	}

	if !found || user.Shell != loginShell {
		return terminal.Account{}, terminal.ErrNotAllowed
	}

	return terminal.Account{Name: user.Name, UID: user.UID, GID: user.GID, Home: user.Home}, nil
}
