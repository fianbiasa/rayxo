package actions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"rayxo/agent/internal/bfm"
	"rayxo/agent/internal/clamav"
	"rayxo/agent/internal/crowdsec"
	"rayxo/agent/internal/detached"
	"rayxo/agent/internal/malware"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/security"
)

// fakeProtection is fail2ban and CrowdSec in one: it records what each is
// asked, in order.
type fakeProtection struct {
	calls     []string
	unblock   error
	whitelist error
}

func (f *fakeProtection) add(format string, args ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

type fakeFail2ban struct{ *fakeProtection }

func (f fakeFail2ban) Status(context.Context) (bfm.Report, error) { return bfm.Report{}, nil }

func (f fakeFail2ban) Unban(_ context.Context, ip string) error {
	f.add("fail2ban unban %s", ip)

	return nil
}

func (f fakeFail2ban) SetWhitelist(_ context.Context, addresses []string) error {
	f.add("fail2ban whitelist %s", strings.Join(addresses, " "))

	return f.whitelist
}

type fakeBlocklist struct{ *fakeProtection }

func (f fakeBlocklist) Status(context.Context) (crowdsec.Status, error) {
	return crowdsec.Status{Shared: -1, Blocked: []crowdsec.Block{}}, nil
}

func (f fakeBlocklist) Disable(context.Context) error {
	f.add("crowdsec off")

	return nil
}

func (f fakeBlocklist) Unblock(_ context.Context, address string) error {
	f.add("crowdsec unblock %s", address)

	return f.unblock
}

func (f fakeBlocklist) Refresh(context.Context) error {
	f.add("crowdsec refresh")

	return nil
}

func TestCrowdSecFollowsTheBruteForceProtection(t *testing.T) {
	both := &fakeProtection{}
	methods := bruteForceMethods(fakeFail2ban{both}, fakeBlocklist{both})

	if _, err := callMethod(t, methods, "bfm.unban", `{"ip":"192.0.2.7"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := callMethod(t, methods, "bfm.whitelist", `{"ips":["192.0.2.0/24"]}`); err != nil {
		t.Fatal(err)
	}

	want := []string{"fail2ban unban 192.0.2.7", "crowdsec unblock 192.0.2.7", "fail2ban whitelist 192.0.2.0/24", "crowdsec refresh"}
	if !slices.Equal(both.calls, want) {
		t.Errorf("calls %q, want %q", both.calls, want)
	}

	// An address that stays blocked in one of the two is not unblocked.
	both.unblock = errors.New("the API is down")
	if _, err := callMethod(t, methods, "bfm.unban", `{"ip":"192.0.2.7"}`); err == nil {
		t.Error("said to be unblocked while CrowdSec still blocks it")
	}

	both.calls, both.whitelist = nil, errors.New("not an address")
	if _, err := callMethod(t, methods, "bfm.whitelist", `{"ips":["x"]}`); err == nil || slices.Contains(both.calls, "crowdsec refresh") {
		t.Errorf("a whitelist that was refused: %v, %q", err, both.calls)
	}
}

type fakeJobs struct {
	started  []string
	startErr error
}

func (f *fakeJobs) Start(_ context.Context, tool string) error {
	if f.startErr == nil {
		f.started = append(f.started, tool)
	}

	return f.startErr
}

func (f *fakeJobs) Status(context.Context) (*security.State, error) { return nil, nil }

func TestOnlyKnownToolsAreTurnedOn(t *testing.T) {
	jobs := &fakeJobs{}
	methods := securityJobMethods(jobs)

	for _, tool := range []string{security.CrowdSec, security.Lynis} {
		if _, err := callMethod(t, methods, "security.start", `{"tool":"`+tool+`"}`); err != nil {
			t.Errorf("%s: %v", tool, err)
		}
	}
	for _, params := range []string{`{}`, `{"tool":"nmap"}`, `{"tool":"lynis; reboot"}`, `{"tool":"lynis","package":"x"}`} {
		var rpcErr *rpc.Error
		if _, err := callMethod(t, methods, "security.start", params); !errors.As(err, &rpcErr) || rpcErr.Code != rpc.CodeInvalidParams {
			t.Errorf("%s: %v, want invalid params", params, err)
		}
	}
	if !slices.Equal(jobs.started, []string{security.CrowdSec, security.Lynis}) {
		t.Errorf("started %q", jobs.started)
	}

	jobs.startErr = detached.ErrRunning
	if _, err := callMethod(t, methods, "security.start", `{"tool":"lynis"}`); reasonOf(t, err) != reasonBusy {
		t.Errorf("err = %v", err)
	}
	if got, err := callMethod(t, methods, "security.job", `{}`); err != nil || got != `{"job":null}` {
		t.Errorf("job = %s, %v", got, err)
	}
}

type fakeMalware struct {
	malwareCheck
	err error
	ids []string
}

func (f *fakeMalware) Quarantine(id string) error {
	f.ids = append(f.ids, id)

	return f.err
}

func TestWhyAFoundFileIsNotMoved(t *testing.T) {
	check := &fakeMalware{}
	methods := malwareMethods(check)

	if _, err := callMethod(t, methods, "malware.quarantine", `{"id":"abc"}`); err != nil || !slices.Equal(check.ids, []string{"abc"}) {
		t.Fatalf("%v, %q", err, check.ids)
	}

	for reason, err := range map[string]error{
		reasonNotFound: malware.ErrNotFound,
		reasonChanged:  fmt.Errorf("move it: %w", clamav.ErrFileChanged),
	} {
		check.err = err
		if _, err := callMethod(t, methods, "malware.quarantine", `{"id":"abc"}`); reasonOf(t, err) != reason {
			t.Errorf("err = %v, want the reason %q", err, reason)
		}
	}

	check.err = &os.PathError{Op: "open", Path: "/home/budi/a.php", Err: os.ErrNotExist}
	if _, err := callMethod(t, methods, "malware.quarantine", `{"id":"abc"}`); reasonOf(t, err) != reasonNotFound {
		t.Errorf("err = %v", err)
	}
}
