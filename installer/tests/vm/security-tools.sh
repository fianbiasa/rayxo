#!/bin/bash
# The security tools on a real server: CrowdSec blocks who attacks and nobody
# else, the malware check finds a shell and its file moves safely, and Lynis
# reports. Run as root on a server with RAYXO; it turns the tools on and off.
#
# A visitor is played by a network namespace with an address of its own,
# which reaches this server's Nginx over a pair of virtual cables.
set -euo pipefail

rayxo=/usr/local/rayxo/bin/rayxo
visitor=198.51.100.7
gateway=198.51.100.1
log=/var/log/rayxo/domains/security-test.example.access.log
home=/home/rayxosectest
whitelist_before=""
forge=""

fail() { echo "FAILED: $*" >&2; exit 1; }
say() { echo "    $*"; }
call() { "$rayxo" call "$@"; }

cleanup() {
    ip netns delete rayxosec 2>/dev/null || true
    ip link delete rayxosec0 2>/dev/null || true
    rm -f "$log"
    rm -rf "$home" /root/rayxo-sectest-outside ${forge:+"$forge"}
    [[ -z "$whitelist_before" ]] || call bfm.whitelist "{\"ips\":$whitelist_before}" >/dev/null || true
}
trap cleanup EXIT

# wait_for <seconds> <what> <command...>: until the command succeeds.
wait_for() {
    local left=$1 what=$2
    shift 2
    until "$@"; do
        ((left -= 2)) || true
        ((left > 0)) || fail "$what"
        sleep 2
    done
}

job_done() { call security.job | jq -e '.job.running == false' >/dev/null; }

turn_on() {
    call security.start "{\"tool\":\"$1\"}" >/dev/null || fail "$1 could not be turned on"
    wait_for 300 "turning $1 on took too long" job_done
    call security.job | jq -e '.job.exit_code == 0' >/dev/null || { call security.job; fail "$1 was not turned on"; }
}

reachable() { ip netns exec rayxosec curl -s -o /dev/null --max-time 3 "http://$gateway/"; }
unreachable() { ! reachable; }

blocked() { call crowdsec.status | jq -e --arg ip "$1" '.blocked | any(.address == $ip)' >/dev/null; }

# visit <address> <path> [status]: one line in the website's log.
visit() {
    printf '%s - - [%s] "GET %s HTTP/1.1" %s 153 "-" "Mozilla/5.0"\n' \
        "$1" "$(date '+%d/%b/%Y:%H:%M:%S %z')" "$2" "${3:-404}" >>"$log"
}

# attack <address>: asks for files that hold secrets.
attack() {
    local name
    for name in $(grep -v '^#' /var/lib/crowdsec/data/sensitive_data.txt | sed 's|^/*|/|' | head -n 12); do
        visit "$1" "$name"
    done
}

command -v jq >/dev/null || DEBIAN_FRONTEND=noninteractive apt-get install -y -q jq >/dev/null || fail "jq cannot be installed"

# --- CrowdSec ---------------------------------------------------------------

# A server that is tested is not worth a registration with CrowdSec. The
# distribution's way to say so is a file with only a comment.
if [[ ! -e /etc/crowdsec/online_api_credentials.yaml ]]; then
    install -d -m 0755 /etc/crowdsec
    echo '# no thanks' >/etc/crowdsec/online_api_credentials.yaml
fi

turn_on crowdsec
call crowdsec.status | jq -e '.enabled and .running' >/dev/null || fail "CrowdSec does not run"
ss -ltnH 'sport = :983' | grep -q '127.0.0.1:983' || fail "CrowdSec's API is not on 127.0.0.1:983"
systemctl is-active --quiet apache2 || fail "Apache stopped"
nft list table ip rayxo_crowdsec >/dev/null || fail "the firewall table is missing"
nft list table ip6 rayxo_crowdsec6 >/dev/null || fail "the firewall table for IPv6 is missing"
# With one of its keys an account could have anyone blocked.
readable=$(runuser -u nobody -- find /etc/crowdsec /var/lib/crowdsec -type f -readable \( -path '/etc/*' -o -name '*.db*' \) 2>/dev/null | head -n 3 || true)
[[ -z "$readable" ]] || fail "accounts can read $readable"
say "CrowdSec runs next to Apache, with its keys out of reach of the accounts"

# What an earlier run of this test left would look like a result.
for address in "$visitor" 162.158.1.1 203.0.113.20 203.0.113.30 203.0.113.40 203.0.113.50 203.0.113.60 203.0.113.61 203.0.113.62 203.0.113.63; do
    cscli decisions delete --ip "$address" >/dev/null 2>&1 || true
    fail2ban-client unban "$address" >/dev/null 2>&1 || true
done

ip netns add rayxosec
ip link add rayxosec0 type veth peer name rayxosec1 netns rayxosec
ip address add "$gateway/24" dev rayxosec0
ip link set rayxosec0 up
ip -n rayxosec address add "$visitor/24" dev rayxosec1
ip -n rayxosec link set rayxosec1 up
wait_for 30 "the visitor cannot reach the server at all" reachable

whitelist_before=$(call bfm.status | jq -c '.whitelist')

# Many missing pages at once: a website that was moved, or a search engine.
for n in $(seq 1 60); do visit 203.0.113.20 "/old-page-$n"; done
# The same attack from Cloudflare, behind which many visitors are.
attack 162.158.1.1
attack "$visitor"

wait_for 60 "an attacker was not blocked" blocked "$visitor"
wait_for 30 "a blocked attacker still reaches the server" unreachable
! blocked 203.0.113.20 || fail "a visitor who met missing pages was blocked"
! blocked 162.158.1.1 || fail "Cloudflare was blocked"
ping -c 1 -W 3 "$visitor" >/dev/null || fail "the server cannot reach a blocked address itself"
say "an attacker is blocked; an unlucky visitor and Cloudflare are not"

# The rule whose list the package names wrongly.
for n in 1 2 3 4 5 6; do visit 203.0.113.30 "/download?file=../../../../etc/passwd&n=$n"; done
wait_for 60 "looking for files outside the website was not noticed" blocked 203.0.113.30

call bfm.unban "{\"ip\":\"$visitor\"}" >/dev/null
wait_for 30 "an unblocked address stays blocked" reachable
say "unblocking works"

# Any user can write to the journal as "sshd", also from a program with that
# name, and must not get anyone blocked with it. Real failed sign-ins, which
# come after, are noticed by both. They go at once, before the first block.
forge=$(mktemp -d)
chmod 0755 "$forge"
cp /usr/bin/logger "$forge/sshd"
for n in 1 2 3 4 5 6 7 8; do
    runuser -u nobody -- logger -t sshd "Failed password for invalid user test$n from 203.0.113.60 port 4000$n ssh2"
    runuser -u nobody -- "$forge/sshd" -t sshd "Failed password for invalid user test$n from 203.0.113.61 port 4000$n ssh2"
    runuser -u nobody -- logger -t pure-ftpd "(?@203.0.113.62) [WARNING] Authentication failed for user [test$n]"
    runuser -u nobody -- logger -t postfix/submission/smtpd "warning: unknown[203.0.113.63]: SASL PLAIN authentication failed: UGFzc3dvcmQ6, sasl_username=test$n"
done
for n in 1 2 3 4 5 6 7 8; do
    ip netns exec rayxosec ssh -n -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
        -o ConnectTimeout=10 "nobody-here-$n@$gateway" true >/dev/null 2>&1 &
    ip netns exec rayxosec curl -sk --ssl --max-time 20 -u "nobody-here-$n:wrong" "ftp://$gateway/" >/dev/null 2>&1 &
    ip netns exec rayxosec curl -sk --max-time 20 -u "nobody-here-$n:wrong" --mail-from a@b.example --mail-rcpt c@d.example \
        -T /dev/null "smtps://$gateway:465/" >/dev/null 2>&1 &
done
wait
banned() { fail2ban-client get "$1" banip | grep -qwF "$2"; }
wait_for 60 "CrowdSec does not notice failed SSH sign-ins" blocked "$visitor"
wait_for 60 "fail2ban does not notice failed SSH sign-ins" banned sshd "$visitor"
wait_for 60 "fail2ban does not notice failed FTP sign-ins" banned pure-ftpd "$visitor"
wait_for 60 "fail2ban does not notice failed sign-ins of mailboxes" banned postfix-sasl "$visitor"
for address in 203.0.113.60 203.0.113.61; do
    ! blocked "$address" || fail "an account had $address blocked by CrowdSec"
    ! banned sshd "$address" || fail "an account had $address blocked by fail2ban"
done
! banned pure-ftpd 203.0.113.62 || fail "an account had an address blocked by fail2ban with FTP"
! banned postfix-sasl 203.0.113.63 || fail "an account had an address blocked by fail2ban with email"
call bfm.unban "{\"ip\":\"$visitor\"}" >/dev/null
! banned sshd "$visitor" && ! banned pure-ftpd "$visitor" && ! banned postfix-sasl "$visitor" || fail "fail2ban goes on blocking an unblocked address"
wait_for 30 "an address stays blocked after failed sign-ins" reachable
say "failed sign-ins block an address; what an account writes to the journal blocks nobody"

call bfm.whitelist "$(jq -cn --argjson now "$whitelist_before" --arg ip "$visitor" '{ips: ($now + [$ip] | unique)}')" >/dev/null
# CrowdSec has to have the new whitelist and the log again.
wait_for 60 "CrowdSec does not run after a new whitelist" sh -c 'cscli decisions list >/dev/null 2>&1'
sleep 5
attack "$visitor"
attack 203.0.113.40
wait_for 60 "after a new whitelist nobody is blocked any more" blocked 203.0.113.40
! blocked "$visitor" || fail "an address on the whitelist was blocked"
reachable || fail "an address on the whitelist cannot reach the server"
cscli decisions add --ip "$visitor" --duration 5m >/dev/null 2>&1
sleep 14
reachable || fail "the shared blocklist can block an address on the whitelist"
say "the whitelist of the brute-force protection counts for CrowdSec"

# --- The malware check -------------------------------------------------------

install -d -m 0755 "$home" "$home/public_html"
printf '<?php eval(base64_decode($_POST["x"])); ?>' >"$home/public_html/shell.php"
echo '<?php echo "hello"; ?>' >"$home/public_html/index.php"
# Places to hide: a name that is not text, a path too long for clamscan's
# list, and the mailboxes.
deep=$(printf 'd%.0s' $(seq 200))
deep="$home/public_html/$deep/$deep/$deep/$deep/$deep"
install -d -m 0755 "$deep" "$home/imap/sectest.example"
cp "$home/public_html/shell.php" "$home/public_html/"$'odd\xff.php'
cp "$home/public_html/shell.php" "$deep/shell.php"
cp "$home/public_html/shell.php" "$home/imap/sectest.example/hidden.php"
chown -R nobody: "$home"

check_done() { call malware.status | jq -e '.scan.state == "succeeded" or .scan.state == "failed"' >/dev/null; }

finding() { call malware.status | jq -re --arg path "$home/$1" '.findings[] | select(.path == $path) | .id'; }

call malware.enable >/dev/null || fail "the malware check was not turned on"
wait_for 120 "the malware check took too long" check_done
call malware.status | jq -e '.scan.state == "succeeded" and .signature_count > 1000' >/dev/null || { call malware.status; fail "the malware check failed"; }
id=$(finding public_html/shell.php) || fail "the malware check did not find a PHP shell"
finding imap/sectest.example/hidden.php >/dev/null || fail "a PHP shell is safe among the emails"
call malware.status | jq -e '.findings | any(.signature == "RAYXO.Suspicious.VeryLongPath")' >/dev/null || fail "a PHP shell is safe behind a long path"
odd=$(finding $'public_html/odd\xef\xbf\xbd.php') || fail "a PHP shell is safe behind a name that is not text"
call malware.quarantine "{\"id\":\"$odd\"}" >/dev/null || fail "a file with a name that is not text could not be moved"
[[ ! -e "$home/public_html/"$'odd\xff.php' ]] || fail "the file with a name that is not text is still there"
odd=$(call clamav.quarantine.list | jq -re --arg path "$home/public_html/"$'odd\xef\xbf\xbd.php' '.entries[] | select(.original_path == $path) | .id') ||
    fail "the file with a name that is not text is not in the quarantine"
call clamav.quarantine.restore "{\"id\":\"$odd\"}" >/dev/null || fail "a file with a name that is not text could not be restored"
[[ -e "$home/public_html/"$'odd\xff.php' ]] || fail "a file came back under another name"
[[ -e "$home/public_html/shell.php" ]] || fail "the malware check moved a file by itself"
! call malware.status | grep -q "$home/public_html/index.php" || fail "a clean file was reported"

# The shortest shells, which RAYXO's own signatures are for, in an account that
# was just restored: the check looks at them without waiting for the night.
short="$home/public_html/short"
install -d -m 0755 "$short"
echo '<?php $c = isset($_GET["c"]) ? $_GET["c"] : "id"; system($c);' >"$short/RunsVariableOfRequest.php"
echo '<?php @eval($_POST["p"]);' >"$short/EvalOfRequest.php"
echo '<?= `$_GET[0]` ?>' >"$short/BacktickOfRequest.php"
echo '<?php $_GET["a"]($_GET["b"]);' >"$short/FunctionOfRequest.php"
echo '<?php $file = escapeshellarg($_GET["f"]); system("file $file"); $sql = "SELECT `id` FROM `t` WHERE `a` = $_GET[a]";' >"$short/fine.php"
call malware.scan '{"changed":true}' >/dev/null || fail "the changed files were not checked"
found_short() { check_done && call malware.status | jq -e --arg dir "$short/" '[.findings[] | select(.path | startswith($dir))] | length > 0' >/dev/null; }
wait_for 120 "the check of the changed files took too long" found_short
for shell in RunsVariableOfRequest EvalOfRequest BacktickOfRequest FunctionOfRequest; do
    call malware.status | jq -e --arg path "$short/$shell.php" '.findings | any(.path == $path)' >/dev/null || fail "the short shell $shell was not found"
done
call malware.status | jq -e '.findings | any(.signature | startswith("RAYXO.WebShell."))' >/dev/null || fail "RAYXO's own signatures are not used"
! call malware.status | grep -q "$short/fine.php" || fail "a script that escapes what is sent was reported"
rm -r "$short"

call malware.quarantine "{\"id\":\"$id\"}" >/dev/null || fail "the shell could not be moved to the quarantine"
[[ ! -e "$home/public_html/shell.php" ]] || fail "the shell is still there"
item=$(call clamav.quarantine.list | jq -re --arg path "$home/public_html/shell.php" '.entries[] | select(.original_path == $path) | .id') ||
    fail "the shell is not in the quarantine"

# The account swaps the folder for a link to one of root's.
install -d -m 0755 /root/rayxo-sectest-outside
mv "$home/public_html" "$home/before"
ln -s /root/rayxo-sectest-outside "$home/public_html"
! call clamav.quarantine.restore "{\"id\":\"$item\"}" >/dev/null 2>&1 || fail "a file was restored through a link"
[[ -z "$(ls -A /root/rayxo-sectest-outside)" ]] || fail "a file was written outside the home folder"

rm "$home/public_html"
mv "$home/before" "$home/public_html"
call clamav.quarantine.restore "{\"id\":\"$item\"}" >/dev/null || fail "the file could not be restored"
[[ -e "$home/public_html/shell.php" ]] || fail "the restored file is not there"
call malware.disable >/dev/null
! systemctl is-enabled --quiet rayxo-malware-scan.timer || fail "the nightly check is still on"
say "the malware check finds a shell, and the quarantine stays inside the home folder"

# --- Lynis -------------------------------------------------------------------

turn_on lynis
audited() { call lynis.status | jq -e '.running == false and .report != null' >/dev/null; }
wait_for 400 "the audit took too long" audited
call lynis.status | jq -e '.enabled and .report.score > 0 and .report.tests > 100 and (.report.suggestions | length) > 0' >/dev/null ||
    { call lynis.status; fail "the audit has no result"; }
! systemctl is-enabled --quiet lynis.timer || fail "the package's own daily audit is on as well"
call lynis.disable >/dev/null
say "Lynis gives a score of $(call lynis.status | jq .report.score)"

# --- Off again ---------------------------------------------------------------

cscli decisions add --ip 203.0.113.50 --duration 5m >/dev/null 2>&1
call crowdsec.disable >/dev/null
call crowdsec.status | jq -e '.enabled == false' >/dev/null || fail "CrowdSec is still on"
! nft list table ip rayxo_crowdsec >/dev/null 2>&1 || fail "addresses stay blocked while CrowdSec is off"
systemctl is-active --quiet fail2ban || fail "fail2ban stopped"
say "turned off, CrowdSec blocks nothing any more"

echo "The security tools work"
