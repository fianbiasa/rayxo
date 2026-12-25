// Package security turns the security tools on that have to be installed
// first: CrowdSec and Lynis. That is a run of apt and takes minutes, so it
// happens in "rayxo security-job", in a systemd unit of its own.
package security

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"rayxo/agent/internal/bfm"
	"rayxo/agent/internal/crowdsec"
	"rayxo/agent/internal/detached"
	"rayxo/agent/internal/lynis"
	"rayxo/agent/internal/software"
)

// The tools a job can turn on.
const (
	CrowdSec = "crowdsec"
	Lynis    = "lynis"
)

// JobCommand is the rayxo command a job runs in, followed by the tool. It
// belongs to rayxo rather than rayxod because every older rayxo refuses a
// command it does not know.
const JobCommand = "security-job"

// NewCrowdSec returns the server's CrowdSec.
func NewCrowdSec() *crowdsec.Manager {
	return crowdsec.New(crowdsec.DefaultConfig(
		software.New(software.DefaultConfig()).AddPackages,
		bfm.New(bfm.DefaultConfig()).Whitelist,
	))
}

// NewLynis returns the server's Lynis.
func NewLynis() *lynis.Manager {
	return lynis.New(lynis.DefaultConfig(software.New(software.DefaultConfig()).AddPackages))
}

// ErrRunning means an earlier job is still running.
var ErrRunning = detached.ErrRunning

// State is the latest job.
type State struct {
	Tool string `json:"tool"`
	detached.Run
}

// Jobs starts jobs and tells how the last one went.
type Jobs struct {
	// Program is the rayxo command of the active release.
	Program string
	Job     detached.Job
}

// NewJobs returns the jobs of the real server.
func NewJobs() *Jobs {
	return &Jobs{
		Program: "/usr/local/rayxo/bin/rayxo",
		Job: detached.Job{
			Unit:        "rayxo-security",
			Description: "RAYXO: turn a security tool on",
			LogFile:     "/var/log/rayxo/security.log",
			StateFile:   "/var/lib/rayxo/security.json",
		},
	}
}

// Valid reports whether tool is one a job can turn on.
func Valid(tool string) bool { return tool == CrowdSec || tool == Lynis }

// Start turns tool on in the background.
func (j *Jobs) Start(ctx context.Context, tool string) error {
	if !Valid(tool) {
		return fmt.Errorf("no security tool %q", tool)
	}

	return j.Job.Start(ctx, State{Tool: tool, Run: j.Job.Started()}, j.Program, JobCommand, tool)
}

// Status reports the latest job, or nil when there was none.
func (j *Jobs) Status(ctx context.Context) (*State, error) {
	var state State

	if found, err := j.Job.Status(ctx, &state, &state.Run); err != nil || !found {
		return nil, err
	}

	return &state, nil
}

// Running reports whether a job is still running.
func (j *Jobs) Running(ctx context.Context) bool { return j.Job.Running(ctx) }

// JobMain turns the tool args names on and exits as a program does. Its
// output is the log the panel shows.
func JobMain(args []string) int {
	if len(args) != 1 || !Valid(args[0]) {
		fmt.Fprintln(os.Stderr, "usage: rayxo "+JobCommand+" "+CrowdSec+"|"+Lynis)

		return 2
	}

	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "rayxo "+JobCommand+" must run as root")

		return 1
	}

	// The unit's shell keeps its log to root; what is installed is for
	// everyone.
	syscall.Umask(0o022)

	// When the server shuts down, apt gets the signal too and stops; this
	// waits for it, to leave nothing half done.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGTERM, syscall.SIGHUP)

	enable := map[string]func(context.Context, io.Writer) error{
		CrowdSec: NewCrowdSec().Enable,
		Lynis:    NewLynis().Enable,
	}[args[0]]

	if err := enable(context.Background(), os.Stdout); err != nil {
		fmt.Printf("FAILED: %v\n", err)

		return 1
	}

	return 0
}
