// Package socketdir makes the directories under /run where the apps and
// background processes of an account listen, and where Nginx connects to them.
package socketdir

import "strings"

// Prepare returns the lines of a systemd unit that make dir, a directory in
// root, before the unit's program starts and listens there as user. They run
// as root (+), outside the unit's sandbox.
//
// Only user and group, Nginx's, may enter dir, so no other account reaches a
// socket in it; its setgid bit gives the sockets that group. Its other bits
// are there for a link in it. An account that could link its socket to
// another account's would have Nginx, which may enter every one of these
// directories, connect there for its own website: past the protected folders,
// the blocked addresses and the firewall of the other. Nobody may follow a
// link in a directory that is sticky and open to all for writing, unless the
// link is their own or its owner also owns the directory
// (fs.protected_symlinks, which Ubuntu turns on). So dir is root's, with mode
// 3772, and user writes in it through an access control list. Open to all is
// only what the mode says: without an x for others none of them gets in.
//
// The mode is also right for the list, whose mask chmod sets: while one
// program starts, another of the account can still make its socket.
func Prepare(root, dir, user, group string) string {
	return strings.Join([]string{
		"ExecStartPre=+/usr/bin/install -d -m 0755 -o root -g root " + root,
		"ExecStartPre=+/usr/bin/install -d -m 3772 -o root -g " + group + " " + dir,
		"ExecStartPre=+/usr/bin/setfacl -m u:" + user + ":rwx,g::x,m::rwx " + dir,
	}, "\n")
}
