package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"rayxo/agent/internal/apps"
	"rayxo/agent/internal/files"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/validate"
)

// appInstaller is what the app.* actions need; *apps.Manager implements it.
type appInstaller interface {
	Install(ctx context.Context, account apps.Account, opts apps.InstallOptions) (apps.Installed, error)
	Delete(ctx context.Context, account apps.Account, folder string) error
}

// appFolderParams name an app: the account, and its folder relative to the
// home (domains/<domain>/<name>).
type appFolderParams struct {
	Username string `json:"username"`
	Folder   string `json:"folder"`
}

func (p appFolderParams) account() string { return p.Username }

func (p appFolderParams) validate() error {
	if err := validate.Username(p.Username); err != nil {
		return err
	}

	if !apps.ValidFolder(p.Folder, validate.Domain) {
		return fmt.Errorf("folder %q must be a folder of a domain's folder, domains/<domain>/<name>, other than public_html", p.Folder)
	}

	return nil
}

// appInstallParams are the params of app.install: the app's folder, its
// recipe and PHP version, the address it answers on, and the MySQL
// database it uses, if any (all three or none).
type appInstallParams struct {
	appFolderParams
	Recipe           string `json:"recipe"`
	PHPVersion       string `json:"php_version"`
	URL              string `json:"url"`
	Database         string `json:"database"`
	DatabaseUser     string `json:"database_user"`
	DatabasePassword string `json:"database_password"`
}

func (p appInstallParams) validate() error {
	if err := p.appFolderParams.validate(); err != nil {
		return err
	}

	if !apps.ValidRecipe(p.Recipe) {
		return fmt.Errorf("recipe %q is not offered", p.Recipe)
	}

	if err := validate.PHPVersion(p.PHPVersion); err != nil {
		return err
	}

	if !apps.RunsOn(p.Recipe, p.PHPVersion) {
		return fmt.Errorf("%s does not run on PHP %s", p.Recipe, p.PHPVersion)
	}

	if err := validateSiteURL(p.URL); err != nil {
		return err
	}

	if p.Database == "" && p.DatabaseUser == "" && p.DatabasePassword == "" {
		return nil
	}

	return validateSiteDatabase(p.Username, p.Database, p.DatabaseUser, p.DatabasePassword)
}

// appActions implements the app.* methods.
type appActions struct {
	accounts  accountActions
	installer appInstaller
}

// appMethods returns the app.* methods by name. Each locks the account.
func appMethods(system accountSystem, installer appInstaller) map[string]rpc.Method {
	actions := appActions{accounts: accountActions{system: system}, installer: installer}

	return map[string]rpc.Method{
		// Composer downloads the app and its packages.
		"app.install": {Handler: actions.install, LockKey: webLockKey[appInstallParams], Timeout: 30 * time.Minute},
		"app.delete":  {Handler: actions.remove, LockKey: webLockKey[appFolderParams]},
	}
}

func (a appActions) account(ctx context.Context, name string) (apps.Account, error) {
	user, err := a.accounts.requireAccount(ctx, name)
	if err != nil {
		return apps.Account{}, err
	}

	return apps.Account{User: user.Name, UID: user.UID, GID: user.GID, Home: user.Home}, nil
}

// install implements app.install: make the app in its folder from its
// recipe and report its version.
func (a appActions) install(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[appInstallParams](raw)
	if err != nil {
		return nil, err
	}

	account, err := a.account(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	installed, err := a.installer.Install(ctx, account, apps.InstallOptions{
		Recipe:           params.Recipe,
		Folder:           params.Folder,
		PHPVersion:       params.PHPVersion,
		URL:              params.URL,
		Database:         params.Database,
		DatabaseUser:     params.DatabaseUser,
		DatabasePassword: params.DatabasePassword,
	})
	if err != nil {
		return nil, appError(err, "install an app for "+params.Username)
	}

	return installed, nil
}

// remove implements app.delete: remove the app's folder with all it holds.
func (a appActions) remove(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decodeWebParams[appFolderParams](raw)
	if err != nil {
		return nil, err
	}

	account, err := a.account(ctx, params.Username)
	if err != nil {
		return nil, err
	}

	if err := a.installer.Delete(ctx, account, params.Folder); err != nil {
		return nil, appError(err, "remove an app of "+params.Username)
	}

	return struct{}{}, nil
}

// appError passes on what the account may read (a message about its own
// app, a files error about its own home) and logs anything else, which the
// panel reports without system details.
func appError(err error, what string) error {
	var app *apps.Error
	if errors.As(err, &app) {
		return rpc.Errorf(rpc.CodeActionFailed, "%s", app.Message)
	}

	var failure *files.Error
	if errors.As(err, &failure) {
		return fileError(err)
	}

	var rpcErr *rpc.Error
	if errors.As(err, &rpcErr) {
		return rpcErr
	}

	slog.Error("app action failed", "task", what, "error", err)

	return rpc.Errorf(rpc.CodeActionFailed, "could not %s; the agent log has the details", what)
}
