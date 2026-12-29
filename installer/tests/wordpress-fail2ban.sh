#!/usr/bin/env bash
#
# Unit test for wordpress_login_map() and wordpress_fail2ban_filter() in
# setup.sh: Nginx logs only the POSTs to wp-login.php and xmlrpc.php that do
# not come through Cloudflare, and the wordpress-hard filter counts a failed
# sign-in (WordPress answers 200) but not a good one (a redirect), nor any
# other request. The filter is checked with fail2ban-regex when fail2ban is
# installed, else with Python's re, <HOST> standing for an address; the map's
# regex with Python's re. Skips when Python is not installed either.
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

map="$(wordpress_login_map)"

for range in 104.16.0.0/13 2606:4700::/32; do
    grep -qF "    $range 1;" <<<"$map" || fail "the geo block does not hold Cloudflare's $range"
done

# By the address of the connection: $remote_addr is the visitor's by then.
grep -qF 'geo $realip_remote_addr $rayxo_cloudflare {' <<<"$map" \
    || fail "the geo block does not go by the address the connection came from"

grep -qF 'map "$rayxo_cloudflare:$request_method:$uri" $rayxo_wordpress_login {' <<<"$map" \
    || fail "the map does not key on Cloudflare, the method and the URI"

python="$(command -v python3)" || { echo "SKIP: python3 tidak terpasang"; exit 0; }

# The map's regex, without Nginx's quotes and ~.
map_regex="$(sed -n 's/^    "~\(.*\)" 1;$/\1/p' <<<"$map")"
[[ -n "$map_regex" ]] || fail "the map has no regex"

check_map() {
    local key="$1" want="$2" got
    got="$(REGEX="$map_regex" KEY="$key" "$python" -I -c 'import os, re; print(1 if re.search(os.environ["REGEX"], os.environ["KEY"]) else 0)')"
    [[ "$got" == "$want" ]] || fail "map key $key gives $got, want $want"
}

check_map '0:POST:/wp-login.php' 1
check_map '0:POST:/blog/wp-login.php' 1
check_map '0:POST:/xmlrpc.php' 1
check_map '1:POST:/wp-login.php' 0
check_map '0:GET:/wp-login.php' 0
check_map '0:POST:/xwp-login.php' 0
check_map '0:POST:/wp-login.php.bak' 0
check_map '0:POST:/wp-admin/admin-ajax.php' 0

wordpress_fail2ban_filter >"$work/rayxo-wordpress.conf"

# Lines Nginx writes in its combined format: the first four fail, the rest
# do not.
failing=(
    '203.0.113.7 - - [01/Dec/2026:03:04:05 +0700] "POST /wp-login.php HTTP/1.1" 200 4521 "https://example.com/wp-login.php" "Mozilla/5.0"'
    '203.0.113.7 - - [01/Dec/2026:03:04:06 +0700] "POST /blog/wp-login.php?redirect_to=x HTTP/2.0" 200 4521 "-" "Mozilla/5.0"'
    '198.51.100.9 - - [01/Dec/2026:03:04:07 +0700] "POST /xmlrpc.php HTTP/1.1" 200 412 "-" "curl/8.5"'
    '2001:db8::7 - - [01/Dec/2026:03:04:08 +0700] "POST /wp-login.php HTTP/1.1" 200 4521 "-" "Mozilla/5.0"'
)
passing=(
    '203.0.113.8 - - [01/Dec/2026:03:04:09 +0700] "POST /wp-login.php HTTP/1.1" 302 0 "-" "Mozilla/5.0"'
    '203.0.113.8 - - [01/Dec/2026:03:04:10 +0700] "GET /wp-login.php HTTP/1.1" 200 4521 "-" "Mozilla/5.0"'
    '203.0.113.8 - - [01/Dec/2026:03:04:11 +0700] "POST /wp-admin/admin-ajax.php HTTP/1.1" 200 12 "-" "\"POST /wp-login.php HTTP/1.1\" 200 "'
)

printf '%s\n' "${failing[@]}" "${passing[@]}" >"$work/wordpress-login.log"

if command -v fail2ban-regex >/dev/null 2>&1; then
    result="$(fail2ban-regex "$work/wordpress-login.log" "$work/rayxo-wordpress.conf" 2>&1)"
    grep -qE "Lines: $((${#failing[@]} + ${#passing[@]})) lines, 0 ignored, ${#failing[@]} matched" <<<"$result" \
        || fail "fail2ban-regex did not match exactly the failed sign-ins:
$result"
    echo "PASS (fail2ban-regex)"
    exit 0
fi

# Without fail2ban: the failregex with <HOST> standing for an address.
regex="$(sed -n 's/^failregex = //p' "$work/rayxo-wordpress.conf")"
[[ -n "$regex" ]] || fail "the filter has no failregex"
regex="${regex//<HOST>/(?P<host>[0-9A-Fa-f.:]+)}"

check_line() {
    local line="$1" want="$2" got
    got="$(REGEX="$regex" LINE="$line" "$python" -I -c 'import os, re; print(1 if re.search(os.environ["REGEX"], os.environ["LINE"]) else 0)')"
    [[ "$got" == "$want" ]] || fail "the filter gives $got for: $line"
}

for line in "${failing[@]}"; do
    check_line "$line" 1
done

for line in "${passing[@]}"; do
    check_line "$line" 0
done

echo "PASS (python re)"
