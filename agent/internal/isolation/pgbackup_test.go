//go:build integration && linux

package isolation

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestAPostgresDatabaseComesBackFromABackupAsItsRole backs up a PostgreSQL
// database as the panel does, in an account's own backup and in the
// server's, changes its data and restores it: the data comes back as it was,
// made by the account's role, so the app that logs in as it goes on writing,
// whether the database was still there or made again empty. A backup lies in
// the account's home, where the account can change it, so a dump in it that
// tries to run a program or to make its role a superuser must fail: it is
// loaded as the role, never as the postgres superuser.
func TestAPostgresDatabaseComesBackFromABackupAsItsRole(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("runs as root on a RAYXO server")
	}

	site := createAccount(t, "pg"+randomHex(t, 3), newestPHP(t))
	app := pgApp{
		account:  site,
		database: site.Username + "_shop",
		role:     site.Username + "_web",
		password: "Pg" + randomHex(t, 12),
	}

	mustCallAgent(t, "pg.create_database", map[string]any{"username": site.Username, "database": app.database})
	app.applyRole(t)
	app.sql(t, "CREATE TABLE notes (id serial PRIMARY KEY, body text NOT NULL); INSERT INTO notes (body) VALUES ('first'), ('second');")

	if !t.Run("an account's own backup, restored over the database", func(t *testing.T) {
		name := site.Username + "-pg.tar.gz"
		mustCallAgent(t, "backup.create", app.backupParams(name))

		app.sql(t, "DELETE FROM notes WHERE body = 'first'; INSERT INTO notes (body) VALUES ('after the backup');")
		app.restored(t, mustCallAgent(t, "backup.restore", app.restoreParams(name)))

		app.holds(t, "first,second", "third", 3)
	}) {
		t.Fatal("the checks below build on this restore")
	}

	t.Run("the server's backup, restored into the database made again", func(t *testing.T) {
		name := site.Username + "-2026-12-17-000000.tar.gz"
		mustCallAgent(t, "backup.server_create", app.backupParams(name))

		t.Cleanup(func() {
			if _, err := callAgent("backup.server_delete", map[string]any{"names": []string{name}}); err != nil {
				t.Errorf("delete the server backup %s: %v", name, err)
			}
		})

		// As the panel brings back a database deleted since: made again
		// empty, then given its role, which owns it.
		mustCallAgent(t, "pg.delete_database", map[string]any{"username": site.Username, "database": app.database})
		mustCallAgent(t, "pg.create_database", map[string]any{"username": site.Username, "database": app.database})
		app.applyRole(t)
		app.restored(t, mustCallAgent(t, "backup.server_restore", app.restoreParams(name)))

		app.holds(t, "first,second,third", "fourth", 4)
	})

	t.Run("a dump the account changed runs as its role, not the superuser", func(t *testing.T) {
		marker := "/tmp/rayxo-pg-" + randomHex(t, 6)
		t.Cleanup(func() { _ = os.Remove(marker) })

		for i, hostile := range []string{
			"COPY (SELECT 1) TO PROGRAM 'touch " + marker + "';\n",
			"ALTER ROLE " + app.role + " SUPERUSER;\n",
		} {
			name := site.Username + "-hostile-" + strconv.Itoa(i) + ".tar.gz"
			app.plantBackup(t, name, hostile)

			_, err := callAgentWithin(5*time.Minute, "backup.restore", app.restoreParams(name))
			if err == nil {
				t.Fatalf("the restore ran %q without an error", strings.TrimSpace(hostile))
			}

			if !strings.Contains(err.Error(), "PostgreSQL database "+app.database) {
				t.Errorf("the failed restore does not say which database failed: %v", err)
			}
		}

		if _, err := os.Lstat(marker); !os.IsNotExist(err) {
			t.Errorf("the dump ran a program: %s exists (%v)", marker, err)
		}

		if super := asPostgres(t, "SELECT rolsuper FROM pg_roles WHERE rolname = '"+app.role+"';"); super != "f" {
			t.Errorf("the dump made %s a superuser (rolsuper = %q)", app.role, super)
		}

		// The data the failed restores did not reach is still there.
		app.holds(t, "first,second,third,fourth", "fifth", 5)
	})
}

// pgApp is a PostgreSQL database of an account and the role the account's
// app logs in to it as.
type pgApp struct {
	account  account
	database string
	role     string
	password string
}

// applyRole gives the role the database, as the panel does: it owns it.
func (a pgApp) applyRole(t *testing.T) {
	t.Helper()

	mustCallAgent(t, "pg.apply_user", map[string]any{
		"username":  a.account.Username,
		"user":      a.role,
		"password":  a.password,
		"databases": []string{a.database},
	})
}

// sql runs statements as the app does: as its role, over the loopback with
// its password. It returns what they printed, rows only.
func (a pgApp) sql(t *testing.T, statements string) string {
	t.Helper()

	cmd := exec.Command("psql", "--no-psqlrc", "--set=ON_ERROR_STOP=1", "--quiet", "--no-align", "--tuples-only",
		"--host=127.0.0.1", "--username="+a.role, "--dbname="+a.database, "--command="+statements)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C.UTF-8", "PGPASSWORD=" + a.password, "PGCONNECT_TIMEOUT=10"}

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("psql as %s: %v\n%s", a.role, err, out)
	}

	return strings.TrimSpace(string(out))
}

// holds checks that the notes are those listed, in a table the role made,
// and that the app goes on writing: the note next gets the id given.
func (a pgApp) holds(t *testing.T, notes, next string, id int) {
	t.Helper()

	if got := a.sql(t, "SELECT string_agg(body, ',' ORDER BY id) FROM notes;"); got != notes {
		t.Errorf("the notes are %q, want %q", got, notes)
	}

	if owner := a.sql(t, "SELECT tableowner FROM pg_tables WHERE schemaname = 'public' AND tablename = 'notes';"); owner != a.role {
		t.Errorf("the table belongs to %q, want the role %s", owner, a.role)
	}

	if got := a.sql(t, "INSERT INTO notes (body) VALUES ('"+next+"') RETURNING id;"); got != strconv.Itoa(id) {
		t.Errorf("a new note got id %q, want %d", got, id)
	}
}

// backupParams are those of a backup of the database alone, as the panel
// asks for one.
func (a pgApp) backupParams(name string) map[string]any {
	return map[string]any{
		"username":           a.account.Username,
		"name":               name,
		"files":              false,
		"email":              false,
		"databases":          []string{},
		"postgres_databases": []string{a.database},
		"manifest":           map[string]any{"format": 1, "username": a.account.Username, "postgres_databases": []string{a.database}},
		"settings":           map[string]any{"format": 1},
	}
}

// restoreParams are those of a restore of the database alone, loaded as its
// role.
func (a pgApp) restoreParams(name string) map[string]any {
	return map[string]any{
		"username":           a.account.Username,
		"name":               name,
		"files":              false,
		"email":              false,
		"databases":          []string{},
		"postgres_databases": []string{a.database},
		"postgres_owners":    []map[string]string{{"name": a.role, "password": a.password}},
	}
}

// restored checks that a restore says it loaded the database.
func (a pgApp) restored(t *testing.T, result json.RawMessage) {
	t.Helper()

	var restored struct {
		PostgresDatabases []string `json:"postgres_databases"`
	}

	if err := json.Unmarshal(result, &restored); err != nil {
		t.Fatalf("the restore answered %s: %v", result, err)
	}

	if !slices.Equal(restored.PostgresDatabases, []string{a.database}) {
		t.Errorf("the restore loaded the PostgreSQL databases %v, want [%s]", restored.PostgresDatabases, a.database)
	}
}

// plantBackup puts a backup of the database whose dump is sql in the
// account's ~/backups, as the account could.
func (a pgApp) plantBackup(t *testing.T, name, sql string) {
	t.Helper()

	var archive bytes.Buffer

	zipped := gzip.NewWriter(&archive)
	tarred := tar.NewWriter(zipped)

	for _, dir := range []string{".rayxo-backup/", ".rayxo-backup/postgres/"} {
		if err := tarred.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: dir, Mode: 0o755, Uid: a.account.UID, Gid: a.account.GID}); err != nil {
			t.Fatal(err)
		}
	}

	for path, content := range map[string]string{
		".rayxo-backup/manifest.json":                   `{"format":1,"username":"` + a.account.Username + `"}`,
		".rayxo-backup/settings.json":                   `{"format":1}`,
		".rayxo-backup/postgres/" + a.database + ".sql": sql,
	} {
		header := &tar.Header{Typeflag: tar.TypeReg, Name: path, Mode: 0o644, Size: int64(len(content)), Uid: a.account.UID, Gid: a.account.GID}
		if err := tarred.WriteHeader(header); err != nil {
			t.Fatal(err)
		}

		if _, err := tarred.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := tarred.Close(); err != nil {
		t.Fatal(err)
	}

	if err := zipped.Close(); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(a.account.Home, "backups")
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		mkdirAs(t, a.account, dir)
	}

	writeAs(t, a.account, filepath.Join(dir, name), archive.String())
}

// asPostgres runs a query as the postgres superuser and returns its rows.
func asPostgres(t *testing.T, query string) string {
	t.Helper()

	cmd := exec.Command("runuser", "-u", "postgres", "--", "psql", "--no-psqlrc", "--no-align", "--tuples-only", "--command="+query)
	cmd.Dir = "/"

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("psql as postgres: %v\n%s", err, out)
	}

	return strings.TrimSpace(string(out))
}

// mustCallAgent calls the agent, with time for a backup or a restore, and
// fails the test when it refuses.
func mustCallAgent(t *testing.T, method string, params any) json.RawMessage {
	t.Helper()

	result, err := callAgentWithin(5*time.Minute, method, params)
	if err != nil {
		t.Fatal(err)
	}

	return result
}
