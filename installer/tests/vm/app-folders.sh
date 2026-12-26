#!/usr/bin/env bash
#
# A protected folder asks for its login in front of a Node.js app too, as root
# on a server with RAYXO (installer/test-in-vm.sh runs it): Nginx takes the
# configuration, no spelling of the address reaches the app without the login,
# and the rest of the app stays open.
#
# The account it makes is removed at the end.

set -Eeuo pipefail

ACCOUNT=appfolders
DOMAIN=appfolders.example
HOME_DIR="/home/$ACCOUNT/domains/$DOMAIN/public_html"

work="$(mktemp -d)"
chmod 0755 "$work"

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
    rm -rf "$work"
    panel '$account = App\Models\User::firstWhere("username", "'"$ACCOUNT"'"); if ($account) { app(App\Services\AccountService::class)->delete($account, $admin); $wait(); }' || true
}
trap cleanup EXIT

password="$(head -c 24 /dev/urandom | base64 | tr -d '/+=')"
printf '%s' "$password" >"$work/password"
chmod 0644 "$work/password"

output="$(panel '
    app(App\Services\AccountService::class)->create(["username" => "'"$ACCOUNT"'", "name" => "App folders", "email" => "appfolders@example.test", "password" => Illuminate\Support\Str::password(24), "package_id" => null, "domain" => "'"$DOMAIN"'"], $admin);
    $wait();')"
[[ "$output" != *FAILED* ]] || fail "$output"

# Reads an address the way Express and others do: in any case, a backslash as
# a slash, and "." and ".." resolved.
cat >"$HOME_DIR/server.js" <<'JS'
require('http').createServer((request, response) => {
    let path = '?';
    try {
        path = new URL(decodeURIComponent(request.url).replace(/\/+/g, '/'), 'http://app').pathname.toLowerCase();
    } catch {}
    response.end(/^\/admin(\/|$)/.test(path) ? 'SECRET' : 'open');
}).listen(process.env.PORT);
JS
chown "$ACCOUNT:$ACCOUNT" "$HOME_DIR/server.js"

output="$(panel '
    $domain = App\Models\Domain::firstWhere("name", "'"$DOMAIN"'");
    app(App\Services\NodeAppService::class)->enable($domain, "server.js", [], $admin);
    $wait();
    $settings = app(App\Services\WebSettingsService::class);
    $settings->addLogin($settings->protectDirectory($domain->refresh(), "/admin", "Test", $admin), "guest", file_get_contents("'"$work"'/password"), $admin);
    $wait();
    echo "domain ", $domain->refresh()->status->value;')"
[[ "$output" != *FAILED* && "$output" == *"domain active"* ]] || fail "$output"

# ask ADDRESS [curl options]: the app's answer and the status.
ask() {
    local address="$1"
    shift
    curl -s -m 10 --path-as-is -w ' %{http_code}' --resolve "$DOMAIN:80:127.0.0.1" "$@" "http://$DOMAIN$address"
}

for address in / /administrator /admin.json; do
    [[ "$(ask "$address")" == "open 200" ]] || fail "$address is not open: $(ask "$address")"
done

for address in /admin /admin/ /admin/x '/admin?x=1' /Admin /ADMIN/x //admin /./admin /x/../admin /x/..%2fadmin /%61dmin /admin%2fx '/x\..\admin' '/admin%5cx'; do
    answer="$(ask "$address")"
    [[ "$answer" != *SECRET* && "$answer" =~ \ (400|401)$ ]] || fail "$address reached the app without a login: $answer"
done

[[ "$(ask /admin/x -u guest:wrong)" != *SECRET* ]] || fail "a wrong password reached the app"
[[ "$(ask /admin/x -u "guest:$password")" == "SECRET 200" ]] || fail "the login does not work: $(ask /admin/x -u "guest:$password")"

echo "a protected folder asks for its login in front of an app"
