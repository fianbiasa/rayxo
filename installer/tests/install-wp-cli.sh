#!/usr/bin/env bash
#
# Unit test for install_wp_cli() in setup.sh: WP-CLI is installed only when
# the downloaded phar matches the SHA-512 pinned with its release; a failed
# download or a mismatch installs nothing and never stops setup.sh. A WP-CLI
# of the pinned release is not downloaded again; one of another release is
# replaced. All of it also works without HOME, as in the systemd unit the
# panel's one-click update runs setup.sh in. curl is a function here that
# serves a stand-in phar; it and the hashing run under this machine's PHP.
# Skips when PHP is not installed.
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# Source setup.sh for its functions; its guarded main() does not run.
# shellcheck source=/dev/null
source "$here/../setup.sh"
set +e

php="$(command -v php)" || { echo "SKIP: php tidak terpasang"; exit 0; }
# The binary itself, not a launcher script that may need HOME.
php="$("$php" -r 'echo PHP_BINARY;')"

fail() {
    printf 'FAIL: %s\n' "$*" >&2
    exit 1
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# A stand-in for the WP-CLI phar of a release: it prints that release, like
# `wp --version` does.
make_phar() {
    local release="$1" out="$2"
    printf '<?php\necho "WP-CLI %s", PHP_EOL;\n' "$release" >"$out"
}

stand_in="$work/wp-cli-9.9.0.phar"
make_phar 9.9.0 "$stand_in"
good_sum="$(F="$stand_in" "$php" -r 'echo hash_file("sha512", getenv("F"));')"
bad_sum="$(printf '0%.0s' {1..128})"

# curl as install_wp_cli calls it, always with -o FILE. download_ok steers
# each case; every URL asked for is logged.
download_ok=1
curl_log="$work/curl.log"
curl() {
    local out="" url="" arg
    while (($# > 0)); do
        arg="$1"
        shift
        case "$arg" in
            -o) out="$1"; shift ;;
            https://*) url="$arg" ;;
        esac
    done
    printf '%s\n' "$url" >>"$curl_log"
    case "$url" in
        https://github.com/wp-cli/wp-cli/releases/download/v9.9.0/wp-cli-9.9.0.phar)
            ((download_ok)) || return 22
            cp "$stand_in" "$out"
            ;;
        *) return 22 ;;
    esac
}

bin="$work/bin"
mkdir -p "$bin"

run() {
    local sum="$1" why="$2"
    : >"$curl_log"
    install_wp_cli "$bin" "$php" 9.9.0 "$sum" >/dev/null 2>&1 || fail "install_wp_cli failed instead of warning ($why)"
}

download_ok=0
run "$good_sum" "failed download"
[[ -e "$bin/wp" ]] && fail "a failed download still installed WP-CLI"

download_ok=1
run "$bad_sum" "wrong checksum"
[[ -e "$bin/wp" ]] && fail "a phar that does not match its checksum was installed"
[[ -e "$bin/.wp-cli.download" ]] && fail "a rejected download was left behind"

run "$good_sum" "matching checksum"
[[ -x "$bin/wp" ]] || fail "the matching phar was not installed as an executable wp"
[[ "$("$php" "$bin/wp")" == "WP-CLI 9.9.0" ]] || fail "the installed WP-CLI does not run"

download_ok=0
run "$good_sum" "already installed"
[[ -s "$curl_log" ]] && fail "WP-CLI was downloaded again although its release is installed: $(tr '\n' ' ' <"$curl_log")"
[[ -x "$bin/wp" ]] || fail "the installed WP-CLI was removed"

# A WP-CLI of another release (an older RAYXO's pin) is replaced.
make_phar 9.8.0 "$bin/wp"
download_ok=1
run "$good_sum" "another release installed"
[[ "$("$php" "$bin/wp")" == "WP-CLI 9.9.0" ]] || fail "a WP-CLI of another release was not replaced"

# A replacement that fails keeps the WP-CLI that is there.
make_phar 9.8.0 "$bin/wp"
download_ok=0
run "$good_sum" "failed replacement"
[[ "$("$php" "$bin/wp")" == "WP-CLI 9.8.0" ]] || fail "a failed download removed the installed WP-CLI"

# The panel's one-click update runs setup.sh in a systemd unit, which sets no
# HOME.
bin="$work/bin-without-home"
mkdir -p "$bin"
download_ok=1
: >"$curl_log"
(unset HOME; install_wp_cli "$bin" "$php" 9.9.0 "$good_sum") >/dev/null 2>&1 ||
    fail "install_wp_cli failed without HOME"
[[ -x "$bin/wp" ]] || fail "WP-CLI was not installed when setup.sh runs without HOME"

printf 'PASS: install_wp_cli installs only the pinned, matching WP-CLI, keeps it, replaces another release, and works without HOME\n'
