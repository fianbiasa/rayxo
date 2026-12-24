#!/usr/bin/env bash
#
# Unit test for remove_mod_php() in setup.sh: it removes Apache's PHP module
# with the command-line PHP that came along, and nothing else: not a PHP
# version the server offers, not a package somebody asked for by name, and
# nothing at all when apt would take another package with it. A server without
# the module, as nearly all are, is told of no error.
set -uo pipefail

# setup.sh reads lists with mapfile, which the bash 3.2 of macOS does not have.
if ((BASH_VERSINFO[0] < 4)); then
    echo "SKIP: butuh bash 4"
    exit 0
fi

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

installed="" automatic="" along=""

# As the real one: no package that matches is a failure to it.
dpkg-query() { [[ -n "$installed" ]] && printf '%s\n' "$installed"; }
apt-mark() { printf '%s\n' "$automatic"; }
# The simulation: every package named, and what goes along with them.
apt-get() {
    shift 2
    printf 'Remv %s [1.0]\n' "$@" $along
}
quietly() { args="$*"; printf "remove %s\n" "${args##* remove }" >"$work/apt"; }
info() { :; }
warn() { printf '%s\n' "$*" >"$work/warning"; }

# setup.sh tells of an error wherever a command fails, also where it goes on.
set -E
trap 'echo "line $LINENO" >>"$work/errors"' ERR

# $1: what apt is told to do; empty for nothing.
expect() {
    rm -f "$work/apt" "$work/warning" "$work/errors"
    remove_mod_php
    [[ ! -e "$work/errors" ]] || fail "$2: setup.sh would tell of an error ($(tr '\n' ' ' <"$work/errors"))"
    [[ "$(cat "$work/apt" 2>/dev/null)" == "$1" ]] || fail "$2: apt was told '$(cat "$work/apt" 2>/dev/null)', want '$1'"
}

site_php_versions=(8.3 8.4)
automatic=$'libc6\nphp8.6-cli\nphp8.6-common\nphp8.4-igbinary\nphp8x6-cli'

expect "" "a server that never had a module"

installed=$'not-installed libapache2-mod-php8.6\nconfig-files libapache2-mod-php8.5'
expect "" "no module installed"

installed=$'installed libapache2-mod-php\ninstalled libapache2-mod-php8.6\nconfig-files libapache2-mod-php8.5'
expect "remove libapache2-mod-php libapache2-mod-php8.6 php8.6-cli php8.6-common" "a module an extension brought"

installed='installed libapache2-mod-php8.4'
expect "remove libapache2-mod-php8.4" "the module of a version websites use"

installed='installed libapache2-mod-php8.5'
expect "remove libapache2-mod-php8.5" "a module that brought nothing else"

installed='installed libapache2-mod-php8.4'
along="php8.4-fpm"
expect "" "another package would go along"
[[ -s "$work/warning" ]] || fail "nobody is told that the module stays"

grep -qx 'Package: libapache2-mod-php\*' <<<"$(mod_php_preferences)" || fail "apt's rule names other packages"
grep -qx 'Pin-Priority: -1' <<<"$(mod_php_preferences)" || fail "apt's rule does not forbid the module"

echo "OK: mod-php"
