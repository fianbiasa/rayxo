#!/usr/bin/env bash
#
# The panel says how a Node.js app is really doing, as root on a server with
# RAYXO (installer/test-in-vm.sh runs it): one that stops with an error keeps
# stopping, with the error; one whose files were put right runs again by
# itself; one that ended is not running.
#
# The account it makes is removed at the end.

set -Eeuo pipefail

ACCOUNT=appstate
DOMAIN=appstate.example
HOME_DIR="/home/$ACCOUNT/domains/$DOMAIN/public_html"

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
    panel '$account = App\Models\User::firstWhere("username", "'"$ACCOUNT"'"); if ($account) { app(App\Services\AccountService::class)->delete($account, $admin); $wait(); }' || true
}
trap cleanup EXIT

# app CODE: puts CODE in the file the app runs.
app() {
    printf '%s\n' "$1" >"$HOME_DIR/server.js"
    chown "$ACCOUNT:$ACCOUNT" "$HOME_DIR/server.js"
}

# expect STATE MESSAGE: waits until the panel says the app is doing so.
expect() {
    local said
    for _ in $(seq 1 15); do
        said="$(panel '
            $state = app(App\Services\AppStateService::class)->of(App\Models\Domain::firstWhere("name", "'"$DOMAIN"'"));
            echo "state ", $state["state"], ": ", $state["message"], ".";')"
        [[ "$said" == *"state $1: $2."* ]] && return
        sleep 2
    done
    systemctl show --timestamp=unix --property=ActiveState,SubState,NRestarts,ActiveEnterTimestamp "rayxo-nodeapp-$DOMAIN.service"
    journalctl --unit="rayxo-nodeapp-$DOMAIN.service" --no-pager --output=cat --lines=40
    fail "the panel says \"$said\", not \"state $1: $2.\""
}

output="$(panel '
    app(App\Services\AccountService::class)->create(["username" => "'"$ACCOUNT"'", "name" => "App state", "email" => "appstate@example.test", "password" => Illuminate\Support\Str::password(24), "package_id" => null, "domain" => "'"$DOMAIN"'"], $admin);
    $wait();')"
[[ "$output" != *FAILED* ]] || fail "$output"

app "require('./not-there');"
output="$(panel '
    app(App\Services\NodeAppService::class)->enable(App\Models\Domain::firstWhere("name", "'"$DOMAIN"'"), "server.js", [], $admin);
    $wait();')"
[[ "$output" != *FAILED* ]] || fail "$output"
expect restarting "Error: Cannot find module './not-there'"

app "require('http').createServer((request, response) => response.end('open')).listen(process.env.PORT);"
expect running ""
[[ "$(curl -s -m 10 --resolve "$DOMAIN:80:127.0.0.1" "http://$DOMAIN/")" == open ]] || fail "the app runs, but does not answer"

app "console.log('Nothing left to do');"
output="$(panel '
    $domain = App\Models\Domain::firstWhere("name", "'"$DOMAIN"'");
    app(App\Services\NodeAppService::class)->restart($domain, $admin);
    $wait();
    echo "app ", $domain->nodeApp()->sole()->status->value;')"
[[ "$output" != *FAILED* && "$output" == *"app active"* ]] || fail "$output"
expect stopped "Nothing left to do"

echo "the panel says how an app is really doing"
