package actions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"rayxo/agent/internal/mailtrace"
	"rayxo/agent/internal/rpc"
)

type fakeTracer struct {
	cursor string
	since  time.Time
	calls  int
	err    error
}

func (f *fakeTracer) Read(_ context.Context, cursor string, since time.Time) (mailtrace.Report, error) {
	f.cursor, f.since = cursor, since
	f.calls++

	return mailtrace.Report{Messages: []*mailtrace.Message{}, Cursor: "next", Complete: true}, f.err
}

func TestMailTraceIsRegisteredAndLocksNothing(t *testing.T) {
	registry := rpc.NewRegistry()
	Register(registry, Config{})

	if !slices.Contains(registry.Names(), "mail.trace") {
		t.Fatal("mail.trace is not registered")
	}

	if mailTraceMethods(&fakeTracer{})["mail.trace"].LockKey != nil {
		t.Fatal("mail.trace only reads, so it must not lock anything")
	}
}

func TestMailTraceReadsFromTheCursorItIsGiven(t *testing.T) {
	const cursor = "s=3f1ae8097b134f4f8a2ca250673528ea;i=abc;b=97a9f4284b61483d80b52bcfff5b956a;m=e639f131;t=662cf309ceb4e;x=52b7f60a1"

	tracer := &fakeTracer{}

	result, err := mailTraceMethods(tracer)["mail.trace"].Handler(context.Background(), json.RawMessage(`{"cursor":"`+cursor+`","days":7}`))
	if err != nil {
		t.Fatal(err)
	}

	if ago := time.Since(tracer.since); tracer.cursor != cursor || ago < 6*24*time.Hour || ago > 8*24*time.Hour {
		t.Errorf("read from %q since %v", tracer.cursor, tracer.since)
	}

	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}

	if want := `{"messages":[],"cursor":"next","complete":true}`; string(encoded) != want {
		t.Errorf("result %s, want %s", encoded, want)
	}
}

func TestMailTraceRefusesWhatIsNoCursor(t *testing.T) {
	for _, params := range []string{`{"cursor":"--file=/etc/shadow"}`, `{"days":-1}`, `{"days":100000}`, `{"file":"x"}`} {
		tracer := &fakeTracer{}

		if _, err := mailTraceMethods(tracer)["mail.trace"].Handler(context.Background(), json.RawMessage(params)); err == nil || tracer.calls != 0 {
			t.Errorf("%s was accepted (error %v)", params, err)
		}
	}

	if _, err := mailTraceMethods(&fakeTracer{err: errors.New("no journal")})["mail.trace"].Handler(context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Error("trouble with the journal was not reported")
	}
}
