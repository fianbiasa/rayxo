#!/usr/bin/env bash
#
# A website behind Cloudflare's proxy sees its visitors' own addresses, as root
# on a server with RAYXO (installer/test-in-vm.sh runs it): PHP, .htaccess, the
# access log and a Node.js app get the address Cloudflare names, over IPv6
# too. Nobody else can name an address, and a WordPress sign-in is still only
# logged for fail2ban when it does not come through Cloudflare.
#
# The requests come from addresses of Cloudflare and of a visitor that this
# script puts on the loopback interface for as long as it runs. The account it
# makes is removed at the end.

set -Eeuo pipefail

ACCOUNT=cfvisitors
DOMAIN=cfvisitors.example
HOME_DIR="/home/$ACCOUNT/domains/$DOMAIN/public_html"
ACCESS_LOG="/var/log/rayxo/domains/$DOMAIN.access.log"
LOGIN_LOG=/var/log/rayxo/wordpress-login.log

CLOUDFLARE=173.245.48.10
CLOUDFLARE6=2400:cb00::10
VISITOR=203.0.113.9
DIRECT=198.51.100.7

fail() {
    echo "$*"
    exit 1
}

# panel CODE: runs PHP in the panel. $wait() waits for its tasks and fails on
# one that failed. One look is not enough: a task that ends queues the next
# (the website of a new account), and in between there is none.
panel() {
    (cd /usr/local/rayxo/current/panel && runuser -u rayxo -- env HOME=/tmp php8.4 artisan tinker --execute='
        $admin = App\Models\User::query()->where("role", "admin")->orderBy("id")->first();
        $started = now()->subSecond();
        $wait = function () use ($started) {
            for ($i = $idle = 0; $i < 90 && $idle < 2; $i++) {
                $idle = App\Models\Task::whereIn("status", ["queued", "running"])->exists() ? 0 : $idle + 1;
                sleep(1);
            }
            foreach (App\Models\Task::where("status", "failed")->where("created_at", ">=", $started)->where("action", "not like", "mail.ssl%")->get() as $task) echo "FAILED ", $task->action, ": ", $task->error, "\n";
        };
        '"$1")
}

cleanup() {
    ip address del "$CLOUDFLARE/32" dev lo 2>/dev/null || true
    ip address del "$DIRECT/32" dev lo 2>/dev/null || true
    ip -6 address del "$CLOUDFLARE6/128" dev lo 2>/dev/null || true
    panel '$account = App\Models\User::firstWhere("username", "'"$ACCOUNT"'"); if ($account) { app(App\Services\AccountService::class)->delete($account, $admin); $wait(); }' || true
}
trap cleanup EXIT

ip address add "$CLOUDFLARE/32" dev lo
ip address add "$DIRECT/32" dev lo

output="$(panel '
    app(App\Services\AccountService::class)->create(["username" => "'"$ACCOUNT"'", "name" => "Cloudflare visitors", "email" => "cfvisitors@example.test", "password" => Illuminate\Support\Str::password(24), "package_id" => null, "domain" => "'"$DOMAIN"'"], $admin);
    $wait();')"
[[ "$output" != *FAILED* ]] || fail "$output"

printf '<?php echo $_SERVER["REMOTE_ADDR"];\n' >"$HOME_DIR/address.php"
mkdir "$HOME_DIR/closed"
printf 'open' >"$HOME_DIR/closed/page.php"
printf '<RequireAll>\nRequire all granted\nRequire not ip %s\n</RequireAll>\n' "$VISITOR" >"$HOME_DIR/closed/.htaccess"
chown -R "$ACCOUNT:$ACCOUNT" "$HOME_DIR/address.php" "$HOME_DIR/closed"

# ask FROM ADDRESS [curl options]: the answer to a request from FROM.
ask() {
    local from="$1" address="$2" to=127.0.0.1
    shift 2
    [[ "$from" != *:* ]] || to='[::1]'
    curl -s -m 10 -w ' %{http_code}' --interface "$from" --resolve "$DOMAIN:80:$to" "$@" "http://$DOMAIN$address"
}

# expect WANT WHAT FROM ADDRESS [curl options]
expect() {
    local want="$1" what="$2" got
    shift 2
    got="$(ask "$@")" || true
    [[ "$got" == "$want" ]] || fail "$what: '$got', not '$want'"
}

named=(-H "CF-Connecting-IP: $VISITOR" -H "X-Forwarded-For: 192.0.2.1, $VISITOR")

expect "$VISITOR 200" "PHP, through Cloudflare" "$CLOUDFLARE" /address.php "${named[@]}"
expect "$CLOUDFLARE 200" "PHP, from Cloudflare without a visitor" "$CLOUDFLARE" /address.php
expect "2001:db8::9 200" "PHP, an IPv6 visitor" "$CLOUDFLARE" /address.php -H 'CF-Connecting-IP: 2001:db8::9'
expect "$DIRECT 200" "PHP, a visitor who names another address" "$DIRECT" /address.php "${named[@]}"

if grep -q . /proc/net/if_inet6 2>/dev/null; then
    ip -6 address add "$CLOUDFLARE6/128" dev lo nodad
    expect "$VISITOR 200" "PHP, through Cloudflare over IPv6" "$CLOUDFLARE6" /address.php "${named[@]}"
fi

[[ "$(ask "$CLOUDFLARE" /closed/page.php "${named[@]}")" == *' 403' ]] || fail ".htaccess lets a refused visitor in through Cloudflare"
expect "open 200" ".htaccess, another visitor through Cloudflare" "$CLOUDFLARE" /closed/page.php -H "CF-Connecting-IP: 203.0.113.10"
expect "open 200" ".htaccess, a visitor who names the refused address" "$DIRECT" /closed/page.php "${named[@]}"

ask "$CLOUDFLARE" '/address.php?log=proxied' "${named[@]}" >/dev/null
ask "$DIRECT" '/address.php?log=direct' "${named[@]}" >/dev/null
ask "$CLOUDFLARE" '/wp-login.php?log=proxied' "${named[@]}" -X POST >/dev/null
ask "$DIRECT" '/wp-login.php?log=direct' "${named[@]}" -X POST >/dev/null
sleep 1

grep -q "^$VISITOR .*log=proxied" "$ACCESS_LOG" || fail "the access log does not have the visitor's address: $(tail -3 "$ACCESS_LOG")"
grep -q "^$DIRECT .*log=direct" "$ACCESS_LOG" || fail "the access log has an address a visitor made up: $(tail -3 "$ACCESS_LOG")"
grep -q "^$DIRECT .*wp-login.php?log=direct" "$LOGIN_LOG" || fail "a WordPress sign-in is not logged for fail2ban"
! grep -q "wp-login.php?log=proxied" "$LOGIN_LOG" || fail "a WordPress sign-in through Cloudflare is logged for fail2ban"

# An app gets the address from Nginx itself, without Apache in between.
cat >"$HOME_DIR/server.js" <<'JS'
require('http').createServer((request, response) => {
    response.end(request.headers['x-real-ip'] + ' ' + request.headers['x-forwarded-for'].split(', ').pop());
}).listen(process.env.PORT);
JS
chown "$ACCOUNT:$ACCOUNT" "$HOME_DIR/server.js"

output="$(panel '
    app(App\Services\NodeAppService::class)->enable(App\Models\Domain::firstWhere("name", "'"$DOMAIN"'"), "server.js", [], $admin);
    $wait();')"
[[ "$output" != *FAILED* ]] || fail "$output"

expect "$VISITOR $VISITOR 200" "a Node.js app, through Cloudflare" "$CLOUDFLARE" / "${named[@]}"
expect "$DIRECT $DIRECT 200" "a Node.js app, a visitor who names another address" "$DIRECT" / "${named[@]}"

echo "websites behind Cloudflare see their visitors' own addresses"
