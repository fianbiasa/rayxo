#!/usr/bin/env bash
#
# What became of an email, from the mail server's log to the panel, as root
# on a server with RAYXO (installer/test-in-vm.sh runs it):
#
# 1. an email of a Linux user is traced to that user, delivered or not;
# 2. what another user writes to the journal as Postfix is not believed;
# 3. an address that holds a piece of a log line is an address, whatever it
#    says, and costs nobody bandwidth;
# 4. a ~/.forward passes email on to an address, but starts no program and
#    writes no file: that would be outside the account's jail.

set -Eeuo pipefail

LOGIN=rayxomailtest
rayxo=/usr/local/rayxo/bin/rayxo
host="$(postconf -h myhostname)"

remove() {
    userdel --remove "$LOGIN" >/dev/null 2>&1 || true
    rm -f "/var/mail/$LOGIN"
}
trap remove EXIT

fail() {
    echo "$*"
    exit 1
}

command -v jq >/dev/null || DEBIAN_FRONTEND=noninteractive apt-get install -y -q jq >/dev/null || fail "jq cannot be installed"

remove
useradd --create-home "$LOGIN"

# send <subject> <forward>: an email of the user to itself.
send() {
    if [[ -n "$2" ]]; then
        printf '%s\n' "$2" >"/home/$LOGIN/.forward"
        chown "$LOGIN:" "/home/$LOGIN/.forward"
    else
        rm -f "/home/$LOGIN/.forward"
    fi
    printf 'Subject: %s\nMessage-ID: <%s.%s@%s>\n\ntest\n' "$1" "$1" "$$" "$host" |
        runuser -u "$LOGIN" -- /usr/sbin/sendmail "$LOGIN@$host"
}

# outcome <subject>: what the agent says became of it, each recipient's. An
# email that a ~/.forward passes on is another one, of no user.
outcome() {
    "$rayxo" call mail.trace '{"days":1}' | jq -r --arg id "<$1.$$@$host>" \
        '.messages[] | select(.message_id == $id and .user != "") | .user as $user | .deliveries[] | "\($user) \(.status)"' | sort -u
}

# expect <subject> <outcome>
expect() {
    local got=""
    for _ in $(seq 1 30); do
        got="$(outcome "$1")"
        [[ "$got" != "$2" ]] || return 0
        sleep 1
    done
    journalctl -u 'postfix*' --since=-2min -o cat --no-pager | tail -n 20
    fail "the email \"$1\" should be \"$2\", but is \"$got\""
}

runuser -u nobody -- logger -t postfix/qmgr "FFFF125309: from=<forged@example.com>, size=1, nrcpt=1 (queue active)"
runuser -u nobody -- logger -t postfix/smtp "FFFF125309: to=<forged@example.org>, relay=none, delay=0, delays=0/0/0/0, dsn=2.0.0, status=sent (250 OK)"

send plain ""
expect plain "$LOGIN sent"
[[ "$("$rayxo" call mail.trace '{"days":1}')" != *forged@example* ]] || fail "the trace believes what any user writes to the journal"
echo "    an email is traced to who sent it; a forged line is not"

# With quotes the part before the @ may hold anything. The first sender says
# that the email is huge; the second, on the service for mailboxes, that a
# mailbox signed in and sent it.
[[ "$(postconf -h enable_long_queue_ids)" == yes ]] || fail "Postfix uses its queue IDs again for other emails"
python3 - "$LOGIN@$host" "quoted.$$@$host" <<'PYTHON' || fail "Postfix does not take the emails of the test"
import smtplib, ssl, sys

to, message_id = sys.argv[1:]
# A sender of a domain that is not here is rewritten before it is logged.
host = to.split("@")[1]

with smtplib.SMTP("127.0.0.1", 25) as smtp:
    smtp.ehlo("test.example.com")
    assert smtp.docmd(f'MAIL FROM:<"x>, size=9223372036854775807, nrcpt="@{host}>')[0] == 250
    assert smtp.docmd(f"RCPT TO:<{to}>")[0] == 250
    assert smtp.data(f"Subject: quoted\r\nMessage-ID: <{message_id}>\r\n\r\ntest\r\n")[0] == 250

context = ssl._create_unverified_context()
with smtplib.SMTP_SSL("127.0.0.1", 465, context=context) as smtp:
    smtp.ehlo("test.example.com")
    smtp.docmd('MAIL FROM:<"q: Sender address rejected: not owned by user forged@example.com; from=<a@example.com> to=<b@example.com> "@example.com>')
    assert smtp.docmd(f"RCPT TO:<{to}>")[0] >= 500
PYTHON
for _ in $(seq 1 30); do
    quoted="$("$rayxo" call mail.trace '{"days":1}' | jq -c --arg id "<quoted.$$@$host>" '.messages[] | select(.message_id == $id and (.deliveries | length) > 0) | [.sender, .size < 100000, .deliveries[0].status]')"
    [[ -z "$quoted" ]] || break
    sleep 1
done
[[ "$quoted" == '["\"x>, size=9223372036854775807, nrcpt=\"@'"$host"'",true,"sent"]' ]] || fail "the email with a sender in quotes is \"$quoted\""
[[ "$(journalctl -u 'postfix*' --since=-5min -o cat --no-pager)" == *"not owned by user forged@example.com"* ]] || fail "Postfix did not write the forged refusal"
"$rayxo" call mail.trace '{"days":1}' | jq -e '[.messages[] | select(.login == "forged@example.com")] == []' >/dev/null || fail "the trace believes a sender that says who signed in"
echo "    an address that looks like a log line is only an address"

send address root
expect address "$LOGIN sent"

send program "\"|/usr/bin/touch /home/$LOGIN/started\""
expect program "$LOGIN bounced"
send file "/home/$LOGIN/written"
expect file "$LOGIN bounced"
[[ ! -e "/home/$LOGIN/started" && ! -e "/home/$LOGIN/written" ]] || fail "a ~/.forward reached a program or a file"
echo "    a ~/.forward leads to addresses only"

(cd /usr/local/rayxo/current/panel && runuser -u rayxo -- env HOME=/tmp php8.4 artisan rayxo:collect-mail-trace --no-ansi >/dev/null)
kept="$(mariadb -N rayxo -e "
    SELECT d.status FROM mail_messages m JOIN mail_deliveries d ON d.mail_message_id = m.id
    WHERE m.message_id = '<program.$$@$host>' AND m.username = '$LOGIN'")"
[[ "$kept" == bounced ]] || fail "the panel does not have the email: \"$kept\""
echo "    the panel keeps what became of it"

# The bandwidth of mail comes from the journal too: Ubuntu's server image has
# no rsyslog everywhere, and without it there is no /var/log/mail.log.
"$rayxo" call usage.bandwidth '{}' | jq -e '.cursor.journal.journal | startswith("s=")' >/dev/null ||
    fail "the bandwidth of mail is not counted from the journal"
