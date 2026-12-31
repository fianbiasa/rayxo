#!/usr/bin/env bash
#
# Install RAYXO on a clean Ubuntu 24.04 server and check it end to end:
#
#   installer/test-in-vm.sh [--mode MODE] [--package FILE] [--keep] [--name NAME]
#   installer/test-in-vm.sh --ssh root@HOST [--mode MODE] [--hostname NAME] [--admin-email EMAIL] [--package FILE]
#
# 1. setup.sh installs the panel on the clean server;
# 2. the admin signs in to the panel and the dashboard shows the server's
#    information from the agent;
# 3. the agent's isolation test proves that accounts cannot read each
#    other's files, that only a website that turns proc_open on may start
#    programs with it, that the WAF lets WordPress's block editor save
#    while it still refuses an attack, and that the scheduled ClamAV scan
#    skips sockets but still finds a virus and still fails when clamd
#    hangs up mid-scan, that the ionCube Loader is installed only from
#    ionCube's archive whose SHA-256 the agent carries, and then runs in
#    every PHP it is made for, and that a Flask and a FastAPI app serve
#    their domains, restart, stop while their account is suspended and
#    give the domain back to PHP, with pip working in the account's SSH
#    jail, that a PostgreSQL database comes back from a backup loaded
#    as its own role, never as the superuser, and that a web terminal
#    through the panel's Nginx is the account's own shell in its SSH
#    jail and ends when SSH is turned off or the account suspended;
# 4. a backup of the panel is restored as on a new server, and every website
#    is served again with its certificate, or over HTTP without one;
# 5. the times the panel shows stay when the server's time zone changes;
# 6. an extension does not bring Apache's own PHP module along, and an update
#    repairs a server where it did;
# 7. setup.sh told of no error in all these runs.
#
# With --mode dns-server it installs a DNS server instead. The first two steps
# are the same; then it checks that nothing of a hosting server came along,
# that the DNS server follows the domains of two hosting servers (each a
# PowerDNS of its own in the same VM, set up by the agent's code), and that an
# update without the option keeps it a DNS server.
#
# To test by hand, use a fresh test VPS with --ssh (below). Without --ssh the
# server is a new virtual machine made with Lima (https://lima-vm.io), as the
# clean-install workflow does on GitHub's machines: from Ubuntu's cloud image,
# in plain mode: no shared folders, no port forwards, nothing installed beyond
# the image. An earlier machine of the same name is deleted first, so every
# run starts clean. It is deleted again when everything passes, unless --keep
# is given; after a failure it stays for a look (limactl shell --workdir / NAME).
# Without public DNS it installs with --skip-dns-check (self-signed SSL).
#
# With --ssh the server is a fresh VPS reached as root with an SSH key: a full
# install with the DNS checks (A and PTR of --hostname, default: the server's
# own) and a real Let's Encrypt certificate, which the check then requires.
# The VPS keeps the install; reinstall its OS before the next clean run.
#
# Without --package the release package is built from the working tree with
# build-release.sh. Runs on macOS (bash 3.2) and Linux; Lima on Linux needs KVM.

set -Eeuo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
NAME="rayxo-test"
PANEL_PORT=2222
mode=hosting
package=""
keep=0
ssh_target=""
server_hostname=""
admin_email=""

usage() {
    sed -n '3,47p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

die() {
    printf '\nFAILED: %s\n' "$*" >&2
    exit 1
}

step() { printf '\n==> %s\n' "$*"; }

while [[ $# -gt 0 ]]; do
    case "$1" in
        --mode)
            [[ "${2:-}" == hosting || "${2:-}" == dns-server ]] || die "--mode needs hosting or dns-server"
            mode="$2"
            shift 2
            ;;
        --package)
            [[ -n "${2:-}" ]] || die "--package needs a file"
            package="$2"
            shift 2
            ;;
        --name)
            [[ "${2:-}" =~ ^[a-z][a-z0-9-]*$ ]] || die "--name needs a name of lowercase letters, digits and dashes"
            NAME="$2"
            shift 2
            ;;
        --ssh)
            [[ "${2:-}" =~ ^root@[A-Za-z0-9.:-]+$ ]] || die "--ssh needs root@HOST"
            ssh_target="$2"
            shift 2
            ;;
        --hostname)
            [[ "${2:-}" =~ ^[a-z0-9.-]+\.[a-z]+$ ]] || die "--hostname needs a fully qualified name"
            server_hostname="$2"
            shift 2
            ;;
        --admin-email)
            [[ "${2:-}" == *@*.* ]] || die "--admin-email needs an email address"
            admin_email="$2"
            shift 2
            ;;
        --keep) keep=1; shift ;;
        -h | --help) usage; exit 0 ;;
        *) die "unknown option: $1 (see --help)" ;;
    esac
done

ssh_options=(-o BatchMode=yes -o ConnectTimeout=20 -o ServerAliveInterval=15 -o ServerAliveCountMax=8)

# Run a command on the server as root, and copy files into its work folder.
if [[ -n "$ssh_target" ]]; then
    remote_dir=/root/rayxo-test
    as_root() { ssh "${ssh_options[@]}" "$ssh_target" "$(printf '%q ' "$@")"; }
    copy_in() { scp -q "${ssh_options[@]}" "$@" "$ssh_target:$remote_dir/"; }
else
    command -v limactl >/dev/null || die "limactl not found: the VM mode is for CI; to test by hand use --ssh root@HOST with a fresh test VPS"
    remote_dir=/tmp
    as_root() { limactl shell --workdir / "$NAME" sudo "$@"; }
    copy_in() { limactl copy "$@" "$NAME:$remote_dir/"; }
fi

work="$(mktemp -d)"
passed=0
vm_made=0
server_ready=0

# What the server knows of a failure. The agent tells the panel no more than
# "internal agent error" and keeps the reason in its journal, and CI throws
# the VM away; Ubuntu's own updates may restart a service in the middle of a
# test as well.
say_why() {
    step "What the server says about it"
    as_root bash -c '
        echo "--- it is now $(date --iso-8601=seconds)"
        echo "--- warnings and errors of the agent"
        timeout 20 journalctl --unit=rayxod --output=cat --no-pager | grep -E "\"level\":\"(WARN|ERROR)\"" | tail -n 15 | cut -c1-700
        echo "--- the last calls the agent refused or could not do"
        timeout 20 journalctl --unit=rayxod --output=cat --no-pager | grep -F "\"msg\":\"method failed\"" | tail -n 10 | cut -c1-300
        echo "--- when the web servers started, stopped and reloaded"
        timeout 20 journalctl --unit=nginx --unit=apache2 --output=short-iso --no-pager --lines=20 | cut -c1-200
        echo "--- errors in the journal"
        timeout 20 journalctl --priority=err --output=short-iso --no-pager --lines=20 | cut -c1-300
        echo "--- services that failed"
        timeout 20 systemctl list-units --failed --plain --no-legend --no-pager
        echo "--- the updates of Ubuntu itself, and the last packages that changed"
        timeout 20 journalctl --unit=apt-daily --unit=apt-daily-upgrade --output=short-iso --no-pager --lines=8 | cut -c1-200
        tail -n 12 /var/log/apt/history.log | cut -c1-400
        echo "--- memory in MB"
        free -m' || true
}

finish() {
    if ((server_ready && !passed)); then
        say_why
    fi
    if ((vm_made)); then
        if ((passed && !keep)); then
            limactl delete --force "$NAME" >/dev/null 2>&1 || true
        else
            printf '\nThe VM is still there: limactl shell --workdir / %s (remove it with limactl delete --force %s)\n' "$NAME" "$NAME"
        fi
    fi
    rm -rf "$work"
}
trap finish EXIT

if [[ -n "$ssh_target" ]]; then
    step "Checking $ssh_target"
    server_arch="$(as_root uname -m)" || die "cannot reach $ssh_target as root with an SSH key"
    as_root bash -c '. /etc/os-release && echo "    $PRETTY_NAME, $(nproc) CPU, $(free -m | awk "/^Mem:/ {print \$2}") MB RAM"'
    # A server where an earlier setup.sh stopped partway may go on, as
    # setup.sh itself allows; one with RAYXO installed is no clean server.
    if as_root test -e /etc/rayxo/installed; then
        die "$ssh_target already has RAYXO installed; reinstall its OS for a clean run"
    fi
    [[ -n "$server_hostname" ]] || server_hostname="$(as_root hostname -f)"
    server_ready=1
else
    server_arch="$(uname -m)"
    server_hostname="${server_hostname:-server.rayxo-vm.test}"
fi
admin_email="${admin_email:-admin@$server_hostname}"

case "$server_arch" in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *) die "unsupported architecture: $server_arch" ;;
esac

if [[ -z "$package" ]]; then
    # A checkout without tags, as in CI, counts as newer than any release:
    # setup.sh refuses to go back to a version that is too old.
    latest_tag="$(git -C "$ROOT" describe --tags --abbrev=0 2>/dev/null || echo v999.0.0)"
    version="${latest_tag#v}-vm.$(git -C "$ROOT" rev-parse --short HEAD)"
    step "Building release $version"
    "$ROOT/installer/build-release.sh" "$version"
    package="$ROOT/dist/rayxo-$version-linux-$arch.tar.gz"
fi
[[ -f "$package" ]] || die "package not found: $package"
[[ "$(basename "$package")" == *"-linux-$arch.tar.gz" ]] || die "$package is not for linux-$arch, the server's architecture"

step "Building the isolation test for linux-$arch"
make -C "$ROOT/agent" isolation ARCH="$arch" >/dev/null
isolation_test="$ROOT/agent/bin/linux-$arch/isolation.test"

if [[ -z "$ssh_target" ]]; then
    step "Creating a clean Ubuntu 24.04 VM ($NAME)"
    limactl delete --force "$NAME" >/dev/null 2>&1 || true
    vm_made=1
    limactl create --tty=false --plain --name "$NAME" --cpus 4 --memory 4 --disk 30 template:ubuntu-24.04 >/dev/null 2>&1 ||
        die "limactl create failed (run it again without the redirect to see why)"
    limactl start --tty=false "$NAME" >"$work/start.log" 2>&1 || {
        tail -n 30 "$work/start.log" >&2
        die "the VM did not start"
    }
    as_root grep '^PRETTY_NAME=' /etc/os-release
    server_ready=1
fi

# The check that runs on the server as root once RAYXO is installed: it signs
# the admin in with a fresh password (read from stdin, never on a command
# line) and asks the dashboard for the server information it loads from the
# agent. With verify_tls=1 the panel's certificate must be valid.
cat >"$work/check.sh" <<'CHECK'
#!/usr/bin/env bash
set -Eeuo pipefail
server_hostname="$1"
panel_port="$2"
verify_tls="$3"
RAYXO_TEST_PASSWORD="$(cat)"
export RAYXO_TEST_PASSWORD

getent hosts "$server_hostname" >/dev/null || printf '127.0.1.1 %s\n' "$server_hostname" >>/etc/hosts

cd /usr/local/rayxo/current/panel
runuser -u rayxo -- env HOME=/tmp php8.4 artisan rayxo:reset-password admin --password="$RAYXO_TEST_PASSWORD" --no-ansi >/dev/null

python3 - "$server_hostname" "$panel_port" "$verify_tls" <<'PY'
import html, http.cookiejar, json, os, re, ssl, sys, urllib.parse, urllib.request

host, port, verify_tls = sys.argv[1], sys.argv[2], sys.argv[3] == "1"
base = f"https://{host}:{port}"
tls = ssl.create_default_context()
if not verify_tls:  # self-signed: the server has no public DNS
    tls.check_hostname = False
    tls.verify_mode = ssl.CERT_NONE
jar = http.cookiejar.CookieJar()
web = urllib.request.build_opener(urllib.request.HTTPSHandler(context=tls), urllib.request.HTTPCookieProcessor(jar))


def xsrf():
    return urllib.parse.unquote(next(c.value for c in jar if c.name == "XSRF-TOKEN"))


def page_of(body):
    found = re.search(r'<script data-page="app" type="application/json">(.*?)</script>', body, re.S)
    if found:
        return json.loads(found.group(1))
    found = re.search(r'data-page="([^"]*)"', body)
    if found:
        return json.loads(html.unescape(found.group(1)))
    sys.exit("the response has no Inertia page")


web.open(base + "/login", timeout=30).read()
if verify_tls:
    print(f"    {base}: certificate valid for {host}")
form = urllib.parse.urlencode({"username": "admin", "password": os.environ["RAYXO_TEST_PASSWORD"]}).encode()
response = web.open(urllib.request.Request(base + "/login", data=form, headers={"X-XSRF-TOKEN": xsrf()}), timeout=30)
page = page_of(response.read().decode())
if page["component"] != "dashboard":
    sys.exit(f"signing in led to {response.geturl()} ({page['component']}), not the dashboard")
print(f"    admin signed in: {response.geturl()}")

partial = urllib.request.Request(base + "/dashboard", headers={
    "X-Inertia": "true",
    "X-Inertia-Version": page.get("version") or "",
    "X-Inertia-Partial-Component": "dashboard",
    "X-Inertia-Partial-Data": "systemInfo",
    "X-Requested-With": "XMLHttpRequest",
    "X-XSRF-TOKEN": xsrf(),
})
info = json.loads(web.open(partial, timeout=60).read())["props"]["systemInfo"]
if info.get("error") or not info.get("data"):
    sys.exit(f"the dashboard has no server information: {info}")
data = info["data"]
print(f"    dashboard, from the agent: {data['hostname']}, {data['os']['name']} {data['os']['version']}, "
      f"{data['cpu']['cores']} CPU, {data['memory']['total_mb']} MB RAM, agent {data['agent_version']}")
PY
CHECK

as_root mkdir -p "$remote_dir"
# The package's .sha256 goes along, so setup.sh verifies it as on a real install.
files=("$package")
[[ -f "$package.sha256" ]] && files+=("$package.sha256")
copy_in "${files[@]}" "$ROOT/installer/setup.sh" "$ROOT/installer/tests/vm/"*.sh "$isolation_test" "$work/check.sh" ||
    die "copying the files to the server failed"
as_root chmod 0755 "$remote_dir/isolation.test"

setup_options=(--package "$remote_dir/$(basename "$package")" --hostname "$server_hostname" --admin-email "$admin_email" --yes)
if [[ "$mode" == dns-server ]]; then
    setup_options+=(--mode dns-server)
fi
verify_tls=1
if [[ -z "$ssh_target" ]]; then
    setup_options+=(--skip-dns-check)
    verify_tls=0
fi

# A command that fails where setup.sh goes on (in a process substitution)
# still prints that the installation stopped. Nobody can tell that from a real
# failure, so no run that succeeds may print it.
expect_no_error_told() {
    step "setup.sh told of no error"
    as_root bash -c '! grep -a -A2 "berhenti karena error" /var/log/rayxo-install.log' ||
        die "setup.sh said that it stopped, but went on"
}

step "Installing RAYXO with setup.sh on $server_hostname"
# The admin password setup.sh shows once is left out of the output.
if ! as_root bash "$remote_dir/setup.sh" "${setup_options[@]}" 2>&1 |
    grep --line-buffered -v 'Password *:'; then
    die "setup.sh failed on a clean server"
fi

step "Signing in as admin and loading the dashboard"
password="Vm!7$(openssl rand -hex 12)"
printf '%s' "$password" | as_root bash "$remote_dir/check.sh" "$server_hostname" "$PANEL_PORT" "$verify_tls" ||
    die "the admin could not sign in, or the dashboard has no information from the agent"

if [[ "$mode" == dns-server ]]; then
    step "Only what a DNS server needs is installed"
    as_root bash -c '
set -e
[ "$(cat /etc/rayxo/mode)" = dns-server ] || { echo "/etc/rayxo/mode is not dns-server"; exit 1; }
for package in apache2 postfix dovecot-core rspamd pure-ftpd-mysql redis-server; do
    if dpkg-query -W -f="\${Status}" "$package" 2>/dev/null | grep -q "ok installed"; then
        echo "$package is installed on a DNS server"
        exit 1
    fi
done
for service in pdns nginx mariadb php8.4-fpm rayxod rayxo-queue fail2ban; do
    systemctl is-active --quiet "$service" || { echo "$service is not running"; exit 1; }
done
# logrotate skips a file that names a user the server does not have.
if logrotate -d /etc/logrotate.d/rayxo 2>&1 | grep "^error:"; then
    exit 1
fi
echo "    PowerDNS and the panel run; no web hosting, mail or FTP packages"
' || die "the DNS server has more, or less, than it needs"

    step "Its host name shows the information page, and whether DNS answers"
    as_root bash -c '
set -e
host="$1"

show() {
    curl -sk --max-time 15 --resolve "$host:80:127.0.0.1" --resolve "$host:443:127.0.0.1" "$@"
}

# $1 = working or trouble: the page has to say so within two of its checks.
wait_until() {
    for _ in $(seq 1 60); do
        page="$(show "https://$host/")"
        case "$1:$page" in
            working:*"class=\"status\""*) return ;;
            trouble:*"class=\"status trouble\""*) return ;;
        esac
        sleep 3
    done
    echo "the page does not say \"$1\""
    printf "%s\n" "$page"
    exit 1
}

wait_until working
for url in "http://$host/" "https://$host/"; do
    page="$(show "$url")"
    [[ "$page" == *"<h1>$host</h1>"* ]] || { echo "$url does not name the server"; exit 1; }
    [[ "$page" != *2222* && "$page" != *[Rr][Aa][Yy][Xx][Oo]" "[0-9]* ]] || { echo "$url tells more than it should"; exit 1; }
done
[ "$(show -o /dev/null -w "%{http_code}" "http://$host/login")" = 404 ] || { echo "port 80 still leads to the panel"; exit 1; }

# Masked, or the watchdog of rayxod starts it again.
systemctl mask --quiet --runtime --now pdns
trap "systemctl unmask --quiet --runtime pdns; systemctl start pdns" EXIT
wait_until trouble
systemctl unmask --quiet --runtime pdns
systemctl start pdns
wait_until working
echo "    the page is there on ports 80 and 443, and follows PowerDNS"
' check "$server_hostname" || die "the information page of the DNS server is not right"

    step "The DNS server follows the domains of hosting servers"
    as_root "$remote_dir/isolation.test" -test.v -test.run '^TestADNSServerAnswersForTheDomainsOfHostingServers$' 2>&1 |
        tee "$work/dns.log" || die "the DNS cluster test failed"
    # A test that skips itself passes too.
    grep -q '^--- PASS: TestADNSServer' "$work/dns.log" || die "the DNS cluster test did not run"

    step "An update without --mode keeps it a DNS server"
    update_options=(--package "$remote_dir/$(basename "$package")" --yes)
    if [[ -z "$ssh_target" ]]; then
        update_options+=(--skip-dns-check)
    fi
    as_root bash "$remote_dir/setup.sh" "${update_options[@]}" || die "updating the DNS server failed"
    as_root grep -qx dns-server /etc/rayxo/mode || die "the update changed what the server is"
    if as_root bash "$remote_dir/setup.sh" "${update_options[@]}" --mode hosting >"$work/switch.log" 2>&1; then
        die "a DNS server was turned into a hosting server"
    fi

    expect_no_error_told
    passed=1
    step "Passed: a clean DNS server works end to end"
    exit 0
fi

step "Isolation test: accounts cannot read each other's files; proc_open only where turned on; the WAF lets WordPress save; the ClamAV scan skips sockets, not a clamd that hangs up; the ionCube Loader only from the archive RAYXO trusts; Python apps serve, restart and stop while suspended; PostgreSQL databases come back from backups as their own role; PHP versions and extensions come and go; Nginx rules and own configuration work and leak nothing"
# All of its output, so the log shows every test's verdict and what it saw.
# Longer than go test's own 10 minutes: the Python apps' virtualenvs download
# their packages from PyPI.
as_root "$remote_dir/isolation.test" -test.v -test.timeout 30m 2>&1 ||
    die "the isolation, proc_open, WAF, ClamAV, ionCube, Python app, PostgreSQL backup, web terminal, software manager or Nginx rules test failed"

# A migrated app on SQLite (Laravel's default database) needs the pdo_sqlite
# driver; without php<ver>-sqlite3 it fails with "could not find driver".
step "Site PHP has the SQLite driver"
as_root php8.4 -m 2>/dev/null | grep -qx pdo_sqlite ||
    die "pdo_sqlite is not loaded in PHP 8.4 (php8.4-sqlite3 missing)"

# Nginx runs as its own user so the customer Apache (www-data) cannot reach the
# panel, phpMyAdmin and webmail PHP-FPM sockets (group rayxo-nginx).
step "Web front end is isolated (Nginx user, panel sockets out of Apache's reach)"
as_root bash -c '
set -e
nginx_user=$(ps -o user= -C nginx | grep -v "^root" | sort -u | head -n1)
[ "$nginx_user" = rayxo-nginx ] || { echo "Nginx workers run as ${nginx_user:-?}, not rayxo-nginx"; exit 1; }
apache_user=$(ps -o user= -C apache2 | grep -v "^root" | sort -u | head -n1)
[ "$apache_user" = www-data ] || { echo "Apache runs as ${apache_user:-?}, not www-data"; exit 1; }
for s in /run/php/rayxo.sock /run/php/rayxo-phpmyadmin.sock /run/php/rayxo-webmail.sock; do
    grp=$(stat -c %G "$s")
    [ "$grp" = rayxo-nginx ] || { echo "$s group is $grp, not rayxo-nginx"; exit 1; }
    if runuser -u www-data -- test -w "$s"; then echo "www-data can reach $s"; exit 1; fi
done
echo "    Nginx=rayxo-nginx, Apache=www-data; panel sockets group rayxo-nginx"
' || die "the web front end is not isolated as expected"

# Nginx must be able to bind a website's extra IP before that address is back on
# an interface (after a reboot it can start before rayxod re-adds the IPs).
step "Nginx may bind website IPs before they are up (ip_nonlocal_bind)"
as_root bash -c '
set -e
[ "$(sysctl -n net.ipv4.ip_nonlocal_bind)" = 1 ] || { echo "net.ipv4.ip_nonlocal_bind is $(sysctl -n net.ipv4.ip_nonlocal_bind), not 1"; exit 1; }
echo "    net.ipv4.ip_nonlocal_bind = 1"
' || die "ip_nonlocal_bind is not set after install"

# fail2ban must be running with its login jails loaded (a bad jail config would
# keep it from starting).
step "fail2ban is running with the login jails"
as_root bash -c '
set -e
systemctl is-active --quiet fail2ban || { echo "fail2ban is not active"; exit 1; }
systemctl is-active --quiet postgresql || { echo "postgresql is not active"; exit 1; }
sudo -u postgres psql -tAc "SHOW password_encryption" | grep -qx scram-sha-256 || { echo "postgresql is not using scram-sha-256"; exit 1; }
jails=$(fail2ban-client status | sed -n "s/.*Jail list:[[:space:]]*//p")
for jail in sshd dovecot postfix-sasl pure-ftpd rayxo-panel wordpress-hard; do
    printf "%s" "$jails" | tr ", " "\n\n" | grep -qx "$jail" || { echo "jail $jail is not active (have: $jails)"; exit 1; }
done
# The panel jail reads a log file that must exist, and its filter must match
# the exact line the panel writes for a failed login.
test -f /var/lib/rayxo/storage/logs/auth.log || { echo "panel auth.log is missing"; exit 1; }
sample="[2026-01-02 03:04:05] Failed panel login for \"admin\" from 203.0.113.7"
fail2ban-regex "$sample" /etc/fail2ban/filter.d/rayxo-panel.conf | grep -qE "[1-9][0-9]* matched" \
    || { echo "the rayxo-panel filter did not match the panel log line"; exit 1; }
# The WordPress jail reads the sign-ins every website logs (Nginx picks them
# out with $rayxo_wordpress_login); its filter counts a failed sign-in (200),
# never a good one (302).
test -f /var/log/rayxo/wordpress-login.log || { echo "wordpress-login.log is missing"; exit 1; }
nginx -T 2>/dev/null | grep -q "rayxo_wordpress_login" || { echo "nginx has no \$rayxo_wordpress_login map"; exit 1; }
wp_log=$(mktemp)
printf "%s\n" \
    "203.0.113.7 - - [01/Dec/2026:03:04:05 +0700] \"POST /wp-login.php HTTP/1.1\" 200 4521 \"-\" \"Mozilla/5.0\"" \
    "203.0.113.7 - - [01/Dec/2026:03:04:06 +0700] \"POST /xmlrpc.php HTTP/1.1\" 200 412 \"-\" \"curl/8.5\"" \
    "203.0.113.8 - - [01/Dec/2026:03:04:07 +0700] \"POST /wp-login.php HTTP/1.1\" 302 0 \"-\" \"Mozilla/5.0\"" >"$wp_log"
fail2ban-regex "$wp_log" /etc/fail2ban/filter.d/rayxo-wordpress.conf | grep -qE "Lines: 3 lines, 0 ignored, 2 matched" \
    || { echo "the rayxo-wordpress filter did not match exactly the failed sign-ins"; fail2ban-regex "$wp_log" /etc/fail2ban/filter.d/rayxo-wordpress.conf; exit 1; }
rm -f "$wp_log"
# These jails watch services whose systemd unit differs from the one the stock
# jails name, so their journalmatch must be overridden or they silently see
# nothing. pure-ftpd runs as pure-ftpd-mysql; postfix smtpd runs under
# postfix@-.service. And they may only go by what the journal fills in itself:
# any user can write there as "sshd" and have someone else blocked.
fail2ban-client get sshd journalmatch | grep -q "_SYSTEMD_UNIT=ssh.service _UID=0" \
    || { echo "the sshd jail does not match ssh.service"; exit 1; }
fail2ban-client get pure-ftpd journalmatch | grep -q "_SYSTEMD_UNIT=pure-ftpd-mysql.service" \
    || { echo "the pure-ftpd jail does not match the pure-ftpd-mysql unit"; exit 1; }
for jail in $(fail2ban-client status | sed -n "s/.*Jail list:[[:space:]]*//p" | tr -d ,); do
    ! fail2ban-client get "$jail" journalmatch | grep -E "_COMM=|SYSLOG_IDENTIFIER=" \
        || { echo "the $jail jail reads lines any user can write"; exit 1; }
done
fail2ban-client get postfix-sasl journalmatch | grep -q "postfix@-.service" \
    || { echo "the postfix-sasl jail does not match the postfix@-.service unit"; exit 1; }
echo "    fail2ban active; jails: $jails"
' || die "fail2ban is not set up as expected"

# Node.js 22 LTS is installed for accounts' Node.js apps, and the http-level
# WebSocket upgrade map the per-domain vhosts rely on is present.
step "Node.js 22 is installed and the WebSocket upgrade map is present"
as_root bash -c '
set -e
command -v node >/dev/null || { echo "node is not installed"; exit 1; }
major=$(node --version | sed -E "s/^v([0-9]+).*/\1/")
[ "$major" = "22" ] || { echo "expected Node.js 22, got $(node --version)"; exit 1; }
grep -q "map \$http_upgrade \$connection_upgrade" /etc/nginx/conf.d/rayxo-sites.conf \
    || { echo "the \$connection_upgrade map is missing from rayxo-sites.conf"; exit 1; }
echo "    node $(node --version); connection_upgrade map present"
' || die "Node.js is not set up as expected"

# Python is installed for accounts' Python apps: python3 -m venv makes a
# virtualenv with pip in it. No C compiler comes along: build-essential, which
# python3-pip recommends, is left out on purpose.
step "Python makes a virtualenv with pip, without a C compiler"
as_root bash -c '
set -e
for package in python3-venv python3-pip python3-dev; do
    dpkg-query -W -f="\${Status}" "$package" 2>/dev/null | grep -q "ok installed" || { echo "$package is not installed"; exit 1; }
done
if dpkg-query -W -f="\${Status}" build-essential 2>/dev/null | grep -q "ok installed"; then
    echo "build-essential is installed, but RAYXO leaves the C compiler out"
    exit 1
fi
dir=$(mktemp -d)
trap "rm -rf \"$dir\"" EXIT
/usr/bin/python3 -m venv "$dir/venv" || { echo "python3 -m venv failed"; exit 1; }
pip=$("$dir/venv/bin/python3" -m pip --version) || { echo "the virtualenv has no pip"; exit 1; }
echo "    $(/usr/bin/python3 --version); in a virtualenv: ${pip%% from *}"
' || die "Python is not set up as expected"

# Composer is installed for accounts in /usr/local/bin, which every account's
# jail mounts read-only. It is run as an account runs it, by its own name, so
# its "#!/usr/bin/env php" line has to find PHP.
step "Composer is installed for hosting accounts"
as_root bash -c '
set -e
[ -x /usr/local/bin/composer ] || { echo "composer is not installed in /usr/local/bin"; exit 1; }
version=$(COMPOSER_ALLOW_SUPERUSER=1 /usr/local/bin/composer --version --no-interaction 2>/dev/null | head -n 1)
case "$version" in
    "Composer version 2."*) ;;
    *) echo "composer does not run as expected: ${version:-no output}"; exit 1 ;;
esac
echo "    $version"
' || die "Composer is not set up as expected"

# WP-CLI is installed in /usr/local/bin too, for the panel's WordPress manager
# (which runs it as each account with the domain's PHP) and for accounts over
# SSH. It must be the release setup.sh pins.
step "WP-CLI is installed for the WordPress manager"
as_root bash -c '
set -e
[ -x /usr/local/bin/wp ] || { echo "wp is not installed in /usr/local/bin"; exit 1; }
pinned=$(sed -n "s/^readonly WP_CLI_VERSION=\"\(.*\)\"$/\1/p" /usr/local/rayxo/current/setup.sh 2>/dev/null || true)
version=$(/usr/bin/php8.4 /usr/local/bin/wp --version --allow-root 2>/dev/null | head -n 1)
case "$version" in
    "WP-CLI 2."*) ;;
    *) echo "wp does not run as expected: ${version:-no output}"; exit 1 ;;
esac
if [ -n "$pinned" ] && [ "$version" != "WP-CLI $pinned" ]; then
    echo "wp is $version, setup.sh pins $pinned"
    exit 1
fi
echo "    $version"
' || die "WP-CLI is not set up as expected"

# nftables is installed, but the managed firewall is off on a fresh install:
# no inet rayxo table exists until the admin turns it on from the panel.
step "nftables is installed and the managed firewall is off by default"
as_root bash -c '
set -e
command -v nft >/dev/null || { echo "nft is not installed"; exit 1; }
if nft list table inet rayxo >/dev/null 2>&1; then
    echo "the managed firewall (inet rayxo) should be off on a fresh install"
    exit 1
fi
echo "    nft installed; inet rayxo absent (firewall off)"
' || die "the firewall default is not as expected"

# With the options it was installed with, as an admin would type them again.
step "the panel moves to a new server with its websites and certificates"
as_root bash "$remote_dir/restore-system.sh" "$remote_dir/setup.sh" "${setup_options[@]}" ||
    die "websites did not come back after setup.sh --restore-system"

step "a deleted account comes back from its backup with everything it set up"
as_root bash "$remote_dir/account-backup.sh" || die "an account made again from its backup is not as it was"

step "the panel's times stay when the server's time zone changes"
as_root bash "$remote_dir/panel-times.sh" || die "the panel's times are not kept in UTC"

step "protected folders ask for their login in front of an app"
as_root bash "$remote_dir/app-folders.sh" || die "a protected folder is open through the app"

step "websites behind Cloudflare see their visitors' own addresses"
as_root bash "$remote_dir/cloudflare.sh" || die "the address of a visitor through Cloudflare is wrong, or can be made up"

step "the panel says how an app is really doing"
as_root bash "$remote_dir/app-state.sh" || die "the panel does not see that an app stopped, or runs again"

step "a queue worker and Reverb of a Laravel app run in the background"
as_root bash "$remote_dir/workers.sh" || die "a background process does not run, restart or stop as it should"

step "the panel tells what became of an email, and ~/.forward starts no program"
as_root bash "$remote_dir/mail-trace.sh" || die "email is not traced, or a ~/.forward starts programs"

step "CrowdSec, the malware check and Lynis do what the panel says"
as_root bash "$remote_dir/security-tools.sh" || die "a security tool does not work as expected"

step "Apache's own PHP module stays off the server"
as_root bash "$remote_dir/mod-php.sh" "$remote_dir/setup.sh" "${setup_options[@]}" ||
    die "Apache's own PHP module is not kept off the server"

# A library update must never restart the network: once, needrestart
# restarted systemd-networkd after an openssl update, and it dropped a route
# that was not in its configuration and cut the server off. Give libssl and
# libcrypto new inodes as an update does, and let needrestart restart what
# still runs the old ones: nginx must restart, systemd-networkd must not.
# Last, as it restarts most services.
step "a library update restarts services but not the network"
as_root bash -c '
set -e
test -f /etc/needrestart/conf.d/rayxo.conf || { echo "/etc/needrestart/conf.d/rayxo.conf is missing"; exit 1; }
if ! command -v needrestart >/dev/null; then
    echo "    needrestart is not installed; skipped"
    exit 0
fi
network_pid=$(systemctl show -p MainPID --value systemd-networkd)
nginx_pid=$(systemctl show -p MainPID --value nginx)
for lib in /usr/lib/*-linux-gnu/libssl.so.3 /usr/lib/*-linux-gnu/libcrypto.so.3; do
    cp -p "$lib" "$lib.rayxo-test"
    mv -f "$lib.rayxo-test" "$lib"
done
out=$(needrestart -r a 2>&1) || { echo "$out"; exit 1; }
printf "%s\n" "$out" | sed -n "/Service restarts being deferred/,/^\$/p" | grep -q "systemd-networkd.service" \
    || { echo "needrestart did not defer systemd-networkd:"; echo "$out"; exit 1; }
[ "$(systemctl show -p MainPID --value systemd-networkd)" = "$network_pid" ] || { echo "systemd-networkd was restarted"; exit 1; }
[ "$(systemctl show -p MainPID --value nginx)" != "$nginx_pid" ] || { echo "nginx was not restarted, so needrestart did nothing:"; echo "$out"; exit 1; }
for service in nginx php8.4-fpm mariadb; do
    systemctl is-active --quiet "$service" || { echo "$service did not come back after the restart"; exit 1; }
done
echo "    nginx restarted; systemd-networkd deferred"
' || die "a library update would restart the network"

expect_no_error_told
passed=1
step "Passed: a clean install works end to end"
