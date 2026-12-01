#!/usr/bin/env bash
#
# Unit test for needrestart_network_rules() in setup.sh: read the way
# needrestart 3.6 reads /etc/needrestart/conf.d, the rules keep the network
# services from being restarted after a library update, and leave every
# other service to be restarted. Restarting systemd-networkd after an openssl
# update once dropped a route that was not in its configuration and cut a
# server off. Skips when Perl is not installed.
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# Source setup.sh for its functions; its guarded main() does not run.
# shellcheck source=/dev/null
source "$here/../setup.sh"
set +e

fail() {
    printf 'FAIL: %s\n' "$*" >&2
    exit 1
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

needrestart_network_rules >"$work/rayxo.conf"

perl="$(command -v perl)" || { echo "SKIP: perl tidak terpasang"; exit 0; }

# needrestart's own decision: a service is restarted unless the first
# override_rc regex it matches says 0. The stock configuration already holds
# a few such regexes; dbus stands in for them.
decisions="$(CONF="$work/rayxo.conf" "$perl" -e '
    my %nrconf = (override_rc => { qr(^dbus) => 0 });
    eval do { local(@ARGV, $/) = $ENV{CONF}; <> };
    die "the rules do not parse: $@" if $@;
    for my $rc (@ARGV) {
        my $restart = 1;
        foreach my $re (keys %{$nrconf{override_rc}}) {
            next unless $rc =~ /$re/;
            $restart = $nrconf{override_rc}->{$re};
            last;
        }
        print "$rc $restart\n";
    }
' systemd-networkd.service systemd-resolved.service networking.service ifup@eth0.service \
    NetworkManager.service dhcpcd.service dbus.service nginx.service ssh.service mariadb.service \
    php8.4-fpm.service rayxo-php84@budi.service systemd-journald.service \
    systemd-networkd-wait-online.service 2>&1)" || fail "perl: $decisions"

expect() {
    grep -qxF "$1 $2" <<<"$decisions" || fail "$1: want restart=$2, got: $(grep -F "$1 " <<<"$decisions")"
}

for unit in systemd-networkd.service systemd-resolved.service networking.service ifup@eth0.service \
    NetworkManager.service dhcpcd.service dbus.service; do
    expect "$unit" 0
done

for unit in nginx.service ssh.service mariadb.service php8.4-fpm.service rayxo-php84@budi.service \
    systemd-journald.service systemd-networkd-wait-online.service; do
    expect "$unit" 1
done

echo "PASS: needrestart_network_rules keeps needrestart from restarting the network services"
