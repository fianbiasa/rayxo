#!/usr/bin/env bash
#
# Unit test for install_composer() in setup.sh: Composer is installed only
# when the downloaded installer matches the signature Composer publishes; a
# failed download, a missing signature or a mismatch installs nothing and
# never stops setup.sh. An installed Composer is not downloaded again but
# brought up to date with its own self-update, and a failed self-update keeps
# it. Both also work without HOME, as in the systemd unit the panel's one-click
# update runs setup.sh in. curl is a function here that serves a stand-in
# installer; it, the stand-in Composer it installs and the hashing run under
# this machine's PHP. Skips when PHP is not installed.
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

# A stand-in for Composer: it prints a version, and logs a self-update, which
# fails while FAKE_SELF_UPDATE_FAIL is 1. Like Composer, it refuses to update
# without a home.
fake_composer="$work/fake-composer.php"
cat >"$fake_composer" <<'PHP'
<?php
if (in_array('self-update', $argv, true)) {
    if (!getenv('COMPOSER_HOME') && !getenv('HOME')) {
        file_put_contents((string) getenv('FAKE_COMPOSER_LOG'), "self-update without a home\n", FILE_APPEND);
        exit(1);
    }
    file_put_contents((string) getenv('FAKE_COMPOSER_LOG'), "self-update\n", FILE_APPEND);
    exit(getenv('FAKE_SELF_UPDATE_FAIL') === '1' ? 1 : 0);
}
echo 'Composer version 2.99.0 (test)', PHP_EOL;
PHP

# A stand-in for Composer's installer: it puts the stand-in Composer where
# the real one would go, from the same --install-dir and --filename options.
# Like the real installer, it refuses to run without a home.
fake_installer="$work/composer-setup.php"
cat >"$fake_installer" <<'PHP'
<?php
if (!getenv('COMPOSER_HOME') && !getenv('HOME')) {
    fwrite(STDERR, "The HOME or COMPOSER_HOME environment variable must be set for composer to install correctly\n");
    exit(1);
}
$dir = $name = null;
foreach ($argv as $arg) {
    if (str_starts_with($arg, '--install-dir=')) {
        $dir = substr($arg, strlen('--install-dir='));
    }
    if (str_starts_with($arg, '--filename=')) {
        $name = substr($arg, strlen('--filename='));
    }
}
copy((string) getenv('FAKE_COMPOSER'), "$dir/$name");
PHP
good_sig="$(F="$fake_installer" "$php" -r 'echo hash_file("sha384", getenv("F"));')"

composer_log="$work/composer.log"
export FAKE_COMPOSER="$fake_composer" FAKE_COMPOSER_LOG="$composer_log" FAKE_SELF_UPDATE_FAIL=0

# curl as install_composer calls it, always with -o FILE. download_ok and
# sig_reply steer each case; every URL asked for is logged.
download_ok=1
sig_reply=""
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
        https://getcomposer.org/installer)
            ((download_ok)) || return 22
            cp "$fake_installer" "$out"
            ;;
        https://composer.github.io/installer.sig)
            [[ -n "$sig_reply" ]] || return 22
            printf '%s\n' "$sig_reply" >"$out"
            ;;
        *) return 22 ;;
    esac
}

bin="$work/bin"
mkdir -p "$bin"

run() {
    : >"$curl_log"
    : >"$composer_log"
    install_composer "$bin" "$php" >/dev/null 2>&1 || fail "install_composer failed instead of warning ($1)"
}

download_ok=0 sig_reply="$good_sig"
run "failed download"
[[ -e "$bin/composer" ]] && fail "a failed download still installed Composer"

download_ok=1 sig_reply=""
run "missing signature"
[[ -e "$bin/composer" ]] && fail "an installer without a signature was run"

download_ok=1 sig_reply="$(printf '0%.0s' {1..96})"
run "wrong signature"
[[ -e "$bin/composer" ]] && fail "an installer that does not match its signature was run"

download_ok=1 sig_reply="$good_sig"
run "signed installer"
[[ -x "$bin/composer" ]] || fail "the signed installer did not install an executable Composer"
version="$("$php" "$bin/composer")"
[[ "$version" == "Composer version 2"* ]] || fail "the installed Composer does not run: $version"
[[ -s "$composer_log" ]] && fail "a fresh install also ran self-update"

download_ok=0 sig_reply=""
run "already installed"
[[ -s "$curl_log" ]] && fail "Composer was downloaded again although it is installed: $(tr '\n' ' ' <"$curl_log")"
[[ "$(cat "$composer_log")" == "self-update" ]] || fail "an installed Composer was not brought up to date with one self-update"
[[ -x "$bin/composer" ]] || fail "the installed Composer was removed"

FAKE_SELF_UPDATE_FAIL=1
run "failed self-update"
[[ "$(cat "$composer_log")" == "self-update" ]] || fail "self-update was not tried"
[[ -x "$bin/composer" ]] || fail "a failed self-update removed the installed Composer"

# The panel's one-click update runs setup.sh in a systemd unit, which sets no
# HOME; Composer, like the stand-ins, refuses to run without a home.
run_without_home() {
    : >"$curl_log"
    : >"$composer_log"
    (unset HOME COMPOSER_HOME; install_composer "$bin" "$php") >/dev/null 2>&1 ||
        fail "install_composer failed instead of warning ($1)"
}

bin="$work/bin-without-home"
mkdir -p "$bin"
FAKE_SELF_UPDATE_FAIL=0

download_ok=1 sig_reply="$good_sig"
run_without_home "fresh install without HOME"
[[ -x "$bin/composer" ]] || fail "Composer was not installed when setup.sh runs without HOME"

download_ok=0 sig_reply=""
run_without_home "update without HOME"
[[ "$(cat "$composer_log")" == "self-update" ]] || fail "Composer was not updated when setup.sh runs without HOME: $(cat "$composer_log")"

printf 'PASS: install_composer installs only a signed installer, keeps an installed Composer up to date, and works without HOME\n'
