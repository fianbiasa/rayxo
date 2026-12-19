package actions

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"rayxo/agent/internal/gitdeploy"
	"rayxo/agent/internal/rpc"
)

// fakeGitServer records the repositories the git.* methods hand to the
// manager and fails with err when set.
type fakeGitServer struct {
	keys     []gitdeploy.Repository
	replaced []bool
	deployed []gitdeploy.Repository
	removed  []gitdeploy.Repository
	err      error
}

func (f *fakeGitServer) Key(_ context.Context, repo gitdeploy.Repository, replace bool) (string, error) {
	f.keys = append(f.keys, repo)
	f.replaced = append(f.replaced, replace)

	return "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMyPMcCVqWTDcLMrVhC2N5bjaDrHk5kZVnnok3LobQbn rayxo-deploy@host", f.err
}

func (f *fakeGitServer) Deploy(_ context.Context, repo gitdeploy.Repository) (gitdeploy.Result, error) {
	f.deployed = append(f.deployed, repo)

	return gitdeploy.Result{Commit: "0123456789abcdef0123456789abcdef01234567", Subject: "Add the home page", Log: "==> done"}, f.err
}

func (f *fakeGitServer) Remove(_ context.Context, repo gitdeploy.Repository) error {
	f.removed = append(f.removed, repo)

	return f.err
}

// callGit runs a git.* method the way the server does: lock key first, then
// the handler.
func callGit(t *testing.T, server gitServer, method string, params any) (any, string, error) {
	t.Helper()

	system := newFakeSystem()
	system.addAccount("budi", 1001)

	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}

	registered, ok := gitMethods(system, server)[method]
	if !ok {
		t.Fatalf("unknown method %s", method)
	}

	lock, err := registered.LockKey(raw)
	if err != nil {
		return nil, "", err
	}

	result, err := registered.Handler(context.Background(), raw)

	return result, lock, err
}

func deployParams() map[string]any {
	return map[string]any{
		"username": "budi",
		"key":      "a1b2c3d4e5f6",
		"url":      "git@github.com:budi/site.git",
		"branch":   "main",
		"folder":   "domains/example.com/public_html",
		"command":  "composer install --no-dev",
	}
}

func TestGitDeployHandsTheRepositoryToTheManager(t *testing.T) {
	server := &fakeGitServer{}

	result, lock, err := callGit(t, server, "git.deploy", deployParams())
	if err != nil {
		t.Fatal(err)
	}

	if lock != "account:budi" {
		t.Errorf("lock = %q, want the account locked", lock)
	}

	repo := server.deployed[0]
	want := gitdeploy.Repository{
		Account: gitdeploy.Account{User: "budi", UID: 1001, GID: 1001, Home: "/home/budi"},
		Key:     "a1b2c3d4e5f6",
		URL:     "git@github.com:budi/site.git",
		Branch:  "main",
		Folder:  "domains/example.com/public_html",
		Command: "composer install --no-dev",
	}

	if repo != want {
		t.Errorf("repository = %+v, want %+v", repo, want)
	}

	if got, ok := result.(gitdeploy.Result); !ok || got.Commit != "0123456789abcdef0123456789abcdef01234567" {
		t.Errorf("result = %#v, want the deploy's result", result)
	}
}

func TestGitDeployHasTheTimeOfAGitDeploy(t *testing.T) {
	if got := gitMethods(newFakeSystem(), &fakeGitServer{})["git.deploy"].Timeout; got != gitDeployTimeout {
		t.Errorf("timeout = %s, want %s", got, gitDeployTimeout)
	}
}

func TestGitDeployRefusesInvalidParams(t *testing.T) {
	for name, change := range map[string]func(map[string]any){
		"local path":     func(p map[string]any) { p["url"] = "/home/other/repo.git" },
		"option as url":  func(p map[string]any) { p["url"] = "--upload-pack=touch /tmp/x" },
		"file url":       func(p map[string]any) { p["url"] = "file:///etc" },
		"option branch":  func(p map[string]any) { p["branch"] = "--force" },
		"folder outside": func(p map[string]any) { p["folder"] = ".ssh" },
		"key traversal":  func(p map[string]any) { p["key"] = "../../etc/x" },
		"bad username":   func(p map[string]any) { p["username"] = "Root" },
		"unknown field":  func(p map[string]any) { p["sudo"] = true },
	} {
		params := deployParams()
		change(params)

		server := &fakeGitServer{}

		_, _, err := callGit(t, server, "git.deploy", params)

		var rpcErr *rpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != rpc.CodeInvalidParams {
			t.Errorf("%s: err = %v, want invalid params", name, err)
		}

		if len(server.deployed) != 0 {
			t.Errorf("%s: the manager was asked to deploy", name)
		}
	}
}

func TestGitDeployPassesOnWhatTheAccountCanFixAndHidesTheRest(t *testing.T) {
	server := &fakeGitServer{err: &gitdeploy.Error{Message: "the branch main does not exist in the repository"}}

	_, _, err := callGit(t, server, "git.deploy", deployParams())

	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != rpc.CodeActionFailed || rpcErr.Message != "the branch main does not exist in the repository" {
		t.Errorf("err = %v, want the account's failure passed on", err)
	}

	server = &fakeGitServer{err: errors.New("open /home/budi/.ssh: permission denied")}

	_, _, err = callGit(t, server, "git.deploy", deployParams())

	if !errors.As(err, &rpcErr) || rpcErr.Message != "could not deploy domains/example.com/public_html; the agent log has the details" {
		t.Errorf("err = %v, want a generic failure", err)
	}
}

func TestGitDeployOfAMissingAccountFails(t *testing.T) {
	params := deployParams()
	params["username"] = "gone"

	server := &fakeGitServer{}

	if _, _, err := callGit(t, server, "git.deploy", params); err == nil {
		t.Error("git.deploy of a missing account succeeded")
	}

	if len(server.deployed) != 0 {
		t.Error("the manager was asked to deploy for a missing account")
	}
}

func TestGitKeyReturnsThePublicKey(t *testing.T) {
	server := &fakeGitServer{}

	result, lock, err := callGit(t, server, "git.key", map[string]any{"username": "budi", "key": "a1b2c3d4e5f6", "replace": true})
	if err != nil {
		t.Fatal(err)
	}

	if lock != "account:budi" {
		t.Errorf("lock = %q", lock)
	}

	if !server.replaced[0] || server.keys[0].Key != "a1b2c3d4e5f6" || server.keys[0].Home != "/home/budi" {
		t.Errorf("key call = %+v replace=%v", server.keys[0], server.replaced[0])
	}

	got, ok := result.(map[string]any)
	if !ok || got["public_key"] != "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMyPMcCVqWTDcLMrVhC2N5bjaDrHk5kZVnnok3LobQbn rayxo-deploy@host" {
		t.Errorf("result = %#v", result)
	}
}

func TestGitRemoveOfAMissingAccountSucceeds(t *testing.T) {
	server := &fakeGitServer{}

	if _, _, err := callGit(t, server, "git.remove", map[string]any{"username": "gone", "key": "a1b2c3d4e5f6"}); err != nil {
		t.Fatal(err)
	}

	if len(server.removed) != 0 {
		t.Error("the manager was asked to remove a key of a missing account")
	}

	if _, _, err := callGit(t, server, "git.remove", map[string]any{"username": "budi", "key": "a1b2c3d4e5f6"}); err != nil {
		t.Fatal(err)
	}

	if len(server.removed) != 1 || server.removed[0].Key != "a1b2c3d4e5f6" {
		t.Errorf("removed = %+v", server.removed)
	}
}
