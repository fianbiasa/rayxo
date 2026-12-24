#!/usr/bin/env bash
#
# Apache's own PHP module never runs on a server with RAYXO, as root on such a
# server (installer/test-in-vm.sh runs it):
#
#   mod-php.sh SETUP.SH [OPTIONS]
#
# 1. an extension that recommends the module (uploadprogress), installed as
#    the Software page does, does not bring it along;
# 2. an update repairs a server where it did (RAYXO 1.10.0 to 1.12.2): the
#    module and the PHP it brought are gone, Apache runs mpm_event again and
#    survives a reload. That update failed once.

set -Eeuo pipefail

setup="$1"
shift

fail() {
    echo "$*"
    exit 1
}

# What the running Apache has loaded, not what its configuration says.
apache_has() {
    grep -q "$1" "/proc/$(systemctl show -p MainPID --value apache2)/maps"
}

expect_no_module() {
    ! dpkg -l 'libapache2-mod-php*' 2>/dev/null | grep -q '^ii' || fail "$1: Apache's PHP module is installed"
    [[ -e /etc/apache2/mods-enabled/mpm_event.load ]] || fail "$1: mpm_event is not enabled"
    ! ls /etc/apache2/mods-enabled/php*.load >/dev/null 2>&1 || fail "$1: a PHP module is enabled"
    apache_has 'mod_mpm_event\.so' || fail "$1: Apache does not run mpm_event"
}

extension() {
    runuser -u rayxo -- env HOME=/tmp php8.4 /usr/local/rayxo/current/panel/artisan tinker --execute='
        $software = app(App\Services\SoftwareService::class);
        $software->setExtensions("8.4", ["uploadprogress"], App\Models\User::where("role", App\Enums\Role::Admin)->first());
        for ($i = 0; $i < 90; $i++) { sleep(1); $job = $software->job(); if (($job["running"] ?? false) !== true) { break; } }
        echo "exit code ", json_encode($job["exit_code"] ?? null), " ", $job["error"] ?? "";
    '
}

command_line_php="$(readlink -f /usr/bin/php)"

out="$(extension)"
grep -q 'exit code 0' <<<"$out" || fail "the extension was not installed: $out"
php-fpm8.4 -m | grep -qx uploadprogress || fail "PHP 8.4 does not load uploadprogress"
expect_no_module "after installing the extension"
echo "    uploadprogress is installed without Apache's PHP module"

# As the extension left a server before: apt had no rule, nobody had turned
# mpm_prefork off by hand, and no service was started meanwhile.
rm /etc/apt/preferences.d/rayxo-no-mod-php
rm -f /var/lib/apache2/module/*/mpm_prefork /var/lib/apache2/module/*/php*
printf '#!/bin/sh\nexit 101\n' >/usr/sbin/policy-rc.d
chmod 0755 /usr/sbin/policy-rc.d
DEBIAN_FRONTEND=noninteractive apt-get -y -q install php8.4-uploadprogress libapache2-mod-php >/tmp/mod-php.log 2>&1 ||
    { tail -5 /tmp/mod-php.log; fail "Apache's PHP module could not be installed for the test"; }
apt-mark auto libapache2-mod-php >/dev/null
rm /usr/sbin/policy-rc.d
[[ -e /etc/apache2/mods-enabled/mpm_prefork.load ]] || fail "the test did not switch Apache to mpm_prefork"
systemctl restart apache2
apache_has 'libphp' || fail "the test did not load Apache's PHP module"

bash "$setup" "$@" >/tmp/mod-php.log 2>&1 || { tail -15 /tmp/mod-php.log; fail "setup.sh failed with Apache's PHP module installed"; }
expect_no_module "after the update"
[[ "$(readlink -f /usr/bin/php)" == "$command_line_php" ]] || fail "php runs $(readlink -f /usr/bin/php), not $command_line_php"

systemctl reload apache2
sleep 2
systemctl is-active --quiet apache2 || fail "Apache ended on a reload"
echo "    an update takes the module away again, and Apache survives a reload"
