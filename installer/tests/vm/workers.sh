#!/usr/bin/env bash
#
# Background processes run a real Laravel app, as root on a server with RAYXO
# (installer/test-in-vm.sh runs it): a queue worker does its jobs, finishes the
# one it is at before it restarts, and says why it keeps stopping; Reverb
# answers visitors at the address of its website, and gets the events of the
# app there; both stop while their account is suspended and go with it.
#
# The account it makes is removed at the end. With KEEP=1 it stays.

set -Eeuo pipefail

ACCOUNT=worktest
DOMAIN=worktest.example
FOLDER="domains/$DOMAIN/app"
APP="/home/$ACCOUNT/$FOLDER"

fail() {
    echo "$*"
    journalctl --unit="rayxo-worker-$ACCOUNT-*" --no-pager --output=short-iso --lines=60 || true
    tail -n 30 "$APP/storage/logs/laravel.log" 2>/dev/null || true
    exit 1
}

# panel CODE: runs PHP in the panel. $wait() waits for its tasks and fails on
# one that failed. One look is not enough: a task that ends queues the next
# (the website of a new account), and in between there is none.
panel() {
    (cd /usr/local/rayxo/current/panel && runuser -u rayxo -- env HOME=/tmp php8.4 artisan tinker --execute='
        $admin = App\Models\User::query()->where("role", "admin")->orderBy("id")->first();
        $account = App\Models\User::firstWhere("username", "'"$ACCOUNT"'");
        $domain = App\Models\Domain::firstWhere("name", "'"$DOMAIN"'");
        $workers = app(App\Services\WorkerService::class);
        $worker = fn (string $name) => App\Models\Worker::where("name", $name)->sole();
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

# change CODE: the same, for a change that has to work.
change() {
    local output
    output="$(panel "$1 \$wait(); echo 'changed';" 2>&1)" || true
    [[ "$output" != *FAILED* && "$output" == *changed* ]] || fail "$output"
}

cleanup() {
    [[ "${KEEP:-0}" == 1 ]] && return
    panel 'if ($account) { app(App\Services\AccountService::class)->delete($account, $admin); $wait(); }' || true
    sed -i "/ $DOMAIN\$/d" /etc/hosts
}
trap cleanup EXIT

# account COMMAND...: runs it as the account, in its app.
account() {
    runuser -u "$ACCOUNT" -- env -C "$APP" HOME="/home/$ACCOUNT" COMPOSER_NO_INTERACTION=1 "$@"
}

# expect NAME STATE MESSAGE: waits until the panel says the process does so.
expect() {
    local said
    for _ in $(seq 1 20); do
        said="$(panel '
            $state = app(App\Services\WorkerStateService::class)->of($account)[$worker("'"$1"'")->id];
            echo "state ", $state["state"], ": ", $state["message"], ".";')"
        [[ "$said" == *"state $2: $3."* ]] && return
        sleep 1
    done
    fail "the panel says \"$said\" of $1, not \"state $2: $3.\""
}

# until FILE LINE: waits until the app wrote the line.
until_done() {
    for _ in $(seq 1 30); do
        grep -qsx "$2" "$1" && return
        sleep 1
    done
    fail "$1 does not say \"$2\""
}

change '
    if (! $account) app(App\Services\AccountService::class)->create(["username" => "'"$ACCOUNT"'", "name" => "Background processes", "email" => "worktest@example.test", "password" => Illuminate\Support\Str::password(24), "package_id" => null, "domain" => "'"$DOMAIN"'"], $admin);'

# The app finds its website by name, as it would on the internet.
grep -q " $DOMAIN\$" /etc/hosts || echo "127.0.0.1 $DOMAIN" >>/etc/hosts

echo "    installing Laravel with Reverb"
if [[ ! -e "$APP/artisan" ]]; then
    runuser -u "$ACCOUNT" -- env -C "/home/$ACCOUNT/domains/$DOMAIN" HOME="/home/$ACCOUNT" COMPOSER_NO_INTERACTION=1 \
        php8.4 /usr/local/bin/composer create-project --quiet --prefer-dist laravel/laravel app
    account php8.4 /usr/local/bin/composer require --quiet laravel/reverb
fi

# Two workers of one SQLite database wait for each other.
account sed -i "s/'busy_timeout' => null/'busy_timeout' => 5000/; s/'transaction_mode' => 'DEFERRED'/'transaction_mode' => 'IMMEDIATE'/" config/database.php
account php8.4 -r '
    $env = preg_replace("/^(BROADCAST_CONNECTION|QUEUE_CONNECTION|REVERB_\w+)=.*\n/m", "", file_get_contents(".env"));
    file_put_contents(".env", $env."\nQUEUE_CONNECTION=database\nBROADCAST_CONNECTION=reverb\nREVERB_APP_ID=1\nREVERB_APP_KEY=kunci\nREVERB_APP_SECRET=rahasia\nREVERB_HOST='"$DOMAIN"'\nREVERB_PORT=80\nREVERB_SCHEME=http\n");
    @mkdir("app/Jobs");
    file_put_contents("app/Jobs/Tell.php", <<<'"'PHP'"'
<?php

namespace App\Jobs;

use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Facades\Broadcast;

class Tell implements ShouldQueue
{
    use Queueable;

    public function __construct(public string $what, public int $seconds = 0) {}

    public function handle(): void
    {
        file_put_contents(storage_path("told"), "start {$this->what}\n", FILE_APPEND);
        sleep($this->seconds);
        Broadcast::on("news")->as("told")->with(["what" => $this->what])->sendNow();
        file_put_contents(storage_path("told"), "end {$this->what}\n", FILE_APPEND);
    }
}
PHP);'

# tell WHAT SECONDS: puts a job on the queue.
tell() {
    account php8.4 artisan tinker --execute="App\\Jobs\\Tell::dispatch('$1', $2);" >/dev/null
}

change '
    App\Models\Worker::where("user_id", $account->id)->get()->each(fn ($worker) => $workers->delete($worker, $account));
    $form = ["domain_id" => $domain->id, "folder" => "'"$FOLDER"'", "path" => null, "copies" => 1];
    $workers->create($account, [...$form, "name" => "Queue", "kind" => "command", "command" => "php artisan queue:work --sleep=1", "copies" => 2], $account);
    $workers->create($account, [...$form, "name" => "Reverb", "kind" => "reverb", "command" => null], $account);'

expect Queue running ""
expect Reverb running ""
echo "    the queue worker and Reverb run"

# A visitor connects to Reverb through the website, and hears what a job of the
# queue worker tells: the app published it there through the website too.
cat >"/root/worktest-visitor.py" <<'PY'
import base64, json, os, socket, struct, subprocess, sys

host, path, ready = sys.argv[1:4]
connection = socket.create_connection(("127.0.0.1", 80), timeout=20)
connection.sendall((
    f"GET {path}/app/kunci?protocol=7&client=js&version=8.4.0 HTTP/1.1\r\nHost: {host}\r\nUpgrade: websocket\r\n"
    f"Connection: Upgrade\r\nSec-WebSocket-Key: {base64.b64encode(os.urandom(16)).decode()}\r\n"
    f"Sec-WebSocket-Version: 13\r\nOrigin: http://{host}\r\n\r\n").encode())
stream = connection.makefile("rb")
status = stream.readline().decode().strip()
if " 101 " not in status:
    sys.exit(f"Reverb did not take the WebSocket: {status}")
while stream.readline().strip():
    pass


def read():
    while True:
        first, second = stream.read(2)
        length = second & 127
        if length == 126:
            length = struct.unpack(">H", stream.read(2))[0]
        elif length == 127:
            length = struct.unpack(">Q", stream.read(8))[0]
        data = stream.read(length)
        if first & 15 == 1:
            return json.loads(data)


def send(message):
    data, mask = json.dumps(message).encode(), os.urandom(4)
    connection.sendall(bytes([129, 128 | len(data)]) + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(data)))


if (event := read()["event"]) != "pusher:connection_established":
    sys.exit(f"Reverb began with {event}")
send({"event": "pusher:subscribe", "data": {"channel": "news"}})
if (event := read()["event"]) != "pusher_internal:subscription_succeeded":
    sys.exit(f"Reverb answered the subscription with {event}")
open(ready, "w").close()
message = read()
print("heard", message["event"], json.loads(message["data"])["what"])
PY

# hears PATH: whether a visitor hears what the queue tells.
hears() {
    local ready heard
    ready="$(mktemp -u)"
    python3 /root/worktest-visitor.py "$DOMAIN" "$1" "$ready" >"$ready.out" 2>&1 &
    for _ in $(seq 1 20); do
        [[ -e "$ready" ]] && break
        sleep 0.5
    done
    tell "news$1" 0
    wait $! || true
    heard="$(cat "$ready.out")"
    rm -f "$ready" "$ready.out"
    [[ "$heard" == "heard told news$1" ]] || fail "the visitor of Reverb: $heard"
}

hears ""
until_done "$APP/storage/told" "end news"
echo "    a visitor of the website hears what a job of the queue tells"

# Restarted by its owner, a worker ends the job it is at first.
before="$(systemctl show --property=MainPID --value "rayxo-worker-$ACCOUNT-"*.service | sort | tr '\n' ' ')"
tell slow 6
until_done "$APP/storage/told" "start slow"
change '$workers->restart($worker("Queue"), $account);'
until_done "$APP/storage/told" "end slow"
expect Queue running ""
after="$(systemctl show --property=MainPID --value "rayxo-worker-$ACCOUNT-"*.service | sort | tr '\n' ' ')"
[[ "$before" != "$after" && "$(grep -c "start slow" "$APP/storage/told")" == 1 ]] || fail "the worker did not restart, or lost its job: $before → $after"
echo "    a worker that restarts finishes its job first"

change '$workers->update($worker("Queue"), ["name" => "Queue", "kind" => "command", "domain_id" => $domain->id, "folder" => "'"$FOLDER"'", "path" => null, "command" => "php artisan queue:wrok", "copies" => 1], $account);'
expect Queue restarting 'Command "queue:wrok" is not defined. Did you mean one of these?'
output="$(panel 'foreach (app(App\Services\WorkerStateService::class)->output($worker("Queue")) as $line) echo $line["event"], $line["code"], $line["text"], "\n";')"
[[ "$output" == *started* && "$output" == *stopped1* && "$output" == *'"queue:wrok" is not defined'* ]] || fail "the output does not say what happened: $output"
change '$workers->update($worker("Queue"), ["name" => "Queue", "kind" => "command", "domain_id" => $domain->id, "folder" => "'"$FOLDER"'", "path" => null, "command" => "php artisan queue:work --sleep=1", "copies" => 1], $account);'
expect Queue running ""
echo "    the panel says why a process keeps stopping"

# With a prefix, Reverb leaves /app to the website.
change '$workers->update($worker("Reverb"), ["name" => "Reverb", "kind" => "reverb", "domain_id" => $domain->id, "folder" => "'"$FOLDER"'", "path" => "/ws", "command" => null, "copies" => 1], $account);'
expect Reverb running ""
account php8.4 artisan config:publish --quiet --force broadcasting
account sed -i "/'scheme' => env('REVERB_SCHEME'/a 'path' => '/ws/'," config/broadcasting.php
change '$workers->restart($worker("Queue"), $account);'
hears /ws
status="$(curl -s -o /dev/null -w '%{http_code}' -m 10 -H "Host: $DOMAIN" http://127.0.0.1/app/kunci)"
[[ "$status" == 404 ]] || fail "/app of the website answers $status, as if it still were Reverb"
echo "    Reverb answers below a path prefix"

# Nobody but the account and the web server may reach its Reverb.
sockets="/run/rayxo-worker/$ACCOUNT"
reverb="$(basename "$sockets"/*.sock .sock)"
if runuser -u nobody -- stat "$sockets/$reverb.sock" >/dev/null 2>&1; then
    fail "others may look into $sockets"
fi

# Nor may its website reach a socket the account cannot, through a link to it.
# This one is of rayxod, for Nginx only; it answers anything with 404.
if runuser -u "$ACCOUNT" -- ln -sfn /run/rayxo/terminal.sock "$sockets/$reverb.sock" 2>/dev/null; then
    fail "the account may replace the link to its socket"
fi
runuser -u "$ACCOUNT" -- ln -sfn /run/rayxo/terminal.sock "$sockets/$reverb.sock:1"
status="$(curl -s -o /dev/null -w '%{http_code}' -m 10 -H "Host: $DOMAIN" http://127.0.0.1/ws/app/kunci)"
[[ "$status" == 502 ]] || fail "a link of the account leads Nginx to a socket of the server, which answers $status"
change '$workers->restart($worker("Reverb"), $account);'
expect Reverb running ""
echo "    nobody else reaches Reverb, and no link leads Nginx elsewhere"

change 'app(App\Services\AccountService::class)->suspend($account, "test", $admin);'
[[ -z "$(pgrep -u "$ACCOUNT" -a || true)" ]] || fail "processes of the suspended account still run: $(pgrep -u "$ACCOUNT" -a)"
change 'app(App\Services\AccountService::class)->unsuspend($account, $admin);'
expect Queue running ""
hears /ws
echo "    they stop while the account is suspended"

if [[ "${KEEP:-0}" != 1 ]]; then
    change 'app(App\Services\AccountService::class)->delete($account, $admin);'
    left="$(ls -d /etc/systemd/system/rayxo-worker-"$ACCOUNT"-* /etc/rayxo-worker/"$ACCOUNT"-* "/run/rayxo-worker/$ACCOUNT" 2>/dev/null || true)"
    left+="$(systemctl list-units --all --plain --no-legend "rayxo-worker-$ACCOUNT-*")"
    [[ -z "$left" ]] || fail "a deleted account leaves $left"
fi
rm -f /root/worktest-visitor.py

echo "a queue worker and Reverb of a Laravel app run in the background"
