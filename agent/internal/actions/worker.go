package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"rayxo/agent/internal/drift"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/sysuser"
	"rayxo/agent/internal/validate"
	"rayxo/agent/internal/webserver"
	"rayxo/agent/internal/worker"
)

// maxStatusWorkers bounds how many processes one worker.status asks about.
const maxStatusWorkers = 200

// workerServer is what the worker.* actions need. *worker.Manager
// implements it.
type workerServer interface {
	Apply(ctx context.Context, w worker.Worker) error
	Check(w worker.Worker) (drift.Report, error)
	Remove(ctx context.Context, user string, id int) error
	Restart(ctx context.Context, user string, id int) error
	Status(ctx context.Context, user string, ids []int) ([]worker.State, error)
	Output(ctx context.Context, user string, id int) ([]worker.Line, error)
}

// workerParams are the params of worker.apply and worker.check: the
// account, the panel's number of the process and how it runs.
type workerParams struct {
	Username string `json:"username"`
	ID       int    `json:"id"`
	Kind     string `json:"kind"`
	// Folder is where it runs, relative to the home, inside domains/.
	Folder string `json:"folder"`
	// Command is what bash runs; none for Reverb.
	Command string `json:"command"`
	// Path is what the addresses of Reverb start with.
	Path string `json:"path"`
	// PHPVersion is the version "php" stands for in the command.
	PHPVersion string `json:"php_version"`
	Copies     int    `json:"copies"`
}

func (p workerParams) account() string { return p.Username }

func (p workerParams) validate() error {
	if err := validate.Username(p.Username); err != nil {
		return err
	}

	if p.Folder == "" {
		return errors.New("the process needs a folder to run in")
	}

	if err := webserver.CheckRoot(p.Folder); err != nil {
		return errors.New(strings.Replace(err.Error(), "document root", "folder", 1))
	}

	return p.worker(sysuser.User{}).Validate()
}

func (p workerParams) worker(user sysuser.User) worker.Worker {
	return worker.Worker{
		User:    user.Name,
		UID:     user.UID,
		GID:     user.GID,
		Home:    user.Home,
		ID:      p.ID,
		Kind:    p.Kind,
		Folder:  p.Folder,
		Command: p.Command,
		Path:    p.Path,
		PHP:     p.PHPVersion,
		Copies:  p.Copies,
	}
}

// workerIDParams are the params of worker.remove, worker.restart and
// worker.output.
type workerIDParams struct {
	Username string `json:"username"`
	ID       int    `json:"id"`
}

func (p workerIDParams) account() string { return p.Username }

func (p workerIDParams) validate() error {
	if p.ID < 1 {
		return errors.New("the process needs its number")
	}

	return validate.Username(p.Username)
}

// workerStatusParams are the params of worker.status.
type workerStatusParams struct {
	Username string `json:"username"`
	IDs      []int  `json:"ids"`
}

func (p workerStatusParams) account() string { return p.Username }

func (p workerStatusParams) validate() error {
	if len(p.IDs) > maxStatusWorkers {
		return fmt.Errorf("at most %d processes at once", maxStatusWorkers)
	}

	return validate.Username(p.Username)
}

// workerActions implements the worker.* methods.
type workerActions struct {
	accounts accountActions
	server   workerServer
}

// workerMethods returns the worker.* methods by name. Those that change an
// account lock it, like the account.* methods.
func workerMethods(system accountSystem, server workerServer) map[string]rpc.Method {
	actions := workerActions{accounts: accountActions{system: system}, server: server}

	return map[string]rpc.Method{
		"worker.apply":   {Handler: actions.apply, LockKey: webLockKey[workerParams]},
		"worker.check":   {Handler: actions.check, LockKey: webLockKey[workerParams]},
		"worker.remove":  {Handler: actions.remove, LockKey: webLockKey[workerIDParams]},
		"worker.restart": {Handler: actions.restart, LockKey: webLockKey[workerIDParams]},
		"worker.status":  {Handler: actions.status},
		"worker.output":  {Handler: actions.output},
	}
}

// apply implements worker.apply: it makes the process run as it is set, as
// the account's user (unless the account is suspended).
func (a workerActions) apply(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[workerParams](raw)
	if err != nil {
		return nil, err
	}

	user, err := a.accounts.requireAccount(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	if err := a.server.Apply(ctx, params.worker(user)); err != nil {
		return nil, workerError(err, fmt.Sprintf("start background process %d of %s", params.ID, params.Username))
	}

	return struct{}{}, nil
}

// check implements worker.check: whether the units and the environment file
// of the process drifted, without writing.
func (a workerActions) check(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[workerParams](raw)
	if err != nil {
		return nil, err
	}

	user, err := a.accounts.requireAccount(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	report, err := a.server.Check(params.worker(user))
	if err != nil {
		return nil, workerError(err, fmt.Sprintf("check background process %d of %s", params.ID, params.Username))
	}

	return report, nil
}

// remove implements worker.remove: it stops the process and takes it off the
// server. One that is gone, or an account that is, still succeeds.
func (a workerActions) remove(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[workerIDParams](raw)
	if err != nil {
		return nil, err
	}

	if err := a.server.Remove(ctx, params.Username, params.ID); err != nil {
		return nil, workerError(err, fmt.Sprintf("remove background process %d of %s", params.ID, params.Username))
	}

	return struct{}{}, nil
}

// restart implements worker.restart: each copy starts again once it finished
// its job, with the code the account changed.
func (a workerActions) restart(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[workerIDParams](raw)
	if err != nil {
		return nil, err
	}

	if err := a.server.Restart(ctx, params.Username, params.ID); err != nil {
		return nil, workerError(err, fmt.Sprintf("restart background process %d of %s", params.ID, params.Username))
	}

	return struct{}{}, nil
}

// status implements worker.status: how the processes are doing right now. It
// changes nothing, so it does not wait for what is being done to the account.
func (a workerActions) status(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[workerStatusParams](raw)
	if err != nil {
		return nil, err
	}

	states, err := a.server.Status(ctx, params.Username, params.IDs)
	if err != nil {
		return nil, workerError(err, "check the background processes of "+params.Username)
	}

	return map[string][]worker.State{"workers": states}, nil
}

// output implements worker.output: the last lines the process printed.
func (a workerActions) output(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[workerIDParams](raw)
	if err != nil {
		return nil, err
	}

	lines, err := a.server.Output(ctx, params.Username, params.ID)
	if err != nil {
		return nil, workerError(err, fmt.Sprintf("read the output of background process %d of %s", params.ID, params.Username))
	}

	return map[string][]worker.Line{"lines": lines}, nil
}

// workerError passes on a failure about the account's own process and
// otherwise logs the system detail and returns a generic failure, so panel
// users never see system paths.
func workerError(err error, what string) error {
	if own, ok := errors.AsType[*worker.Error](err); ok {
		return rpc.Errorf(rpc.CodeActionFailed, "%s", own.Message)
	}

	if rpcErr, ok := errors.AsType[*rpc.Error](err); ok {
		return rpcErr
	}

	slog.Error("background process command failed", "task", what, "error", err)

	return rpc.Errorf(rpc.CodeActionFailed, "could not %s; the agent log has the details", what)
}
