package socketdir

import "testing"

// That Nginx follows no link of an account there is tested on a real server
// (agent/internal/isolation and installer/tests/vm/workers.sh).
func TestPrepareMakesADirectoryOfRootThatTheAccountMayWriteIn(t *testing.T) {
	want := `ExecStartPre=+/usr/bin/install -d -m 0755 -o root -g root /run/apps
ExecStartPre=+/usr/bin/install -d -m 3772 -o root -g rayxo-nginx /run/apps/budi
ExecStartPre=+/usr/bin/setfacl -m u:budi:rwx,g::x,m::rwx /run/apps/budi`

	if got := Prepare("/run/apps", "/run/apps/budi", "budi", "rayxo-nginx"); got != want {
		t.Errorf("Prepare returned\n%s\nwant\n%s", got, want)
	}
}
