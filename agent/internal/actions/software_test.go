package actions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"rayxo/agent/internal/detached"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/software"
	"rayxo/agent/internal/webserver"
)

type fakeSoftware struct {
	started  []software.Change
	startErr error
	state    *software.State
}

func (f *fakeSoftware) Overview(context.Context) (software.Overview, error) {
	return software.Overview{PHP: []software.PHP{{Version: "8.3", Installed: true}}}, nil
}

func (f *fakeSoftware) Start(_ context.Context, change software.Change) error {
	if f.startErr != nil {
		return f.startErr
	}

	f.started = append(f.started, change)

	return nil
}

func (f *fakeSoftware) Status(context.Context) (*software.State, error) { return f.state, nil }

func callMethod(t *testing.T, methods map[string]rpc.Method, name, params string) (string, error) {
	t.Helper()

	result, err := methods[name].Handler(t.Context(), json.RawMessage(params))
	if err != nil {
		return "", err
	}

	content, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}

	return string(content), nil
}

func reasonOf(t *testing.T, err error) string {
	t.Helper()

	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) {
		t.Fatalf("err = %v, want an rpc.Error", err)
	}

	data, _ := rpcErr.Data.(map[string]string)

	return data["reason"]
}

func TestSoftwareStartTakesOnlyKnownChanges(t *testing.T) {
	fake := &fakeSoftware{}
	methods := softwareMethods(fake)

	if _, err := callMethod(t, methods, "software.start", `{"operation":"php_extensions","php_version":"8.3","extensions":["apcu"]}`); err != nil {
		t.Fatal(err)
	}

	if len(fake.started) != 1 || fake.started[0].PHPVersion != "8.3" || !slices.Equal(fake.started[0].Extensions, []string{"apcu"}) {
		t.Fatalf("started = %+v", fake.started)
	}

	for _, params := range []string{
		`{"operation":"apt","php_version":"8.3"}`,
		`{"operation":"php_install","php_version":"8.3 nginx"}`,
		`{"operation":"php_extensions","php_version":"8.3","extensions":["xdebug"]}`,
		`{"operation":"php_remove","php_version":"8.4"}`,
		`{"operation":"php_install","php_version":"8.6","package":"nginx"}`,
		`{}`,
	} {
		var rpcErr *rpc.Error
		if _, err := callMethod(t, methods, "software.start", params); !errors.As(err, &rpcErr) || rpcErr.Code != rpc.CodeInvalidParams {
			t.Errorf("%s: err = %v, want invalid params", params, err)
		}
	}

	if len(fake.started) != 1 {
		t.Fatalf("started = %+v", fake.started)
	}
}

func TestSoftwareStartSaysWhyItRefuses(t *testing.T) {
	const remove = `{"operation":"php_remove","php_version":"7.4"}`

	fake := &fakeSoftware{startErr: detached.ErrRunning}
	if _, err := callMethod(t, softwareMethods(fake), "software.start", remove); reasonOf(t, err) != reasonBusy {
		t.Fatalf("err = %v", err)
	}

	fake.startErr = &webserver.PHPInUseError{Version: "7.4", Accounts: []string{"budi"}}
	if _, err := callMethod(t, softwareMethods(fake), "software.start", remove); reasonOf(t, err) != reasonInUse {
		t.Fatalf("err = %v", err)
	}
}

func TestSoftwareJobIsNullWithoutAChange(t *testing.T) {
	fake := &fakeSoftware{}

	if got, err := callMethod(t, softwareMethods(fake), "software.job", `{}`); err != nil || got != `{"job":null}` {
		t.Fatalf("job = %s, %v", got, err)
	}

	code := 0
	fake.state = &software.State{
		Change: software.Change{Operation: software.InstallPHP, PHPVersion: "8.6", Extensions: []string{}},
		Run:    detached.Run{ExitCode: &code, Log: []string{"done"}},
	}

	want := `{"job":{"operation":"php_install","php_version":"8.6","extensions":[],"started_at":"0001-01-01T00:00:00Z","running":false,"exit_code":0,"error":"","log":["done"]}}`
	if got, err := callMethod(t, softwareMethods(fake), "software.job", `{}`); err != nil || got != want {
		t.Fatalf("job = %s, %v", got, err)
	}
}

func TestOneChangeOfTheServerRunsAtATime(t *testing.T) {
	updating := false
	changes := &serverChanges{background: []backgroundWork{{"an update", func(context.Context) bool { return updating }}}}

	var methods map[string]rpc.Method

	ran := []string{}
	methods = changes.guard(map[string]rpc.Method{
		"outer": {Handler: func(context.Context, json.RawMessage) (any, error) {
			ran = append(ran, "outer")

			// Another change arrives while this one runs.
			_, err := callMethod(t, methods, "inner", `{}`)
			if reasonOf(t, err) != reasonBusy {
				t.Fatalf("err = %v", err)
			}

			return nil, errors.New("outer failed")
		}},
		"inner": {Handler: func(context.Context, json.RawMessage) (any, error) {
			ran = append(ran, "inner")

			return struct{}{}, nil
		}},
		"free": {Handler: func(context.Context, json.RawMessage) (any, error) { return struct{}{}, nil }},
	}, "outer", "inner")

	if _, err := callMethod(t, methods, "outer", `{}`); err == nil || err.Error() != "outer failed" {
		t.Fatalf("err = %v", err)
	}

	// A change that failed makes room for the next.
	if _, err := callMethod(t, methods, "inner", `{}`); err != nil {
		t.Fatal(err)
	}

	updating = true

	if _, err := callMethod(t, methods, "inner", `{}`); reasonOf(t, err) != reasonBusy {
		t.Fatalf("err = %v", err)
	}

	if _, err := callMethod(t, methods, "free", `{}`); err != nil {
		t.Fatalf("a method that is not guarded: %v", err)
	}

	if !slices.Equal(ran, []string{"outer", "inner"}) {
		t.Fatalf("ran = %v", ran)
	}
}
