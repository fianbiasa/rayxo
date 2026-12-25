// Package isolation proves, on a real RAYXO server, that one hosting
// account cannot read another account's files: not from its Linux user
// (SFTP, cron, the file manager), not from its website's PHP, and not
// through the web server, which may enter every home.
//
// It creates two throwaway accounts through the agent, plants a secret in
// the second, attacks it from the first and deletes both accounts again.
// A second test turns proc_open on for one website and proves that only that
// website's PHP may start programs with it. A third turns the web application
// firewall on for a while and proves that WordPress's block editor can save
// through it while a comment and an attack are still refused. A fourth runs
// the scheduled ClamAV scan's command against a clamd of its own and proves
// that a socket and a FIFO in a home folder no longer fail the scan while a
// virus is still found and a lost clamd still fails it; a fifth proves that a
// clamd that hangs up mid-scan without a word fails it too. A sixth downloads
// ionCube's real archive of the loader this RAYXO version pins and proves
// that it installs nothing when checked against a SHA-256 it does not have,
// and that, turned on through the agent, it runs in every PHP it is made for.
// A seventh runs a Flask and a FastAPI app as an account and proves that each
// answers on its domain with its own variable, restarts, stops while the
// account is suspended, and gives its domain back to PHP when turned off,
// that pip works in the account's SSH jail, and that deleting the account
// leaves no socket folder in /run. An eighth backs up a PostgreSQL database
// in an account's own backup and in the server's and proves that a restore
// brings its data back as the account's role, into the database as it is or
// made again empty, and that a dump the account changed cannot run a program
// or make the role a superuser. A ninth opens web terminals through the
// panel's nginx and proves that the shell is the account in its SSH jail and
// slice with nothing of the agent's, that only the panel's page opens one,
// once per ticket, and that turning SSH off or suspending the account ends
// it. A tenth gives websites Nginx rules and an administrator's own
// configuration and proves that headers, paths another website answers, an
// app's static folders and its limits work over HTTP and HTTPS, that none of
// them opens a folder with a password, shows PHP as text or follows a link out
// of the account, and that what a web server refuses changes nothing.
//
// One more test is for a server installed with --mode dns-server, where the
// others do not apply: it runs two PowerDNS servers of its own as hosting
// servers and proves that the DNS server follows their domains, keeps a domain
// both have as the first one's until told otherwise, hands a zone to nobody
// without the key, and forgets a hosting server that is removed.
//
// Build it with "make isolation" and run it as root on the server:
//
//	./isolation.test -test.v
package isolation
