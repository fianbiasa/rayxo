package actions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/drift"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/webserver"
	"rayxo/agent/internal/worker"
)

// fakeWorkerServer records what the worker.* methods hand to the manager and
// fails with err when set.
type fakeWorkerServer struct {
	workers []worker.Worker
	calls   []string
	err     error
}

func (f *fakeWorkerServer) Apply(_ context.Context, w worker.Worker) error {
	f.workers = append(f.workers, w)

	return f.err
}

func (f *fakeWorkerServer) Check(w worker.Worker) (drift.Report, error) {
	f.workers = append(f.workers, w)

	return drift.Report{}, f.err
}

func (f *fakeWorkerServer) Remove(_ context.Context, user string, id int) error {
	f.calls = append(f.calls, "remove "+user)

	return f.err
}

func (f *fakeWorkerServer) Restart(_ context.Context, user string, id int) error {
	f.calls = append(f.calls, "restart "+user)

	return f.err
}

func (f *fakeWorkerServer) Status(_ context.Context, user string, ids []int) ([]worker.State, error) {
	return []worker.State{{ID: ids[0], State: "running", Running: 1, Copies: 1}}, f.err
}

func (f *fakeWorkerServer) Output(context.Context, string, int) ([]worker.Line, error) {
	return []worker.Line{{Text: "halo"}}, f.err
}

// callWorker runs a worker.* method the way the server does: lock key first,
// then the handler.
func callWorker(t *testing.T, server workerServer, method string, params any) (string, error) {
	t.Helper()

	system := newFakeSystem()
	system.addAccount("budi", 1001)

	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}

	registered, ok := workerMethods(system, server)[method]
	if !ok {
		t.Fatalf("unknown method %s", method)
	}

	// Only what changes nothing does not wait for the account.
	if (registered.LockKey == nil) != slices.Contains([]string{"worker.status", "worker.output"}, method) {
		t.Fatalf("%s: unexpected lock", method)
	}

	if registered.LockKey != nil {
		if _, err := registered.LockKey(raw); err != nil {
			return "", err
		}
	}

	answer, err := registered.Handler(context.Background(), raw)
	if err != nil {
		return "", err
	}

	encoded, err := json.Marshal(answer)

	return string(encoded), err
}

func workerParamsOf(changes map[string]any) map[string]any {
	params := map[string]any{
		"username": "budi", "id": 12, "kind": "command", "folder": "domains/toko.example/app",
		"command": "php artisan queue:work", "php_version": "8.4", "copies": 2,
	}

	for key, value := range changes {
		params[key] = value
	}

	return params
}

func TestWorkerRunsAsTheAccount(t *testing.T) {
	server := &fakeWorkerServer{}
	want := worker.Worker{
		User: "budi", UID: 1001, GID: 1001, Home: "/home/budi", ID: 12, Kind: worker.KindCommand,
		Folder: "domains/toko.example/app", Command: "php artisan queue:work", PHP: "8.4", Copies: 2,
	}

	for _, method := range []string{"worker.apply", "worker.check"} {
		server.workers = nil

		if _, err := callWorker(t, server, method, workerParamsOf(nil)); err != nil {
			t.Fatalf("%s: %v", method, err)
		}

		if !slices.Equal(server.workers, []worker.Worker{want}) {
			t.Errorf("%s: %+v, want %+v", method, server.workers, want)
		}
	}
}

func TestWorkerRefusesBadParams(t *testing.T) {
	bad := []map[string]any{
		{"username": "root"},
		{"id": 0},
		{"kind": "daemon"},
		{"folder": ""},
		{"folder": "../sari/domains/x"},
		{"folder": "/home/sari"},
		{"folder": "domains/toko.example/../../../sari"},
		{"command": "php a\nphp b"},
		{"php_version": "../../tmp"},
		{"copies": 11},
		{"path": "/app"},
		{"unknown": true},
	}

	for _, change := range bad {
		server := &fakeWorkerServer{}
		_, err := callWorker(t, server, "worker.apply", workerParamsOf(change))
		assertCode(t, err, rpc.CodeInvalidParams)

		if len(server.workers) != 0 {
			t.Errorf("%v reached the manager", change)
		}
	}

	// An account that is not there gets none.
	_, err := callWorker(t, &fakeWorkerServer{}, "worker.apply", workerParamsOf(map[string]any{"username": "sari"}))
	assertCode(t, err, rpc.CodeActionFailed)

	for _, method := range []string{"worker.remove", "worker.restart", "worker.output"} {
		_, err := callWorker(t, &fakeWorkerServer{}, method, map[string]any{"username": "budi", "id": -1})
		assertCode(t, err, rpc.CodeInvalidParams)
	}

	_, err = callWorker(t, &fakeWorkerServer{}, "worker.status", map[string]any{"username": "budi", "ids": make([]int, maxStatusWorkers+1)})
	assertCode(t, err, rpc.CodeInvalidParams)
}

// Removing a process of an account that is gone already still succeeds, so a
// panel can clean up.
func TestWorkerRemoveNeedsNoAccount(t *testing.T) {
	server := &fakeWorkerServer{}

	if _, err := callWorker(t, server, "worker.remove", map[string]any{"username": "sari", "id": 3}); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(server.calls, []string{"remove sari"}) {
		t.Errorf("calls = %v", server.calls)
	}
}

func TestWorkerAnswersWhatThePanelReads(t *testing.T) {
	for method, want := range map[string]string{
		"worker.status": `{"workers":[{"id":12,"state":"running","running":1,"copies":1,"message":""}]}`,
		"worker.output": `{"lines":[{"time":"0001-01-01T00:00:00Z","copy":0,"text":"halo"}]}`,
	} {
		params := map[string]any{"username": "budi", "id": 12}
		if method == "worker.status" {
			params = map[string]any{"username": "budi", "ids": []int{12}}
		}

		answer, err := callWorker(t, &fakeWorkerServer{}, method, params)
		if err != nil || answer != want {
			t.Errorf("%s: %s, %v; want %s", method, answer, err, want)
		}
	}
}

func TestWorkerPassesOnItsOwnErrorsOnly(t *testing.T) {
	server := &fakeWorkerServer{err: &worker.Error{Message: "the folder domains/x does not exist"}}
	_, err := callWorker(t, server, "worker.apply", workerParamsOf(nil))

	if agentErr := assertCode(t, err, rpc.CodeActionFailed); agentErr.Message != "the folder domains/x does not exist" {
		t.Errorf("message = %q", agentErr.Message)
	}

	server.err = errors.New("write /etc/rayxo-worker/budi-12.env: read-only file system")

	for _, method := range []string{"worker.apply", "worker.check", "worker.remove", "worker.restart", "worker.status", "worker.output"} {
		params := map[string]any{"username": "budi", "id": 12}

		switch method {
		case "worker.apply", "worker.check":
			params = workerParamsOf(nil)
		case "worker.status":
			params = map[string]any{"username": "budi", "ids": []int{12}}
		}

		_, err := callWorker(t, server, method, params)
		if agentErr := assertCode(t, err, rpc.CodeActionFailed); strings.Contains(agentErr.Message, "/etc") {
			t.Errorf("%s shows a system path: %q", method, agentErr.Message)
		}
	}
}

// The processes refuse to start while the file the web server writes for a
// suspended account is there, and Nginx looks for their sockets where they are.
func TestWorkersWatchTheWebServersSuspendedFile(t *testing.T) {
	if worker.DefaultConfig().NginxDir != webserver.DefaultConfig().NginxDir {
		t.Errorf("workers look in %s, the web server writes in %s", worker.DefaultConfig().NginxDir, webserver.DefaultConfig().NginxDir)
	}
}
