package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"time"

	"rayxo/agent/internal/database"
	"rayxo/agent/internal/files"
	"rayxo/agent/internal/postgres"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/validate"
	"rayxo/agent/internal/webserver"
)

const (
	// backupTimeout bounds one backup or restore of a large account.
	backupTimeout = 6 * time.Hour
	// backupDir is the folder of the home backups are kept in.
	backupDir = "backups"
	// restoreDir is where a restore unpacks the dumps of databases.
	restoreDir = ".rayxo-restore"
	// maxBackupJSON bounds the manifest and the settings the panel sends.
	maxBackupJSON = 8 << 20
	// mailDir is the folder of the home that holds the account's mail.
	mailDir = "imap"
)

// backupSkip are the folders of a home the files of a backup leave out:
// the backups themselves, the trash, temporary files, the mail (an item of
// its own) and the backup's working folders.
var backupSkip = []string{backupDir, ".trash", "tmp", mailDir, files.BackupFolder, restoreDir}

var backupNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,150}\.tar\.gz$`)

// backupCreateParams are the params of backup.create: which parts of the
// account a backup holds, and what the panel adds about it. Databases are
// MariaDB's, PostgresDatabases PostgreSQL's.
type backupCreateParams struct {
	Username          string          `json:"username"`
	Name              string          `json:"name"`
	Files             bool            `json:"files"`
	Email             bool            `json:"email"`
	Databases         []string        `json:"databases"`
	PostgresDatabases []string        `json:"postgres_databases"`
	Manifest          json.RawMessage `json:"manifest"`
	Settings          json.RawMessage `json:"settings"`
}

func (p backupCreateParams) account() string { return p.Username }

func (p backupCreateParams) validate() error {
	errs := []error{
		validate.Username(p.Username), validateBackupName(p.Name),
		validateBackupDatabases(p.Username, p.Databases), validateBackupPostgres(p.Username, p.PostgresDatabases),
	}

	for name, value := range map[string]json.RawMessage{"manifest": p.Manifest, "settings": p.Settings} {
		if len(value) > maxBackupJSON || !json.Valid(value) || !bytes.HasPrefix(bytes.TrimSpace(value), []byte("{")) {
			errs = append(errs, fmt.Errorf("%s must be a JSON object of at most %d bytes", name, maxBackupJSON))
		}
	}

	return errors.Join(errs...)
}

// backupInspectParams name a backup of the account.
type backupInspectParams struct {
	Username string `json:"username"`
	Name     string `json:"name"`
}

func (p backupInspectParams) account() string { return p.Username }

func (p backupInspectParams) validate() error {
	return errors.Join(validate.Username(p.Username), validateBackupName(p.Name))
}

// backupRestoreParams are the params of backup.restore: which parts of a
// backup go back into the account. The databases must exist.
// DefaultPages are the account's websites: when the files come back, a
// website they bring their own index.php or index.htm to, but no
// index.html, loses the default page the agent wrote into its folder.
// PostgresOwners are the account's roles that own the PostgreSQL
// databases, with their passwords: each dump is loaded as the role that
// owns its database, as pg.import does, never as the superuser.
type backupRestoreParams struct {
	Username          string              `json:"username"`
	Name              string              `json:"name"`
	Files             bool                `json:"files"`
	Email             bool                `json:"email"`
	Databases         []string            `json:"databases"`
	PostgresDatabases []string            `json:"postgres_databases"`
	PostgresOwners    []pgOwnerParam      `json:"postgres_owners"`
	DefaultPages      []backupDefaultPage `json:"default_pages"`
}

func (p backupRestoreParams) account() string { return p.Username }

func (p backupRestoreParams) validate() error {
	errs := []error{
		validate.Username(p.Username), validateBackupName(p.Name),
		validateBackupDatabases(p.Username, p.Databases), validateBackupPostgres(p.Username, p.PostgresDatabases),
		validateDefaultPages(p.DefaultPages),
	}

	for _, owner := range p.PostgresOwners {
		errs = append(errs, postgres.ValidateName(p.Username, owner.Name, postgres.MaxUserName), postgres.ValidatePassword(owner.Password))
	}

	return errors.Join(errs...)
}

// postgresOwners maps each role of PostgresOwners to its password.
func (p backupRestoreParams) postgresOwners() map[string]string {
	owners := make(map[string]string, len(p.PostgresOwners))
	for _, owner := range p.PostgresOwners {
		owners[owner.Name] = owner.Password
	}

	return owners
}

// restoresDatabases is whether the restore loads any database dump.
func (p backupRestoreParams) restoresDatabases() bool {
	return len(p.Databases) > 0 || len(p.PostgresDatabases) > 0
}

// backupDefaultPage is a website of the account: its domain, and the
// folder it is served from, relative to the home.
type backupDefaultPage struct {
	Domain string `json:"domain"`
	Folder string `json:"folder"`
}

func validateDefaultPages(sites []backupDefaultPage) error {
	if len(sites) > files.MaxDefaultPages {
		return fmt.Errorf("default_pages may name at most %d websites", files.MaxDefaultPages)
	}

	errs := make([]error, 0, len(sites))

	for _, site := range sites {
		if site.Folder == "" {
			errs = append(errs, fmt.Errorf("the website %s needs its folder", site.Domain))
		}

		errs = append(errs, validate.Domain(site.Domain), webserver.CheckRoot(site.Folder))
	}

	return errors.Join(errs...)
}

// defaultPages returns the default page of each website, as the files
// helper compares it with the index.html in its folder.
func defaultPages(sites []backupDefaultPage) ([]files.DefaultPage, error) {
	pages := make([]files.DefaultPage, 0, len(sites))

	for _, site := range sites {
		page, err := webserver.DefaultPage(site.Domain)
		if err != nil {
			return nil, systemError(err)
		}

		pages = append(pages, files.DefaultPage{Folder: site.Folder, Page: string(page)})
	}

	return pages, nil
}

func validateBackupName(name string) error {
	if !backupNamePattern.MatchString(name) {
		return fmt.Errorf("backup name %q must be letters, digits, dots, dashes and underscores ending in .tar.gz", name)
	}

	return nil
}

func validateBackupDatabases(username string, names []string) error {
	errs := make([]error, 0, len(names))

	for _, name := range names {
		errs = append(errs, database.ValidateName(username, name, database.MaxDatabaseName))
	}

	if len(slices.Compact(slices.Sorted(slices.Values(names)))) != len(names) {
		errs = append(errs, errors.New("a database is named twice"))
	}

	return errors.Join(errs...)
}

func validateBackupPostgres(username string, names []string) error {
	errs := make([]error, 0, len(names))

	for _, name := range names {
		errs = append(errs, postgres.ValidateName(username, name, postgres.MaxDatabaseName))
	}

	if len(slices.Compact(slices.Sorted(slices.Values(names)))) != len(names) {
		errs = append(errs, errors.New("a PostgreSQL database is named twice"))
	}

	return errors.Join(errs...)
}

// mariadbDump and postgresDump are where a backup keeps the dump of a
// database, relative to the home or the archive. A MariaDB database and a
// PostgreSQL one may have the same name, so each has its own folder.
func mariadbDump(name string) string { return files.BackupFolder + "/databases/" + name + ".sql" }

func postgresDump(name string) string { return files.BackupFolder + "/postgres/" + name + ".sql" }

// backupActions implements the backup.* methods: an account's backups in
// its own ~/backups. The agent never touches the home itself: the files
// helper packs and unpacks as the account, dumps go back into MariaDB as
// the account's owner user (see database.Import) and into PostgreSQL as
// the role that owns the database (see postgres.Import).
type backupActions struct {
	accounts  accountActions
	helper    fileHelper
	databases databaseServer
	postgres  postgresServer
}

func backupMethods(system accountSystem, helper fileHelper, databases databaseServer, postgresdbs postgresServer) map[string]rpc.Method {
	actions := backupActions{accounts: accountActions{system: system}, helper: helper, databases: databases, postgres: postgresdbs}

	return map[string]rpc.Method{
		"backup.create":  {Handler: actions.create, LockKey: webLockKey[backupCreateParams], Timeout: backupTimeout},
		"backup.inspect": {Handler: actions.inspect},
		"backup.delete":  {Handler: actions.delete, LockKey: webLockKey[backupInspectParams]},
		"backup.restore": {Handler: actions.restore, LockKey: webLockKey[backupRestoreParams], Timeout: backupTimeout},
	}
}

// create implements backup.create: ~/backups/<name> becomes a tar.gz with
// the manifest and settings the panel sent and the dumps of the databases
// in .rayxo-backup/ (MariaDB's in databases/, PostgreSQL's in postgres/),
// then the files of the home and its mail as asked.
func (b backupActions) create(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[backupCreateParams](raw)
	if err != nil {
		return nil, err
	}

	account, err := b.account(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	defer b.remove(ctx, account, files.BackupFolder)

	b.remove(ctx, account, files.BackupFolder)

	folders := []string{backupDir, files.BackupFolder, files.BackupFolder + "/databases"}
	if len(params.PostgresDatabases) > 0 {
		folders = append(folders, files.BackupFolder+"/postgres")
	}

	for _, folder := range folders {
		if err := b.mkdir(ctx, account, folder); err != nil {
			return nil, fileError(err)
		}
	}

	if err := b.write(ctx, account, files.BackupManifest, bytes.NewReader(params.Manifest)); err != nil {
		return nil, fileError(err)
	}

	if err := b.write(ctx, account, files.BackupSettings, bytes.NewReader(params.Settings)); err != nil {
		return nil, fileError(err)
	}

	for _, name := range params.Databases {
		if err := b.dump(ctx, account, mariadbDump(name), func(out io.Writer) error {
			return databaseError(b.databases.Export(ctx, params.Username, name, out), "dump database "+name)
		}); err != nil {
			return nil, err
		}
	}

	for _, name := range params.PostgresDatabases {
		if err := b.dump(ctx, account, postgresDump(name), func(out io.Writer) error {
			return postgresError(b.postgres.Export(ctx, params.Username, name, out), "dump database "+name)
		}); err != nil {
			return nil, err
		}
	}

	var listing files.Listing
	if err := b.helper.Run(ctx, account, files.OpList, files.PathParams{Path: ""}, nil, &listing); err != nil {
		return nil, fileError(err)
	}

	paths := []string{files.BackupFolder}

	for _, entry := range listing.Entries {
		switch {
		case entry.Name == mailDir && params.Email:
			paths = append(paths, entry.Name)
		case params.Files && !slices.Contains(backupSkip, entry.Name):
			paths = append(paths, entry.Name)
		}
	}

	var packed json.RawMessage
	if err := b.helper.Run(ctx, account, files.OpBackupPack, files.BackupPackParams{Paths: paths, Destination: backupDir + "/" + params.Name}, nil, &packed); err != nil {
		return nil, fileError(err)
	}

	return packed, nil
}

// inspect implements backup.inspect: the manifest and the settings of a
// backup, which are at its start.
func (b backupActions) inspect(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[backupInspectParams](raw)
	if err != nil {
		return nil, err
	}

	account, err := b.account(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	var meta json.RawMessage
	if err := b.helper.Run(ctx, account, files.OpBackupMeta, files.PathParams{Path: backupDir + "/" + params.Name}, nil, &meta); err != nil {
		return nil, fileError(err)
	}

	return meta, nil
}

// delete implements backup.delete: the backup goes for good, not to the
// trash, so its space is free at once.
func (b backupActions) delete(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[backupInspectParams](raw)
	if err != nil {
		return nil, err
	}

	account, err := b.account(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	var result struct {
		Failed []struct {
			Message string `json:"message"`
		} `json:"failed"`
	}

	if err := b.helper.Run(ctx, account, files.OpRemove, files.PathsParams{Paths: []string{backupDir + "/" + params.Name}}, nil, &result); err != nil {
		return nil, fileError(err)
	}

	if len(result.Failed) > 0 {
		return nil, rpc.Errorf(rpc.CodeActionFailed, "%s", result.Failed[0].Message)
	}

	return struct{}{}, nil
}

// backupRestored is what a restore put back.
type backupRestored struct {
	Files             *files.ExtractResult `json:"files,omitempty"`
	Databases         []string             `json:"databases"`
	PostgresDatabases []string             `json:"postgres_databases,omitempty"`
}

// restore implements backup.restore: the files and the mail of the backup
// replace those of the home (files it does not hold stay), and the dumps
// of the databases are run in them. A website the files bring their own
// index to loses its default page (see files.BackupExtract).
func (b backupActions) restore(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[backupRestoreParams](raw)
	if err != nil {
		return nil, err
	}

	user, err := b.accounts.requireAccount(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	account := files.Account{UID: user.UID, GID: user.GID, Home: user.Home}
	archive := backupDir + "/" + params.Name
	restored := backupRestored{Databases: []string{}}

	if params.Files || params.Email {
		extract := files.BackupExtractParams{Archive: archive, Exclude: []string{files.BackupFolder, backupDir, restoreDir}}

		switch {
		case !params.Files:
			extract.Include = []string{mailDir}
		case !params.Email:
			extract.Exclude = append(extract.Exclude, mailDir)
		}

		if params.Files {
			if extract.DefaultPages, err = defaultPages(params.DefaultPages); err != nil {
				return nil, err
			}
		}

		var result files.ExtractResult
		if err := b.helper.Run(ctx, account, files.OpBackupExtract, extract, nil, &result); err != nil {
			return nil, fileError(err)
		}

		restored.Files = &result
	}

	if !params.restoresDatabases() {
		return restored, nil
	}

	defer b.remove(ctx, account, restoreDir)

	b.remove(ctx, account, restoreDir)

	var unpacked json.RawMessage
	if err := b.helper.Run(ctx, account, files.OpBackupExtract, files.BackupExtractParams{Archive: archive, Destination: restoreDir, Include: []string{files.BackupFolder}}, nil, &unpacked); err != nil {
		return nil, fileError(err)
	}

	if err := b.loadDumps(ctx, user.UID, user.GID, user.Home, params, &restored); err != nil {
		return nil, err
	}

	return restored, nil
}

// loadDumps runs the dumps a restore unpacked into ~/.rayxo-restore in
// their databases: MariaDB's as the account's owner user, PostgreSQL's as
// the role that owns each database. It stops at the first that fails.
func (b backupActions) loadDumps(ctx context.Context, uid, gid int, home string, params backupRestoreParams, restored *backupRestored) error {
	unpacked := home + "/" + restoreDir + "/"
	as := database.Identity{UID: uid, GID: gid, Home: home}

	for _, name := range params.Databases {
		err := b.databases.Import(ctx, as, params.Username, name, unpacked+mariadbDump(name))

		var failed *database.ImportError

		switch {
		case errors.As(err, &failed):
			return rpc.Errorf(rpc.CodeActionFailed, "database %s: %s", name, failed.Message)
		case err != nil:
			return databaseError(err, "restore database "+name)
		}

		restored.Databases = append(restored.Databases, name)
	}

	owners := params.postgresOwners()
	pgAs := postgres.Identity{UID: uid, GID: gid, Home: home}

	for _, name := range params.PostgresDatabases {
		err := b.postgres.Import(ctx, pgAs, params.Username, name, unpacked+postgresDump(name), owners)

		var failed *postgres.ImportError

		switch {
		case errors.As(err, &failed):
			return rpc.Errorf(rpc.CodeActionFailed, "PostgreSQL database %s: %s", name, failed.Message)
		case err != nil:
			return postgresError(err, "restore database "+name)
		}

		restored.PostgresDatabases = append(restored.PostgresDatabases, name)
	}

	return nil
}

// account returns the home a call acts in.
func (b backupActions) account(ctx context.Context, name string) (files.Account, error) {
	user, err := b.accounts.requireAccount(ctx, name)
	if err != nil {
		return files.Account{}, err
	}

	return files.Account{UID: user.UID, GID: user.GID, Home: user.Home}, nil
}

// dump writes what export writes, the dump of a database, to path in the
// working folder, as the account. export returns errors panel users can
// read.
func (b backupActions) dump(ctx context.Context, account files.Account, path string, export func(io.Writer) error) error {
	reader, writer, err := os.Pipe()
	if err != nil {
		return systemError(err)
	}

	exported := make(chan error, 1)

	go func() {
		err := export(writer)
		if closeErr := writer.Close(); err == nil && closeErr != nil {
			err = systemError(closeErr)
		}

		exported <- err
	}()

	written := b.helper.Run(ctx, account, files.OpUpload, files.UploadParams{Path: path, Overwrite: true}, reader, nil)
	_ = reader.Close()

	if err := <-exported; err != nil {
		return err
	}

	if written != nil {
		return fileError(written)
	}

	return nil
}

// write writes content to path in the home, as the account.
func (b backupActions) write(ctx context.Context, account files.Account, path string, content io.Reader) error {
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}

	copied := make(chan error, 1)

	go func() {
		_, err := io.Copy(writer, content)
		copied <- errors.Join(err, writer.Close())
	}()

	err = b.helper.Run(ctx, account, files.OpUpload, files.UploadParams{Path: path, Overwrite: true}, reader, nil)
	_ = reader.Close()

	return errors.Join(err, <-copied)
}

// mkdir makes folder in the home unless it exists.
func (b backupActions) mkdir(ctx context.Context, account files.Account, folder string) error {
	err := b.helper.Run(ctx, account, files.OpMkdir, files.PathParams{Path: folder}, nil, nil)

	var failure *files.Error
	if errors.As(err, &failure) && failure.Reason == files.ReasonExists {
		return nil
	}

	return err
}

// remove deletes a working folder for good; a failure is only logged.
func (b backupActions) remove(ctx context.Context, account files.Account, folder string) {
	var result json.RawMessage
	if err := b.helper.Run(context.WithoutCancel(ctx), account, files.OpRemove, files.PathsParams{Paths: []string{folder}}, nil, &result); err != nil {
		slog.Warn("could not remove a backup working folder", "home", account.Home, "folder", folder, "error", err)
	}
}
