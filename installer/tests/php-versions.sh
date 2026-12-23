#!/usr/bin/env bash
#
# Unit test for the PHP versions and extensions setup.sh installs for
# websites: a first install gets the defaults; an update keeps the versions
# and the extensions the panel's Software page left, so it neither brings
# back a version that was removed nor forgets an extension that was added.
# apt, dpkg and systemctl are functions here, and setup.sh is a copy whose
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

# What is on the pretend server, and what its repository lacks.
installed=" "
unavailable=" php8.5-opcache php8.3-gone "
asked=""

prepare_apt() { :; }
block_service_starts() { :; }
remove_policy_rc() { :; }
systemctl() { return 1; }
apt-cache() { [[ "$unavailable" != *" $2 "* ]]; }
dpkg-query() { [[ "$installed" != *" $3 "* ]] || printf 'install ok installed'; }
# The packages after "apt-get ... install".
quietly() { asked=" ${*##*=} "; asked="${asked/ --force-confold install / }"; }

versions() {
    site_php_versions=()
    resolve_php_versions || fail "resolve_php_versions failed"
    printf '%s' "${site_php_versions[*]}"
}

wants() { [[ " $asked " == *" $1 "* ]]; }

# A first install: the defaults, or those asked for, and the panel's own.
requested_php_versions=""
[[ "$(versions)" == "$DEFAULT_SITE_PHP_VERSIONS" ]] || fail "a first install gets $(versions)"
requested_php_versions="8.2,8.3"
[[ "$(versions)" == "8.2 8.3 $PHP_VERSION" ]] || fail "--php-versions gives $(versions)"
requested_php_versions=""

# An update of a server whose administrator removed 7.4 to 8.2 and added 8.6.
printf '8.3\n8.4\n8.5\n8.6\n' >"$PHP_VERSIONS_FILE"
printf '8.3 memcached\n8.3 gone\n8.6 apcu\n8.3 a;b\n8.3 ../c\n8.3 two words\n\n7.4 tidy\n' >"$PHP_EXTENSIONS_FILE"
[[ "$(versions)" == "8.3 8.4 8.5 8.6" ]] || fail "an update changes the versions to $(versions)"

resolve_php_versions
output="$(install_site_php 2>&1)" || fail "install_site_php failed: $output"
[[ "$output" == *"ekstensi gone untuk PHP 8.3"* ]] || fail "nothing says that an extension is gone: $output"

install_site_php >/dev/null 2>&1
wants php8.3-memcached || fail "an added extension was forgotten:$asked"
wants php8.6-apcu || fail "an extension of an added version was forgotten:$asked"
wants php8.6-fpm || fail "an added version was forgotten:$asked"
wants php8.4-memcached && fail "an extension went to another version:$asked"
wants php8.3-gone && fail "a package that is gone was asked for:$asked"
[[ "$asked" == *php7.4* ]] && fail "a removed version came back:$asked"
[[ "$asked" == *";"* || "$asked" == *".."* || "$asked" == *two* ]] && fail "a line that is no extension was used:$asked"
[[ "$(tr '\n' ' ' <"$PHP_VERSIONS_FILE")" == "8.3 8.4 8.5 8.6 " ]] || fail "the list of versions changed"

# What is installed is not asked for again.
installed=" ${asked} "
asked=""
install_site_php >/dev/null 2>&1
[[ -z "$asked" ]] || fail "installed packages were asked for again:$asked"

# Without a list of extensions, as before 1.10, nothing is added.
rm "$PHP_EXTENSIONS_FILE"
installed=" "
install_site_php >/dev/null 2>&1 || fail "install_site_php fails without $PHP_EXTENSIONS_FILE"
wants php8.3-memcached && fail "an extension came from nowhere:$asked"
wants php8.3-redis || fail "the usual extensions are missing:$asked"

printf 'PASS: an update keeps the PHP versions and extensions chosen on the Software page\n'
