#!/usr/bin/env bash
#
# Moves the panel to a new server, as root on a server with RAYXO and no
# hosting accounts (installer/test-in-vm.sh runs it):
#
#   restore-system.sh SETUP.SH [the options it was installed with]
#
# An account gets a website with a certificate it brought, one with a
# certificate the way certbot keeps it, one whose certificate is not on the
# server, and a Redis cache. The panel is backed up, the account deleted with
# all of it, and setup.sh --restore-system run. All websites must be served
# again: over HTTPS with their certificate, or else over HTTP.

set -Eeuo pipefail

setup="$1"
shift

ACCOUNT=movetest
BACKUPS=/var/lib/rayxo/backups/system
LETSENCRYPT=/etc/letsencrypt
ACME_ACCOUNT=0123456789abcdef0123456789abcdef
work="$(mktemp -d /root/rayxo-restore-test.XXXXXX)"
trap 'rm -rf "$work"' EXIT

fail() {
    echo "$*"
    panel 'foreach (App\Models\Domain::all() as $d) echo $d->name, " ", $d->status->value, " ssl=", $d->ssl_status?->value, " ", $d->ssl_error, "\n";
        foreach (App\Models\Task::where("status", "failed")->latest()->take(8)->get() as $t) echo $t->action, ": ", $t->error, "\n";' || true
    exit 1
}

# Run PHP in the panel, as its own user. $wait lets the queue finish.
panel() {
    (cd /usr/local/rayxo/current/panel && runuser -u rayxo -- env HOME=/tmp php8.4 artisan tinker --execute='
        $admin = App\Models\User::firstWhere("username", "admin");
        // Twice in a row: a task that ends queues the next, and in between
        // there is none.
        $wait = function () {
            for ($i = $idle = 0; $i < 90 && $idle < 2; $i++) {
                sleep(1);
                $idle = App\Models\Task::whereIn("status", ["queued", "running"])->exists() ? 0 : $idle + 1;
            }
        };
        '"$1")
}

# $1 = scheme, $2 = website: the status it answers with.
status() {
    local port=80
    [[ "$1" == https ]] && port=443
    curl -sk -o /dev/null --max-time 10 -w '%{http_code}' --resolve "$2:$port:127.0.0.1" "$1://$2/" || true
}

fingerprint() {
    openssl x509 -noout -fingerprint -sha256
}

served() {
    openssl s_client -connect 127.0.0.1:443 -servername "$1" </dev/null 2>/dev/null | fingerprint
}

panel '
    app(App\Services\AccountService::class)->create(["username" => "'"$ACCOUNT"'", "name" => "Move", "email" => "move@example.test",
        "password" => Illuminate\Support\Str::password(24), "package_id" => null, "domain" => "brought.example"], $admin); $wait();
    $account = App\Models\User::firstWhere("username", "'"$ACCOUNT"'");
    foreach (["certbot.example", "missing.example"] as $name) app(App\Services\DomainService::class)->create($account, $name, $admin);
    app(App\Services\RedisService::class)->enable($account, $admin); $wait();
    app(App\Services\CertificateRequestService::class)->installSelfSigned(App\Models\Domain::firstWhere("name", "brought.example"), [], "rsa2048", true, false, 90, $admin); $wait();'

# A certificate as certbot has it after it was renewed once.
name=certbot.example
mkdir -p "$LETSENCRYPT/archive/$name" "$LETSENCRYPT/live/$name" "$LETSENCRYPT/renewal" "$LETSENCRYPT/accounts/acme-v02.api.letsencrypt.org/directory/$ACME_ACCOUNT"
openssl req -x509 -newkey rsa:2048 -nodes -days 90 -subj "/CN=$name" -addext "subjectAltName=DNS:$name,DNS:www.$name" \
    -keyout "$LETSENCRYPT/archive/$name/privkey2.pem" -out "$LETSENCRYPT/archive/$name/cert2.pem" 2>/dev/null
cp "$LETSENCRYPT/archive/$name/cert2.pem" "$LETSENCRYPT/archive/$name/chain2.pem"
cat "$LETSENCRYPT/archive/$name/cert2.pem" "$LETSENCRYPT/archive/$name/chain2.pem" >"$LETSENCRYPT/archive/$name/fullchain2.pem"
for file in cert chain fullchain privkey; do
    ln -s "../../archive/$name/${file}2.pem" "$LETSENCRYPT/live/$name/$file.pem"
done
for file in private_key regr meta; do
    [[ -e "$LETSENCRYPT/accounts/acme-v02.api.letsencrypt.org/directory/$ACME_ACCOUNT/$file.json" ]] ||
        echo '{}' >"$LETSENCRYPT/accounts/acme-v02.api.letsencrypt.org/directory/$ACME_ACCOUNT/$file.json"
done
cat >"$LETSENCRYPT/renewal/$name.conf" <<CONF
version = 2.9.0
archive_dir = $LETSENCRYPT/archive/$name
cert = $LETSENCRYPT/live/$name/cert.pem
privkey = $LETSENCRYPT/live/$name/privkey.pem
chain = $LETSENCRYPT/live/$name/chain.pem
fullchain = $LETSENCRYPT/live/$name/fullchain.pem

[renewalparams]
account = $ACME_ACCOUNT
authenticator = webroot
webroot_path = /var/www/rayxo-acme,
server = https://acme-v02.api.letsencrypt.org/directory
key_type = rsa
[[webroot_map]]
$name = /var/www/rayxo-acme
CONF

panel '
    foreach (["certbot.example", "missing.example"] as $name) App\Models\Domain::firstWhere("name", $name)->forceFill(["ssl_status" => "active", "ssl_source" => "letsencrypt",
        "ssl_names" => [$name], "ssl_expires_at" => now()->addDays(89), "force_https" => true])->save();
    app(App\Services\DomainService::class)->reapply(App\Models\Domain::firstWhere("name", "certbot.example"), $admin); $wait();
    app(App\Services\SystemBackupService::class)->start($admin);
    for ($i = 0; $i < 90 && App\Models\SystemBackup::whereIn("status", ["queued", "running"])->exists(); $i++) sleep(1);'

brought="$(served brought.example)"
certbot="$(served certbot.example)"
[[ "$certbot" == "$(fingerprint <"$LETSENCRYPT/live/$name/cert.pem")" ]] || fail "certbot.example does not serve its certificate before the move"
[[ -n "$brought" && "$brought" != "$certbot" ]] || fail "brought.example does not serve its certificate before the move"

backup="$(ls -t "$BACKUPS"/*.tar.gz | head -n 1)"
cp "$backup" "$work/"

panel '
    app(App\Services\AccountService::class)->delete(App\Models\User::firstWhere("username", "'"$ACCOUNT"'"), $admin);
    for ($i = 0; $i < 90 && App\Models\User::where("username", "'"$ACCOUNT"'")->exists(); $i++) sleep(1);'
[[ ! -e "/home/$ACCOUNT" && ! -e "$LETSENCRYPT/live/$name" && ! -e /etc/rayxo/ssl/domains/brought.example ]] || fail "the account left something behind"
rm -rf "$LETSENCRYPT/accounts/acme-v02.api.letsencrypt.org/directory/$ACME_ACCOUNT"

bash "$setup" "$@" --restore-system "$work/$(basename "$backup")" >"$work/setup.log" 2>&1 || { tail -n 30 "$work/setup.log"; fail "setup.sh --restore-system failed"; }
panel '$wait();'

[[ "$(served brought.example)" == "$brought" && "$(status https brought.example)" == 200 ]] || fail "brought.example lost its certificate"
[[ "$(served certbot.example)" == "$certbot" && "$(status https certbot.example)" == 200 ]] || fail "certbot.example lost its certificate"
[[ "$(status http certbot.example)" == 301 ]] || fail "certbot.example does not force HTTPS anymore"
[[ "$(status http missing.example)" == 200 ]] || fail "missing.example is not served without its certificate"
certbot certificates --cert-name "$name" 2>/dev/null | grep -q 'VALID' || fail "certbot does not know the certificate of $name"
(($(find "$LETSENCRYPT/accounts/acme-v02.api.letsencrypt.org/directory" -mindepth 1 -maxdepth 1 -type d | wc -l) == 1)) || fail "certbot does not have exactly one account"
[[ -S "/run/rayxo-redis/$ACCOUNT/redis.sock" ]] || fail "the Redis cache is not back"

panel '
    app(App\Services\AccountService::class)->delete(App\Models\User::firstWhere("username", "'"$ACCOUNT"'"), $admin);
    for ($i = 0; $i < 90 && App\Models\User::where("username", "'"$ACCOUNT"'")->exists(); $i++) sleep(1);'
echo "    all websites came back: HTTPS with their own certificates, HTTP where there is none"
