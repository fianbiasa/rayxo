#!/usr/bin/env bash
#
# An account made again from its backup is as it was, as root on a server with
# RAYXO (installer/test-in-vm.sh runs it): its FTP account and SSH key sign in,
# a protected folder asks for its login and never stands open in between, and
# its redirect, error page, PHP settings, Redis cache, email and remote
# database access are back. Files restored later do not bring back an SSH key
# that was removed.
#
# The account it makes is removed at the end. With KEEP=1 it stays.

set -Eeuo pipefail

ACCOUNT=setbak
DOMAIN=setbak.example
ALIAS=setbak-alias.example
SITE="/home/$ACCOUNT/domains/$DOMAIN/public_html"
PASSWORD="$(openssl rand -hex 16)"
work="$(mktemp -d /root/rayxo-account-backup.XXXXXX)"
watcher=""

fail() {
    echo "$*"
    panel '
        foreach (App\Models\AccountRestore::where("created_at", ">=", now()->subMinutes(5))->latest()->take(1)->get() as $r) echo $r->status, " ", $r->error, "\n", implode("\n", $r->skipped ?? []), "\n";
        foreach (App\Models\Task::where("status", "failed")->where("created_at", ">=", now()->subMinutes(5))->latest()->take(8)->get() as $t) echo $t->action, ": ", $t->error, "\n";' || true
    exit 1
}

# panel CODE: runs PHP in the panel. $wait() waits for its tasks. One look is
# not enough: a task that ends queues the next, and in between there is none.
panel() {
    (cd /usr/local/rayxo/current/panel && runuser -u rayxo -- env HOME=/tmp RAYXO_TEST_PASSWORD="$PASSWORD" php8.4 artisan tinker --execute='
        $admin = App\Models\User::query()->where("role", "admin")->orderBy("id")->first();
        $account = App\Models\User::firstWhere("username", "'"$ACCOUNT"'");
        $domain = App\Models\Domain::firstWhere("name", "'"$DOMAIN"'");
        $started = now()->subSecond();
        $wait = function () use ($started) {
            for ($i = $idle = 0; $i < 120 && $idle < 2; $i++) {
                sleep(1);
                $idle = App\Models\Task::whereIn("status", ["queued", "running"])->exists() ? 0 : $idle + 1;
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
    [[ -z "$watcher" ]] || kill "$watcher" 2>/dev/null || true
    [[ "${KEEP:-0}" == 1 ]] && return
    panel '
        if ($account) { app(App\Services\AccountService::class)->delete($account, $admin); $wait(); }
        foreach (App\Models\ServerBackup::where("username", "'"$ACCOUNT"'")->get() as $backup) app(App\Services\ServerBackupService::class)->delete($backup, $admin);
        $wait();' || true
    rm -rf "$work"
}
trap cleanup EXIT

# web PATH HOST [curl options]: what a visitor gets.
web() {
    local at="$1" host="$2"
    shift 2
    curl -s --max-time 10 --resolve "$host:80:127.0.0.1" "$@" "http://$host$at"
}

same() {
    [[ "$2" == "$3" ]] || fail "$when: $1 is \"$2\", not \"$3\""
}

signs_in() {
    ssh -i "$work/$1" -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
        "$ACCOUNT@127.0.0.1" whoami 2>/dev/null || echo refused
}

# Everything the account set up works.
check() {
    when="$1"
    local code='%{http_code}' to='%{http_code} %{redirect_url}'

    same "the protected folder without a login" "$(web /private/note.txt "$DOMAIN" -o /dev/null -w "$code")" 401
    same "the protected folder with a wrong password" "$(web /private/note.txt "$DOMAIN" -u staff:wrong -o /dev/null -w "$code")" 401
    same "the protected folder with its login" "$(web /private/note.txt "$DOMAIN" -u "staff:$PASSWORD")" "for staff"
    same "the redirect" "$(web /promo/today "$DOMAIN" -o /dev/null -w "$to")" "302 https://example.net/sale/today"
    same "the redirect of the pointer" "$(web /old "$ALIAS" -o /dev/null -w "$to")" "301 https://example.net/new"
    same "the name with www" "$(web /info.php "www.$DOMAIN" -o /dev/null -w "$to")" "301 http://$DOMAIN/info.php"
    same "the error page" "$(web /nothing-here "$DOMAIN")" "our own 404"
    same "the PHP settings" "$(web /info.php "$DOMAIN")" "512M Asia/Jakarta"
    same "a page that runs as PHP" "$(web /page.html "$DOMAIN")" 2
    same "the type of a file" "$(web /data.foo "$DOMAIN" -o /dev/null -w '%{content_type}')" application/x-foo
    same "the SSH key" "$(signs_in laptop)" "$ACCOUNT"
    same "the FTP account" "$(curl -sk --max-time 20 --ssl-reqd --user "web@$DOMAIN:$PASSWORD" ftp://127.0.0.1/ftp.txt)" "over ftp"
    same "the Redis cache" "$(REDISCLI_AUTH="$(<"$work/redis")" redis-cli -s "/run/rayxo-redis/$ACCOUNT/redis.sock" ping)" PONG
    same "the panel" "$(panel '
        echo implode(" ", [$account->cron_email, $account->locale, $account->ssh_enabled ? "ssh" : "no-ssh", $domain->mailDomain->catchall_target,
            App\Models\Mailbox::firstWhere("local_part", "info")->daily_send_limit, $account->databaseRemoteHosts()->pluck("host")->implode(","),
            $domain->bandwidth_limit_mb]);')" "cron@example.net en ssh info@$DOMAIN 40 192.0.2.7 5000"
    echo "    $when: everything works"
}

ssh-keygen -q -t ed25519 -N '' -C laptop -f "$work/laptop"
ssh-keygen -q -t ed25519 -N '' -C phone -f "$work/phone"

change '
    app(App\Services\AccountService::class)->create(["username" => "'"$ACCOUNT"'", "name" => "Backup of settings", "email" => "setbak@example.test",
        "password" => Illuminate\Support\Str::password(24), "package_id" => null, "domain" => "'"$DOMAIN"'"], $admin);'

# put FILE: writes a file of the website, as the account.
put() {
    runuser -u "$ACCOUNT" -- tee "$SITE/$1" >/dev/null
}

runuser -u "$ACCOUNT" -- mkdir -p "$SITE/private"
put private/note.txt <<<"for staff"
put ftp.txt <<<"over ftp"
put data.foo <<<"data"
put info.php <<<'<?php echo ini_get("memory_limit"), " ", ini_get("date.timezone");'
put page.html <<<'<?php echo 1 + 1;'

change '
    $account->forceFill(["cron_email" => "cron@example.net", "locale" => "en"])->save();
    $domains = app(App\Services\DomainService::class);
    $domains->createPointer($domain, "'"$ALIAS"'", App\Enums\PointerMode::Alias, $account); $wait();
    $password = getenv("RAYXO_TEST_PASSWORD");
    $web = app(App\Services\WebSettingsService::class);
    $web->addLogin($web->protectDirectory($domain, "/private", "Staff", $account), "staff", $password, $account);
    $web->saveErrorPage($domain, 404, "our own 404", $account);
    $web->updateMimeTypes($domain, [["extension" => "foo", "type" => "application/x-foo"]], $account);
    $web->updatePhpExtensions($domain, ["html"], $account);
    $wait();
    $redirects = app(App\Services\UrlRedirectService::class);
    $redirects->create($domain->refresh(), ["path" => "/promo", "destination" => "https://example.net/sale", "status_code" => 302, "wildcard" => true], $account);
    $redirects->create(App\Models\Domain::firstWhere("name", "'"$ALIAS"'"), ["path" => "/old", "destination" => "https://example.net/new", "status_code" => 301, "wildcard" => false], $account); $wait();
    $domain->refresh()->forceFill(["www_mode" => "bare", "php_settings" => ["memory_limit" => "512M", "date.timezone" => "Asia/Jakarta"], "bandwidth_limit_mb" => 5000])->save();
    $domains->reapply($domain, $admin);
    app(App\Services\FtpService::class)->create($account, "web", $domain->id, "domains/'"$DOMAIN"'/public_html", $password, 100, $account);
    app(App\Services\SshService::class)->addKey($account, "Laptop", "'"$(<"$work/laptop.pub")"'", $account);
    app(App\Services\SshService::class)->setEnabled($account, true, $account);
    app(App\Services\RedisService::class)->enable($account, $account, 64);
    app(App\Services\DatabaseToolsService::class)->addRemoteHost($account, "192.0.2.7", $account);
    $mail = app(App\Services\MailService::class);
    $mail->setMailboxSendLimit($mail->createMailbox($account, $domain->id, "info", $password, null, $account), 40, $account); $wait();
    app(App\Services\MailForwarderService::class)->setCatchAll($domain->fresh()->mailDomain, "info@'"$DOMAIN"'", $account);'

panel 'echo $account->redisInstance->password;' >"$work/redis"
check "before the backup"

change '
    $backup = app(App\Services\ServerBackupService::class)->backupNow($account, $admin);
    for ($i = 0; $i < 90 && in_array($backup->refresh()->status->value, ["queued", "running"], true); $i++) sleep(1);'
change '
    app(App\Services\AccountService::class)->delete($account, $admin);
    for ($i = 0; $i < 90 && App\Models\User::where("username", "'"$ACCOUNT"'")->exists(); $i++) sleep(1);'
[[ ! -e "/home/$ACCOUNT" ]] || fail "the account is still there"

# A visitor who keeps asking for what is in the protected folder.
(while :; do web /private/note.txt "$DOMAIN" -o /dev/null -w '%{http_code}\n' || true; sleep 0.1; done >"$work/visitor") &
watcher=$!

change '
    $backup = App\Models\ServerBackup::where("username", "'"$ACCOUNT"'")->where("status", "completed")->latest("id")->firstOrFail();
    app(App\Services\AccountRestoreService::class)->restore($backup, ["email" => null, "password" => null, "package_id" => null], $admin);'

kill "$watcher" && wait "$watcher" 2>/dev/null || true
watcher=""
! grep -qx 200 "$work/visitor" || fail "the protected folder stood open while the account came back"
grep -qx 401 "$work/visitor" || fail "the visitor never saw the protected folder: $(sort "$work/visitor" | uniq -c | tr '\n' ' ')"
echo "    a visitor of the protected folder got: $(sort "$work/visitor" | uniq -c | awk '{ print $2 " (" $1 "x)" }' | paste -sd ' ')"

skipped="$(panel 'echo implode("\n", App\Models\AccountRestore::latest()->first()->skipped ?? []);')"
[[ -z "$skipped" ]] || fail "left out: $skipped"
check "made again from the backup"

# A key that was removed after the backup stays removed when files come back.
change '
    app(App\Services\SshService::class)->removeKey($account->sshKeys()->sole(), $account);
    app(App\Services\SshService::class)->addKey($account, "Phone", "'"$(<"$work/phone.pub")"'", $account);'
when="after the key was replaced"
same "the removed key" "$(signs_in laptop)" refused
same "the new key" "$(signs_in phone)" "$ACCOUNT"
change '
    $backup = App\Models\ServerBackup::where("username", "'"$ACCOUNT"'")->where("status", "completed")->latest("id")->firstOrFail();
    app(App\Services\ServerBackupService::class)->restore($backup, true, false, [], [], $admin);'
when="after the files of the backup came back"
same "the removed key" "$(signs_in laptop)" refused
same "the new key" "$(signs_in phone)" "$ACCOUNT"
echo "    a removed SSH key stays removed when files are restored"
