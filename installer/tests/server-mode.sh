#!/usr/bin/env bash
#
# Unit test for --mode in setup.sh: a server is a hosting server unless it is
# asked to be a DNS server, keeps what it was installed as without the option,
# and never becomes the other. A DNS server gets PowerDNS and the panel, none
# of the website, mail and FTP packages and steps, and the settings PowerDNS
# needs to copy zones. apt is a function here, and setup.sh is a copy whose
# configuration folder is a scratch one.
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir "$work/etc"

sed "s#^readonly CONFIG_DIR=.*#readonly CONFIG_DIR=\"$work/etc\"#" "$here/../setup.sh" >"$work/setup.sh"
grep -q "^readonly CONFIG_DIR=\"$work/etc\"" "$work/setup.sh" || { echo "FAIL: setup.sh sets CONFIG_DIR differently now" >&2; exit 1; }

# Source setup.sh for its functions; its guarded main() does not run.
# shellcheck source=/dev/null
source "$work/setup.sh"
set +e

fail() {
    printf 'FAIL: %s\n' "$*" >&2
    exit 1
}

# The mode a run of setup.sh with these options has; fails when it refuses.
mode() {
    (
        parse_args "$@"
        resolve_mode
        printf '%s' "$server_mode"
    ) 2>/dev/null
}

# refused: setup.sh must not go on with these options.
refused() {
    if mode "$@" >/dev/null; then
        fail "\"$*\" should be refused"
    fi
}

# A new server.
[[ "$(mode)" == hosting ]] || fail "a new server is not a hosting server"
[[ "$(mode --mode hosting)" == hosting ]] || fail "--mode hosting does not give a hosting server"
[[ "$(mode --mode dns-server)" == dns-server ]] || fail "--mode dns-server does not give a DNS server"
refused --mode dns
refused --mode ""
refused --mode dns-server --restore-system backup.tar
refused --mode dns-server --php-versions 8.3

# One installed before there was a choice.
touch "$CONFIG_DIR/.setup-started"
[[ "$(mode)" == hosting ]] || fail "an older install is not a hosting server"
refused --mode dns-server

# Either one, updated.
printf 'dns-server\n' >"$MODE_FILE"
[[ "$(mode)" == dns-server ]] || fail "a DNS server is something else after an update"
[[ "$(mode --mode dns-server)" == dns-server ]] || fail "a DNS server refuses its own mode"
refused --mode hosting
printf 'hosting\n' >"$MODE_FILE"
[[ "$(mode)" == hosting ]] || fail "a hosting server is something else after an update"
refused --mode dns-server
printf 'something\n' >"$MODE_FILE"
refused

# The packages a server of mode $1 asks apt for.
packages() {
    (
        prepare_apt() { :; }
        apt_update() { :; }
        add_php_repository() { return 1; }
        add_node_repository() { asked+=" node-repository"; return 1; }
        apt-cache() { echo "  Candidate: 8.4"; }
        debconf-set-selections() { cat >/dev/null; }
        block_service_starts() { :; }
        remove_policy_rc() { :; }
        quietly() {
            local all=" $* "
            if [[ "$1" == apt-get ]]; then asked+=" ${all##* install }"; fi
        }

        server_mode="$1"
        asked=""
        install_packages >/dev/null 2>&1
        printf ' %s ' "$asked"
    )
}

dns_server="$(packages dns-server)"
hosting="$(packages hosting)"

for package in nginx mariadb-server certbot "php$PHP_VERSION-fpm" "php$PHP_VERSION-gd" pdns-server pdns-backend-mysql fail2ban nftables; do
    [[ "$dns_server" == *" $package "* ]] || fail "a DNS server goes without $package"
    [[ "$hosting" == *" $package "* ]] || fail "a hosting server goes without $package"
done

for package in apache2 postfix opendkim dovecot-core rspamd redis-server pure-ftpd-mysql clamav postgresql git goaccess node-repository; do
    [[ "$dns_server" != *" $package "* ]] || fail "a DNS server gets $package"
    [[ "$hosting" == *" $package "* ]] || fail "a hosting server goes without $package"
done

# The steps that set up a DNS server: every other function of setup.sh only
# writes down its name.
steps="$(
    ran=" "
    while read -r name; do
        if [[ "$name" != set_up_dns_server ]]; then
            eval "$name() { ran+=\"$name \"; }"
        fi
    done < <(declare -F | awk '{print $3}')
    printf() { :; }
    # The hostname goes into /etc/mailname, which this machine keeps.
    eval "$(declare -f set_up_dns_server | sed 's#/etc/mailname#/dev/null#')"
    set_up_dns_server
    echo "$ran"
)"

for name in install_packages fetch_release write_env configure_ssl configure_nginx configure_dns configure_fail2ban install_services configure_dns_info_page verify_dns_server sync_dns_cluster verify_dns_info_page create_admin dns_server_summary; do
    [[ "$steps" == *" $name "* ]] || fail "a DNS server is set up without $name"
done
for name in install_site_php configure_dkim configure_mail configure_phpmyadmin configure_ftp configure_sftp configure_mailboxes configure_web configure_modsec configure_quota configure_clamav configure_postgres sync_dns_zones verify_install; do
    [[ "$steps" != *" $name "* ]] || fail "a DNS server is set up with $name"
done

# Only services that do not start at boot yet are enabled, as every enable
# reloads systemd.
enabled="$(
    systemctl() {
        if [[ "$1" == is-enabled ]]; then
            [[ "$2" == new ]] && echo disabled && return 1
            echo enabled
        else
            echo "$*"
        fi
    }
    quietly() { "$@"; }
    enable_services nginx new mariadb
    enable_services nginx mariadb
)"
[[ "$enabled" == "enable new" ]] || fail "enabling one new service of three ran: $enabled"

# A DNS server from before DNSSEC copies its signed zones again, one by one,
# also when one of them fails.
copied="$(
    mariadb() { [[ "$*" == *PRESIGNED* ]] && printf 'one.example\nbroken.example\ntwo.example\n'; }
    pdns_control() { cat >/dev/null; [[ "$2" != broken.example ]] && echo "$*" >&2; }
    quietly() { "$@"; }
    copy_signed_zones_again 2>&1
)"
[[ "$copied" == *"retrieve one.example"*"retrieve two.example"*"2 zona DNSSEC"* ]] || fail "the signed zones are not copied again: $copied"
[[ "$(grep -c 'gmysql-dnssec=yes$' <<<"$(declare -f configure_dns)")" -ge 1 ]] || fail "PowerDNS cannot sign zones"

# PowerDNS copies zones, and every setting is one "name=value" line.
settings="$(dns_server_settings)"
grep -qx 'secondary=yes' <<<"$settings" || fail "PowerDNS does not copy zones"
grep -qx 'xfr-cycle-interval=[0-9]*' <<<"$settings" || fail "PowerDNS is slow to see new zones"
grep -qx 'gmysql-get-domain-metadata-query=select .*where d\.name=? and m\.kind=?' <<<"$settings" ||
    fail "the metadata query does not take the zone and the kind"
if grep -qv '^[a-z-]*=' <<<"$settings"; then
    fail "a setting of PowerDNS spans lines"
fi

printf 'PASS: a server is what it was installed as, and a DNS server gets only what it needs\n'
