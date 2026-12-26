package actions

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"time"

	"rayxo/agent/internal/appstate"
	"rayxo/agent/internal/drift"
	"rayxo/agent/internal/pyapp"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/sysuser"
	"rayxo/agent/internal/validate"
	"rayxo/agent/internal/webserver"
)

// pyappVenvTimeout bounds pyapp.venv: making the virtualenv and installing
// the packages of a long requirements.txt (pyapp bounds each step itself).
const pyappVenvTimeout = 30 * time.Minute

// pyappServer is what the pyapp.* actions need. *pyapp.Manager implements it.
type pyappServer interface {
	Venv(ctx context.Context, app pyapp.App) error
	Provision(ctx context.Context, app pyapp.App, restart bool) error
	Check(app pyapp.App) (drift.Report, error)
	Deprovision(ctx context.Context, domain string) error
	State(ctx context.Context, domain string) (appstate.State, error)
	Restart(ctx context.Context, user, domain string) error
}

// pyappVenvParams are the params of pyapp.venv: the account, the domain, the
// folder the domain is served from and the kind of app, which decides the
// server packages.
type pyappVenvParams struct {
	Username string `json:"username"`
	Domain   string `json:"domain"`
	// Root is the domain's document root, relative to the home, like
	// web.apply_domain's root; empty is domains/<domain>/public_html.
	Root string `json:"root"`
	Type string `json:"type"`
}

func (p pyappVenvParams) account() string { return p.Username }

func (p pyappVenvParams) validate() error {
	if err := validate.Username(p.Username); err != nil {
		return err
	}

	if err := validate.Domain(p.Domain); err != nil {
		return err
	}

	if err := pyapp.ValidDomain(p.Domain); err != nil {
		return err
	}

	if err := webserver.CheckRoot(p.Root); err != nil {
		return err
	}

	return pyapp.ValidType(p.Type)
}

// app is the Python app the params describe, run as user from the domain's
// document root.
func (p pyappVenvParams) app(user sysuser.User) pyapp.App {
	root := p.Root
	if root == "" {
		root = filepath.Join("domains", p.Domain, "public_html")
	}

	return pyapp.App{
		User:    user.Name,
		UID:     user.UID,
		GID:     user.GID,
		Home:    user.Home,
		Domain:  p.Domain,
		WorkDir: filepath.Join(user.Home, root),
		Type:    p.Type,
	}
}

// pyappParams are the params of pyapp.provision and pyapp.check: those of
// pyapp.venv, the app object gunicorn serves (module:object) and the
// account's own environment variables. The env is plaintext inside the
// (encrypted) task payload; the agent writes it 0600, owned by the account.
// Restart has provision restart an app whose settings did not change, after
// pyapp.venv installed packages it has not loaded yet; check ignores it.
type pyappParams struct {
	pyappVenvParams

	Module  string            `json:"module"`
	Env     map[string]string `json:"env"`
	Restart bool              `json:"restart"`
}

func (p pyappParams) validate() error {
	if err := p.pyappVenvParams.validate(); err != nil {
		return err
	}

	if err := pyapp.ValidModule(p.Module); err != nil {
		return err
	}

	return pyapp.ValidEnv(p.Env)
}

func (p pyappParams) app(user sysuser.User) pyapp.App {
	app := p.pyappVenvParams.app(user)
	app.Module = p.Module
	app.Env = p.Env

	return app
}

// pyappDomainParams are the params of pyapp.deprovision, pyapp.status and
// pyapp.restart.
type pyappDomainParams struct {
	Username string `json:"username"`
	Domain   string `json:"domain"`
}

func (p pyappDomainParams) account() string { return p.Username }

func (p pyappDomainParams) validate() error {
	if err := validate.Username(p.Username); err != nil {
		return err
	}

	return validate.Domain(p.Domain)
}

// pyappActions implements the pyapp.* methods.
type pyappActions struct {
	accounts accountActions
	server   pyappServer
}

// pyappMethods returns the pyapp.* methods by name. Those that change an
// account lock it, like the account.* methods.
func pyappMethods(system accountSystem, server pyappServer) map[string]rpc.Method {
	actions := pyappActions{accounts: accountActions{system: system}, server: server}

	return map[string]rpc.Method{
		"pyapp.venv":        {Handler: actions.venv, LockKey: webLockKey[pyappVenvParams], Timeout: pyappVenvTimeout},
		"pyapp.provision":   {Handler: actions.provision, LockKey: webLockKey[pyappParams]},
		"pyapp.check":       {Handler: actions.check, LockKey: webLockKey[pyappParams]},
		"pyapp.deprovision": {Handler: actions.deprovision, LockKey: webLockKey[pyappDomainParams]},
		"pyapp.status":      {Handler: actions.status},
		"pyapp.restart":     {Handler: actions.restart, LockKey: webLockKey[pyappDomainParams]},
	}
}

// venv implements pyapp.venv: it makes the domain's virtualenv when it has
// none yet and installs the app's requirements.txt and gunicorn into it, as
// the account.
func (p pyappActions) venv(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[pyappVenvParams](raw)
	if err != nil {
		return nil, err
	}

	user, err := p.accounts.requireAccount(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	if err := p.server.Venv(ctx, params.app(user)); err != nil {
		return nil, pyappError(err, "set up the virtualenv of "+params.Domain)
	}

	return struct{}{}, nil
}

// provision implements pyapp.provision: it creates or updates the domain's
// Python app service, run as the account's user from the domain's document
// root, starts it (unless the account is suspended) and waits until it
// answers.
func (p pyappActions) provision(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[pyappParams](raw)
	if err != nil {
		return nil, err
	}

	user, err := p.accounts.requireAccount(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	if err := p.server.Provision(ctx, params.app(user), params.Restart); err != nil {
		return nil, pyappError(err, "start the Python app of "+params.Domain)
	}

	return struct{}{}, nil
}

// check implements pyapp.check: report whether the domain's Python app unit
// and environment file drifted, without writing.
func (p pyappActions) check(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[pyappParams](raw)
	if err != nil {
		return nil, err
	}

	user, err := p.accounts.requireAccount(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	report, err := p.server.Check(params.app(user))
	if err != nil {
		return nil, pyappError(err, "check the Python app of "+params.Domain)
	}

	return report, nil
}

// deprovision implements pyapp.deprovision. A missing service or account
// still succeeds, like nodeapp.deprovision.
func (p pyappActions) deprovision(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[pyappDomainParams](raw)
	if err != nil {
		return nil, err
	}

	if err := p.server.Deprovision(ctx, params.Domain); err != nil {
		return nil, pyappError(err, "remove the Python app of "+params.Domain)
	}

	return struct{}{}, nil
}

// restart implements pyapp.restart: restart the app after the account changed
// its code or its packages, and wait until it answers again.
func (p pyappActions) restart(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[pyappDomainParams](raw)
	if err != nil {
		return nil, err
	}

	if err := p.server.Restart(ctx, params.Username, params.Domain); err != nil {
		return nil, pyappError(err, "restart the Python app of "+params.Domain)
	}

	return struct{}{}, nil
}

// status implements pyapp.status: how the domain's app is doing right now. It
// changes nothing, so it does not wait for what is being done to the account.
func (p pyappActions) status(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[pyappDomainParams](raw)
	if err != nil {
		return nil, err
	}

	state, err := p.server.State(ctx, params.Domain)
	if err != nil {
		return nil, pyappError(err, "check the Python app of "+params.Domain)
	}

	return state, nil
}

// pyappError passes on a failure about the account's own app (no virtualenv,
// a package pip could not install, an app that stopped right after it
// started) and otherwise logs the system detail and returns a generic
// failure, so panel users never see system paths.
func pyappError(err error, what string) error {
	if app, ok := errors.AsType[*pyapp.Error](err); ok {
		return rpc.Errorf(rpc.CodeActionFailed, "%s", app.Message)
	}

	if rpcErr, ok := errors.AsType[*rpc.Error](err); ok {
		return rpcErr
	}

	slog.Error("Python app command failed", "task", what, "error", err)

	return rpc.Errorf(rpc.CodeActionFailed, "could not %s; the agent log has the details", what)
}
