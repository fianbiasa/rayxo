// Package actions registers every method the agent exposes. Each method
// validates its own params; nothing here runs arbitrary commands.
package actions

import (
	"context"
	"encoding/json"

	"rayxo/agent/internal/accountcmd"
	"rayxo/agent/internal/apps"
	"rayxo/agent/internal/bandwidth"
	"rayxo/agent/internal/bfm"
	"rayxo/agent/internal/cgroup"
	"rayxo/agent/internal/clamav"
	"rayxo/agent/internal/clock"
	"rayxo/agent/internal/database"
	"rayxo/agent/internal/dns"
	"rayxo/agent/internal/files"
	"rayxo/agent/internal/firewall"
	"rayxo/agent/internal/gitdeploy"
	"rayxo/agent/internal/infopage"
	"rayxo/agent/internal/ioncube"
	"rayxo/agent/internal/jail"
	"rayxo/agent/internal/mail"
	"rayxo/agent/internal/mailqueue"
	"rayxo/agent/internal/mailtrace"
	"rayxo/agent/internal/nodeapp"
	"rayxo/agent/internal/panelport"
	"rayxo/agent/internal/postgres"
	"rayxo/agent/internal/procmon"
	"rayxo/agent/internal/pyapp"
	"rayxo/agent/internal/quota"
	"rayxo/agent/internal/reconfigure"
	"rayxo/agent/internal/redis"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/runner"
	"rayxo/agent/internal/security"
	"rayxo/agent/internal/services"
	"rayxo/agent/internal/sitelogs"
	"rayxo/agent/internal/software"
	"rayxo/agent/internal/sysfiles"
	"rayxo/agent/internal/sysinfo"
	"rayxo/agent/internal/sysuser"
	"rayxo/agent/internal/updater"
	"rayxo/agent/internal/version"
	"rayxo/agent/internal/waf"
	"rayxo/agent/internal/webserver"
	"rayxo/agent/internal/wordpress"
	"rayxo/agent/internal/worker"
)

// Config is the agent's setup that methods need.
type Config struct {
	Files FilesConfig
	// Backups is where the backups the panel makes of accounts are kept.
	Backups BackupsConfig
	// Services also runs the watchdog; nil makes one for real systemd.
	Services *services.Manager
	// Reconfigure runs setup.sh again, and PanelPort tries panel ports;
	// rayxod also watches them. nil makes them for the real server.
	Reconfigure *reconfigure.Manager
	PanelPort   *panelport.Manager
	// Firewall manages the nftables firewall; rayxod also watches its trial.
	// nil makes one for the real server.
	Firewall *firewall.Manager
	// Jails holds the SSH jails; web terminals start in them, so rayxod uses
	// the same manager for both. nil makes one for the real server.
	Jails *jail.Manager
	// InfoPage is the page at the host name of a DNS server; rayxod also keeps
	// it current. nil makes one for the real server.
	InfoPage *infopage.Manager
	// Terminals hands out the tickets of web terminals; nil when this server
	// cannot serve them.
	Terminals terminalServer
}

// Register adds all agent methods to registry.
func Register(registry *rpc.Registry, config Config) {
	registry.Register("agent.ping", rpc.Method{Handler: ping})
	registry.Register("system.info", rpc.Method{Handler: systemInfo})

	web := webserver.New(webserver.DefaultConfig())
	quotas := quota.New(quota.DefaultConfig())
	databases := database.New(database.DefaultConfig())
	postgresdbs := postgres.New(postgres.DefaultConfig())
	jails := config.Jails
	if jails == nil {
		jails = jail.New(jail.DefaultConfig())
	}

	limits := cgroup.New(cgroup.Config{UnitDir: "/etc/systemd/system", Root: "/sys/fs/cgroup", Run: runner.Run})
	nodeapps := nodeapp.New(nodeapp.DefaultConfig())
	pyapps := pyapp.New(pyapp.DefaultConfig())
	caches := redis.New(redis.DefaultConfig())
	workers := worker.New(worker.DefaultConfig())

	for name, method := range accountMethods(sysuser.System{}, web, nodeapps, pyapps, workers, caches, quotas, databases, postgresdbs, jails, limits) {
		registry.Register(name, method)
	}

	for name, method := range resourceMethods(sysuser.System{}, limits) {
		registry.Register(name, method)
	}

	for name, method := range webMethods(sysuser.System{}, web) {
		registry.Register(name, method)
	}

	changer := config.Reconfigure
	if changer == nil {
		changer = reconfigure.New(reconfigure.DefaultConfig())
	}

	ports := config.PanelPort
	if ports == nil {
		ports = panelport.New(panelport.DefaultConfig())
	}

	updates := updater.New(updater.DefaultConfig())
	packages := software.New(software.DefaultConfig())
	tools := security.NewJobs()
	changes := &serverChanges{background: []backgroundWork{
		{"an update of the panel", updates.Running},
		{"setup.sh", changer.Running},
		{"a change of the server's software", packages.Running},
		{"the installation of a security tool", tools.Running},
	}}

	for name, method := range changes.guard(
		systemMethods(web, clock.New(clock.DefaultConfig()), changer, ports, updates),
		"system.update", "system.change_hostname", "panel.port_confirm",
	) {
		registry.Register(name, method)
	}

	for name, method := range changes.guard(softwareMethods(packages), "software.start") {
		registry.Register(name, method)
	}

	for name, method := range changes.guard(securityJobMethods(tools), "security.start") {
		registry.Register(name, method)
	}

	for name, method := range changes.guard(ionCubeMethods(ioncube.NewSystem(), web.PHPVersions), "php.ioncube") {
		registry.Register(name, method)
	}

	for name, method := range ftpMethods(sysuser.System{}, sysuser.System{}) {
		registry.Register(name, method)
	}

	for name, method := range cronMethods(sysuser.System{}) {
		registry.Register(name, method)
	}

	names := dns.New(dns.DefaultConfig())

	page := config.InfoPage
	if page == nil {
		page = infopage.New(infopage.DefaultConfig(names.Answers))
	}

	for name, method := range dnsMethods(names, page) {
		registry.Register(name, method)
	}

	for name, method := range usageMethods(bandwidth.New(bandwidth.DefaultConfig())) {
		registry.Register(name, method)
	}

	helper := files.Runner{Executable: config.Files.Executable}
	transfers := files.Transfers{Dir: config.Files.TransferDir, PanelUID: config.Files.PanelUID}

	mailConfig := mail.DefaultConfig()
	mailConfig.Remove = mail.RemoveWith(helper)
	mailConfig.Write = mail.WriteWith(helper)

	for name, method := range mailMethods(sysuser.System{}, mail.New(mailConfig), web) {
		registry.Register(name, method)
	}

	for name, method := range mailQueueMethods(mailqueue.New(mailqueue.DefaultConfig())) {
		registry.Register(name, method)
	}

	for name, method := range mailTraceMethods(mailtrace.New(mailtrace.Config{Rewriter: srsRewriter(web)})) {
		registry.Register(name, method)
	}

	for name, method := range fileMethods(sysuser.System{}, helper, transfers) {
		registry.Register(name, method)
	}

	for name, method := range databaseMethods(sysuser.System{}, databases, transfers, helper) {
		registry.Register(name, method)
	}

	for name, method := range redisMethods(sysuser.System{}, caches) {
		registry.Register(name, method)
	}

	for name, method := range nodeappMethods(sysuser.System{}, nodeapps) {
		registry.Register(name, method)
	}

	for name, method := range pyappMethods(sysuser.System{}, pyapps) {
		registry.Register(name, method)
	}

	for name, method := range workerMethods(sysuser.System{}, workers) {
		registry.Register(name, method)
	}

	// WP-CLI runs as the account, in its slice; the files of a site are
	// handled by the files helper, as the account too, and a staging copy's
	// database is loaded as the account's owner user.
	sites := wordpress.New(wordpress.Config{
		Commands:  accountcmd.New(accountcmd.DefaultConfig()),
		Files:     helper,
		Databases: databases,
	})

	for name, method := range wordpressMethods(sysuser.System{}, sites) {
		registry.Register(name, method)
	}

	// Apps from recipes (Laravel) are made with Composer, as the account.
	installer := apps.New(apps.Config{
		Commands: accountcmd.New(accountcmd.DefaultConfig()),
		Files:    helper,
	})

	for name, method := range appMethods(sysuser.System{}, installer) {
		registry.Register(name, method)
	}

	// Git deploys run git, ssh-keygen and the post-deploy command as the
	// account, in its slice; its folders are looked at and made through the
	// files helper, as the account too.
	deploys := gitdeploy.New(gitdeploy.Config{
		Commands: accountcmd.New(accountcmd.DefaultConfig()),
		Files:    helper,
	})

	for name, method := range gitMethods(sysuser.System{}, deploys) {
		registry.Register(name, method)
	}

	for name, method := range postgresMethods(sysuser.System{}, postgresdbs, transfers, helper) {
		registry.Register(name, method)
	}

	for name, method := range backupMethods(sysuser.System{}, helper, databases, postgresdbs) {
		registry.Register(name, method)
	}

	for name, method := range serverBackupMethods(sysuser.System{}, helper, databases, postgresdbs, transfers, config.Backups) {
		registry.Register(name, method)
	}

	for name, method := range systemBackupMethods(config.Backups, databases, transfers) {
		registry.Register(name, method)
	}

	for name, method := range remoteMethods(newRemoteStore(), config.Backups) {
		registry.Register(name, method)
	}

	for name, method := range sshMethods(sysuser.System{}, jails, helper) {
		registry.Register(name, method)
	}

	for name, method := range terminalMethods(config.Terminals) {
		registry.Register(name, method)
	}

	for name, method := range logMethods(sysuser.System{}, sitelogs.New(sitelogs.DefaultConfig()), transfers) {
		registry.Register(name, method)
	}

	files := sysfiles.DefaultConfig()
	files.PHPVersions = web.PHPVersions
	files.Run = runner.Run
	// Share the web server's lock so editing a custom Nginx or Apache file and
	// applying a website never test or reload the server at the same moment.
	files.Lock = web.ConfigLock()

	for name, method := range configFileMethods(sysfiles.New(files)) {
		registry.Register(name, method)
	}

	for name, method := range loginMethods(web) {
		registry.Register(name, method)
	}

	for name, method := range networkMethods(defaultServerAddresses()) {
		registry.Register(name, method)
	}

	for name, method := range processMethods(sysuser.System{}, procmon.New(procmon.DefaultConfig())) {
		registry.Register(name, method)
	}

	manager := config.Services
	if manager == nil {
		manager = services.New(services.DefaultConfig())
	}

	for name, method := range serviceMethods(manager) {
		registry.Register(name, method)
	}

	blocklist := security.NewCrowdSec()

	for _, methods := range []map[string]rpc.Method{
		bruteForceMethods(bfm.New(bfm.DefaultConfig()), blocklist),
		crowdsecMethods(blocklist),
		lynisMethods(security.NewLynis()),
		malwareMethods(newMalwareCheck()),
	} {
		for name, method := range methods {
			registry.Register(name, method)
		}
	}

	fw := config.Firewall
	if fw == nil {
		fw = firewall.New(firewall.DefaultConfig())
	}

	for name, method := range firewallMethods(fw) {
		registry.Register(name, method)
	}

	for name, method := range clamavMethods(clamav.New(clamav.DefaultConfig())) {
		registry.Register(name, method)
	}

	for name, method := range wafMethods(waf.New(waf.DefaultConfig())) {
		registry.Register(name, method)
	}
}

// ping lets the panel and the installer check that the agent is up.
func ping(_ context.Context, params json.RawMessage) (any, error) {
	if err := rpc.DecodeParams(params, &struct{}{}); err != nil {
		return nil, err
	}

	return map[string]any{"pong": true, "version": version.Version}, nil
}

// systemInfo reports host, CPU, memory, disk and uptime for the dashboard.
func systemInfo(_ context.Context, params json.RawMessage) (any, error) {
	if err := rpc.DecodeParams(params, &struct{}{}); err != nil {
		return nil, err
	}

	info, err := sysinfo.Collect()
	if err != nil {
		return nil, rpc.Errorf(rpc.CodeActionFailed, "could not read system information: %v", err)
	}

	info.AgentVersion = version.Version

	return info, nil
}
