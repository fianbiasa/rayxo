package journal

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

const cursor = "s=3f1ae8097b134f4f8a2ca250673528ea;i=abc;b=97a9f4284b61483d80b52bcfff5b956a;m=e639f131;t=662cf309ceb4e;x=52b7f60a1"

func reader(t *testing.T, output string, args *[]string) Reader {
	t.Helper()

	return Reader{Run: func(_ context.Context, _ []byte, program string, given ...string) ([]byte, error) {
		if program != "/usr/bin/journalctl" {
			t.Errorf("ran %s", program)
		}

		*args = given

		return []byte(output), nil
	}}
}

func TestAReadStartsAfterTheCursorAndReturnsTheNextOne(t *testing.T) {
	next := strings.Replace(cursor, "i=abc", "i=abf", 1)
	output := `{"__CURSOR":"` + strings.Replace(cursor, "i=abc", "i=abd", 1) + `","__REALTIME_TIMESTAMP":"1797491873606478","SYSLOG_IDENTIFIER":"postfix/qmgr","MESSAGE":"AB12CD34: removed"}
{"__CURSOR":"` + strings.Replace(cursor, "i=abc", "i=abe", 1) + `","__REALTIME_TIMESTAMP":"1797491873606479","SYSLOG_IDENTIFIER":"dovecot","MESSAGE":[1,2,255]}
{"__CURSOR":"` + next + `","__REALTIME_TIMESTAMP":"1797491873606480","SYSLOG_IDENTIFIER":"dovecot","MESSAGE":null}
`

	var args []string

	page, err := reader(t, output, &args).Read(context.Background(), Query{
		Matches: [][]string{{"_SYSTEMD_UNIT=a.service", "_UID=0"}, {"_SYSTEMD_UNIT=b.service"}},
		After:   cursor,
		Lines:   4,
	})
	if err != nil {
		t.Fatal(err)
	}

	if page.Cursor != next || !page.Complete {
		t.Errorf("cursor %q, complete %v", page.Cursor, page.Complete)
	}

	want := Entry{Time: time.UnixMicro(1797491873606478), Identifier: "postfix/qmgr", Message: "AB12CD34: removed"}
	if len(page.Entries) != 1 || page.Entries[0] != want {
		t.Errorf("entries %+v", page.Entries)
	}

	if !slices.Contains(args, "--after-cursor="+cursor) || !slices.Contains(args, "--lines=+4") {
		t.Errorf("args %q", args)
	}

	if tail := args[len(args)-4:]; !slices.Equal(tail, []string{"_SYSTEMD_UNIT=a.service", "_UID=0", "+", "_SYSTEMD_UNIT=b.service"}) {
		t.Errorf("matches %q", tail)
	}
}

func TestAFirstReadStartsAtATimeAndAFullOneIsNotComplete(t *testing.T) {
	var args []string

	output := `{"__CURSOR":"` + cursor + `","__REALTIME_TIMESTAMP":"1797491873606478","SYSLOG_IDENTIFIER":"x","MESSAGE":"y"}`

	page, err := reader(t, output, &args).Read(context.Background(), Query{Matches: [][]string{{"_UID=0"}}, Since: time.Unix(1797490000, 0), Lines: 1})
	if err != nil {
		t.Fatal(err)
	}

	if page.Complete || !slices.Contains(args, "--since=@1797490000") {
		t.Errorf("complete %v, args %q", page.Complete, args)
	}
}

func TestNothingNewKeepsTheCursor(t *testing.T) {
	var args []string

	page, err := reader(t, "", &args).Read(context.Background(), Query{Matches: [][]string{{"_UID=0"}}, After: cursor, Lines: 10})
	if err != nil {
		t.Fatal(err)
	}

	if page.Cursor != cursor || !page.Complete || len(page.Entries) != 0 {
		t.Errorf("page %+v", page)
	}
}

func TestOnlyCursorsOfTheJournalAreAccepted(t *testing.T) {
	for _, bad := range []string{"x", cursor + "\n", cursor + " --file=/etc/shadow", "s=1;i=2"} {
		if ValidateCursor(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}

	if ValidateCursor("") != nil || ValidateCursor(cursor) != nil {
		t.Error("a real cursor was refused")
	}
}
