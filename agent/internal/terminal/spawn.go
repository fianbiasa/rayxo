package terminal

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
)

// HelperArg makes rayxod become the login shell of a terminal: rayxod starts
// itself with it, on the new terminal.
const HelperArg = "terminal-shell"

// minUID is the first user ID of hosting accounts.
const minUID = 1000

// Spawner starts login shells.
type Spawner struct {
	// Executable is the rayxod binary.
	Executable string
	// Attach moves the process pid into the slice of the account user and
	// returns once it is there.
	Attach func(ctx context.Context, user string, pid int) error
}

// shellSpec is what the helper needs to become a shell.
type shellSpec struct {
	User string `json:"user"`
	Home string `json:"home"`
	Root string `json:"root"`
	UID  int    `json:"uid"`
	GID  int    `json:"gid"`
}

// validate refuses anything but a hosting account in a jail: never root,
// never a system user, never the server's own files.
func (s shellSpec) validate() error {
	if s.User == "" {
		return errors.New("no account given")
	}

	if s.UID < minUID || s.GID < minUID {
		return fmt.Errorf("user %d, group %d is not a hosting account", s.UID, s.GID)
	}

	if !filepath.IsAbs(s.Root) || filepath.Clean(s.Root) == "/" {
		return fmt.Errorf("%q is not a jail", s.Root)
	}

	if !filepath.IsAbs(s.Home) {
		return fmt.Errorf("%q is not a home", s.Home)
	}

	return nil
}

// environment is what the login shell starts with, as over SSH; its profile
// files add the rest.
func (s shellSpec) environment() []string {
	return []string{
		"HOME=" + s.Home,
		"USER=" + s.User,
		"LOGNAME=" + s.User,
		"SHELL=" + shellProgram,
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG=C.UTF-8",
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
	}
}

// shellProgram is the only shell a terminal runs; account.set_ssh gives the
// account the same one.
const shellProgram = "/bin/bash"
