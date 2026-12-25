// Command rayxod is the rayxo agent: the only process that changes the
// server. It runs as root and answers the panel over a Unix socket.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"rayxo/agent/internal/actions"
	"rayxo/agent/internal/cgroup"
	"rayxo/agent/internal/dns"
	"rayxo/agent/internal/files"
	"rayxo/agent/internal/firewall"
	"rayxo/agent/internal/infopage"
	"rayxo/agent/internal/jail"
	"rayxo/agent/internal/panelport"
	"rayxo/agent/internal/peercred"
	"rayxo/agent/internal/reconfigure"
	"rayxo/agent/internal/rpc"
	"rayxo/agent/internal/runner"
	"rayxo/agent/internal/services"
	"rayxo/agent/internal/srs"
	"rayxo/agent/internal/terminal"
	"rayxo/agent/internal/version"
)

type config struct {
	socketPath  string
	allowUser   string
	socketGroup string
	transferDir string
	backupDir   string
	callTimeout time.Duration
	watchdog    time.Duration

	terminalSocket string
	terminalUser   string
}

func main() {
	// The file manager runs every operation in rayxod itself, started again
	// as the account (see internal/files).
	if len(os.Args) > 1 && os.Args[1] == files.HelperArg {
		os.Exit(files.HelperMain(os.Args[2:]))
	}

	// Postfix's SRS lookups run in rayxod too, as their own unprivileged
	// service (rayxo-srs, see internal/srs).
	if len(os.Args) > 1 && os.Args[1] == srs.Arg {
		os.Exit(srs.Main(os.Args[2:]))
	}

	// cron's PAM session hook moves the jobs of hosting accounts into
	// their slice (see internal/actions/cronscope.go).
	if len(os.Args) > 1 && os.Args[1] == actions.CronScopeArg {
		os.Exit(actions.CronScopeMain(os.Args[2:]))
	}

	// The shell of a web terminal starts as rayxod, which then becomes the
	// account in its jail (see internal/terminal).
	if len(os.Args) > 1 && os.Args[1] == terminal.HelperArg {
		os.Exit(terminal.HelperMain())
	}

	var cfg config

	flag.StringVar(&cfg.socketPath, "socket", "/run/rayxo/agent.sock", "Unix socket to listen on")
	flag.StringVar(&cfg.allowUser, "allow-user", "rayxo", "system user that may call the agent besides root")
	flag.StringVar(&cfg.socketGroup, "socket-group", "rayxo", "group that owns the socket (empty keeps the current group)")
	flag.StringVar(&cfg.transferDir, "transfer-dir", "/var/lib/rayxo/transfer", "folder, owned by root, that file manager uploads and downloads pass through")
	flag.StringVar(&cfg.backupDir, "backup-dir", "/var/lib/rayxo/backups", "folder, owned by root and readable by the socket group, that keeps the backups the panel makes of accounts")
	flag.DurationVar(&cfg.callTimeout, "call-timeout", 10*time.Minute, "maximum time one call may run")
	flag.DurationVar(&cfg.watchdog, "watchdog-interval", time.Minute, "how often the watchdog starts services that should run again (0 turns it off)")
	flag.StringVar(&cfg.terminalSocket, "terminal-socket", "", "Unix socket the web server passes the browsers of web terminals to (empty turns web terminals off)")
	flag.StringVar(&cfg.terminalUser, "terminal-user", "rayxo-nginx", "system user of the web server, the only one besides root that may use the terminal socket")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.Version)

		return
	}

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	// Actions log details that must not reach the panel through the
	// default logger.
	slog.SetDefault(logger)

	if err := run(logger, cfg); err != nil {
		logger.Error("rayxod stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, cfg config) error {
	allowed, err := user.Lookup(cfg.allowUser)
	if err != nil {
		return fmt.Errorf("look up allowed user %q: %w", cfg.allowUser, err)
	}

	allowedUID, err := strconv.ParseUint(allowed.Uid, 10, 32)
	if err != nil {
		return fmt.Errorf("parse uid of %q: %w", cfg.allowUser, err)
	}

	gid := -1
	if cfg.socketGroup != "" {
		group, err := user.LookupGroup(cfg.socketGroup)
		if err != nil {
			return fmt.Errorf("look up socket group %q: %w", cfg.socketGroup, err)
		}

		if gid, err = strconv.Atoi(group.Gid); err != nil {
			return fmt.Errorf("parse gid of %q: %w", cfg.socketGroup, err)
		}
	}

	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find the rayxod binary: %w", err)
	}

	// Mounts do not survive a reboot: the SSH jails are mounted again
	// before any call can need them.
	if err := actions.RestoreJails(context.Background()); err != nil {
		logger.Error("could not restore every SSH jail", "error", err)
	}

	// Neither do the IP addresses rayxod added to the network interface.
	if err := actions.RestoreAddresses(context.Background()); err != nil {
		logger.Error("could not add every IP address again", "error", err)
	}

	// An update can change the ClamAV units, which are otherwise only
	// written when the admin saves the ClamAV settings.
	if err := actions.RefreshClamAV(context.Background()); err != nil {
		logger.Error("could not refresh the ClamAV units", "error", err)
	}

	// Likewise CrowdSec, Lynis and the malware check. CrowdSec also has to
	// know the server's addresses of now, which it never blocks. It may have
	// to restart for that, which takes longer than the panel should wait.
	go func() {
		if err := actions.RefreshSecurityTools(context.Background()); err != nil {
			logger.Error("could not refresh the security tools", "error", err)
		}
	}()

	// Likewise the per-account Redis unit, which is otherwise only written when
	// an account's Redis is provisioned; older releases also left a suspended
	// account's Redis running.
	if err := actions.RefreshRedis(context.Background()); err != nil {
		logger.Error("could not refresh the Redis unit", "error", err)
	}

	manager := services.New(services.DefaultConfig())
	changer := reconfigure.New(reconfigure.DefaultConfig())

	// The firewall keeps the panel's port open, and one being tried for it;
	// it hears of every trial that starts or ends.
	var fw *firewall.Manager

	portConfig := panelport.DefaultConfig()
	portConfig.Changed = func(ctx context.Context) {
		if err := fw.Refresh(ctx); err != nil {
			logger.Error("could not refresh the firewall for the panel's port", "error", err)
		}
	}
	ports := panelport.New(portConfig)

	firewallConfig := firewall.DefaultConfig()
	firewallConfig.PanelPort = ports.Current
	firewallConfig.TrialPort = ports.TrialPort
	fw = firewall.New(firewallConfig)

	// Load the confirmed firewall again after a reboot cleared the kernel's
	// rules; a change left unconfirmed is dropped, never kept.
	if err := fw.Restore(context.Background()); err != nil {
		logger.Error("could not restore the firewall", "error", err)
	}

	jails := jail.New(jail.DefaultConfig())
	page := infopage.New(infopage.DefaultConfig(dns.New(dns.DefaultConfig()).Answers))

	terminals, err := listenTerminals(logger, cfg, executable, jails)
	if err != nil {
		// Everything else works without them.
		logger.Error("web terminals are off", "error", err)
	}

	registry := rpc.NewRegistry()
	methods := actions.Config{
		Files: actions.FilesConfig{
			Executable:  executable,
			TransferDir: cfg.transferDir,
			PanelUID:    int(allowedUID),
		},
		Backups: actions.BackupsConfig{
			Dir:           cfg.backupDir,
			PanelGID:      gid,
			SystemDir:     filepath.Join(cfg.backupDir, "system"),
			PanelDatabase: "rayxo",
			SystemSources: actions.DefaultSystemBackupSources(),
		},
		Services:    manager,
		Reconfigure: changer,
		PanelPort:   ports,
		Firewall:    fw,
		Jails:       jails,
		InfoPage:    page,
	}

	if terminals != nil {
		methods.Terminals = terminals.server
	}

	actions.Register(registry, methods)

	listener, err := rpc.Listen(cfg.socketPath, 0o660, gid)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.socketPath, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	if cfg.watchdog > 0 {
		go manager.Watch(ctx, cfg.watchdog)
	}

	// Closes a panel port tried but not confirmed in time, also after the
	// agent restarted in the meantime.
	go ports.Watch(ctx, 15*time.Second, changer.Running)

	// Reverts a firewall change tried but not confirmed in time, also after
	// the agent restarted in the meantime.
	go fw.Watch(ctx, 15*time.Second)

	// Keeps the page at a DNS server's host name saying whether it answers; a
	// hosting server has no such page.
	go page.Watch(ctx, time.Minute)

	var serving sync.WaitGroup

	if terminals != nil {
		serving.Go(func() {
			if err := terminals.serve(ctx); err != nil {
				logger.Error("web terminals stopped", "error", err)
			}
		})
	}

	server := &rpc.Server{
		Registry:    registry,
		Logger:      logger,
		CallTimeout: cfg.callTimeout,
		// Room for a file saved from the file manager's editor (2 MB).
		MaxRequestBytes: 8 << 20,
		Authorize: func(uid uint32) bool {
			return uid == 0 || uint64(uid) == allowedUID
		},
	}

	logger.Info("rayxod listening",
		"socket", cfg.socketPath,
		"version", version.Version,
		"allowed_uid", allowedUID,
		"methods", registry.Names(),
	)

	err = server.Serve(ctx, listener)

	// Also when the agent's own socket failed.
	stop()
	serving.Wait()
	logger.Info("rayxod shut down")

	return err
}

// terminalService is the web terminals and the socket the web server reaches
// them on.
type terminalService struct {
	server   *terminal.Server
	listener *net.UnixListener
	uid      uint32
}

// listenTerminals opens the terminal socket. It returns nil when there is
// none to open.
func listenTerminals(logger *slog.Logger, cfg config, executable string, jails *jail.Manager) (*terminalService, error) {
	if cfg.terminalSocket == "" {
		return nil, nil
	}

	owner, err := user.Lookup(cfg.terminalUser)
	if err != nil {
		return nil, fmt.Errorf("look up the web server's user %q: %w", cfg.terminalUser, err)
	}

	uid, err := strconv.ParseUint(owner.Uid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("parse uid of %q: %w", cfg.terminalUser, err)
	}

	gid, err := strconv.Atoi(owner.Gid)
	if err != nil {
		return nil, fmt.Errorf("parse gid of %q: %w", cfg.terminalUser, err)
	}

	listener, err := rpc.Listen(cfg.terminalSocket, 0o660, gid)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", cfg.terminalSocket, err)
	}

	slices := cgroup.New(cgroup.Config{Proc: "/proc", Run: runner.Run})
	spawner := terminal.Spawner{Executable: executable, Attach: slices.AttachTerminal}

	return &terminalService{
		server: terminal.New(terminal.Config{
			Jails:   jails,
			Account: actions.TerminalAccount,
			Start:   spawner.Start,
			Logger:  logger,
		}),
		listener: listener,
		uid:      uint32(uid),
	}, nil
}

// serve answers the web server until ctx is cancelled.
func (t *terminalService) serve(ctx context.Context) error {
	return t.server.Serve(ctx, t.listener, func(conn *net.UnixConn) bool {
		uid, err := peercred.UID(conn)

		return err == nil && (uid == 0 || uid == t.uid)
	})
}
