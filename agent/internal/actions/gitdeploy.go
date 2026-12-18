package actions

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"rayxo/agent/internal/gitdeploy"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/sysuser"
	"rayxo/agent/internal/validate"
)

// gitDeployTimeout bounds git.deploy: fetching the branch, checking it out
// and the post-deploy command (gitdeploy bounds each step itself).
const gitDeployTimeout = 30 * time.Minute

// gitServer is what the git.* actions need. *gitdeploy.Manager implements it.
type gitServer interface {
	Key(ctx context.Context, repo gitdeploy.Repository, replace bool) (string, error)
	Deploy(ctx context.Context, repo gitdeploy.Repository) (gitdeploy.Result, error)
	Remove(ctx context.Context, repo gitdeploy.Repository) error
}

// gitKeyParams are the params of git.remove, and the start of those of the
// other git.* methods: the account and the name of the repository's deploy
// key.
type gitKeyParams struct {
	Username string `json:"username"`
	Key      string `json:"key"`
}

func (p gitKeyParams) account() string { return p.Username }

func (p gitKeyParams) validate() error {
	if err := validate.Username(p.Username); err != nil {
		return err
	}

	return gitdeploy.ValidKey(p.Key)
}

func (p gitKeyParams) repository(user sysuser.User) gitdeploy.Repository {
	return gitdeploy.Repository{
		Account: gitdeploy.Account{User: user.Name, UID: user.UID, GID: user.GID, Home: user.Home},
		Key:     p.Key,
	}
}

// gitNewKeyParams are the params of git.key. Replace makes a new key in place
// of the old one.
type gitNewKeyParams struct {
	gitKeyParams

	Replace bool `json:"replace"`
}

// gitDeployParams are the params of git.deploy: the repository's address,
// branch, folder (relative to the home, inside domains/) and post-deploy
// command, which may be empty.
type gitDeployParams struct {
	gitKeyParams

	URL     string `json:"url"`
	Branch  string `json:"branch"`
	Folder  string `json:"folder"`
	Command string `json:"command"`
}

func (p gitDeployParams) validate() error {
	if err := p.gitKeyParams.validate(); err != nil {
		return err
	}

	if err := gitdeploy.ValidURL(p.URL); err != nil {
		return err
	}

	if err := gitdeploy.ValidBranch(p.Branch); err != nil {
		return err
	}

	if err := gitdeploy.ValidFolder(p.Folder); err != nil {
		return err
	}

	return gitdeploy.ValidCommand(p.Command)
}

func (p gitDeployParams) repository(user sysuser.User) gitdeploy.Repository {
	repo := p.gitKeyParams.repository(user)
	repo.URL = p.URL
	repo.Branch = p.Branch
	repo.Folder = p.Folder
	repo.Command = p.Command

	return repo
}

// gitActions implements the git.* methods.
type gitActions struct {
	accounts accountActions
	server   gitServer
}

// gitMethods returns the git.* methods by name. All of them lock the account,
// like the account.* methods: a deploy and the account's other changes never
// run at the same time.
func gitMethods(system accountSystem, server gitServer) map[string]rpc.Method {
	actions := gitActions{accounts: accountActions{system: system}, server: server}

	return map[string]rpc.Method{
		"git.key":    {Handler: actions.key, LockKey: webLockKey[gitNewKeyParams]},
		"git.deploy": {Handler: actions.deploy, LockKey: webLockKey[gitDeployParams], Timeout: gitDeployTimeout},
		"git.remove": {Handler: actions.remove, LockKey: webLockKey[gitKeyParams]},
	}
}

// key implements git.key: make the repository's deploy key when it has none
// yet, as the account, and return its public key.
func (g gitActions) key(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[gitNewKeyParams](raw)
	if err != nil {
		return nil, err
	}

	user, err := g.accounts.requireAccount(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	publicKey, err := g.server.Key(ctx, params.repository(user), params.Replace)
	if err != nil {
		return nil, gitError(err, "make the deploy key")
	}

	return map[string]any{"public_key": publicKey}, nil
}

// deploy implements git.deploy: make the repository's folder match its branch
// and run its post-deploy command, as the account.
func (g gitActions) deploy(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[gitDeployParams](raw)
	if err != nil {
		return nil, err
	}

	user, err := g.accounts.requireAccount(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	result, err := g.server.Deploy(ctx, params.repository(user))
	if err != nil {
		return nil, gitError(err, "deploy "+params.Folder)
	}

	return result, nil
}

// remove implements git.remove: delete the repository's deploy key. A missing
// account still succeeds: its home, and the key with it, is gone.
func (g gitActions) remove(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[gitKeyParams](raw)
	if err != nil {
		return nil, err
	}

	user, found, err := g.accounts.findAccount(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	if !found {
		return struct{}{}, nil
	}

	if err := g.server.Remove(ctx, params.repository(user)); err != nil {
		return nil, gitError(err, "remove the deploy key")
	}

	return struct{}{}, nil
}

// gitError passes on a failure the account can act on (a deploy key the Git
// server refused, a branch that does not exist, a post-deploy command that
// failed) and otherwise logs the system detail and returns a generic failure,
// so panel users never see system paths.
func gitError(err error, what string) error {
	if failure, ok := errors.AsType[*gitdeploy.Error](err); ok {
		return rpc.Errorf(rpc.CodeActionFailed, "%s", failure.Message)
	}

	if rpcErr, ok := errors.AsType[*rpc.Error](err); ok {
		return rpcErr
	}

	slog.Error("Git deploy command failed", "task", what, "error", err)

	return rpc.Errorf(rpc.CodeActionFailed, "could not %s; the agent log has the details", what)
}
