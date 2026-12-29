#!/usr/bin/env bash
#
# Unit test for cloudflare_visitors() and own_real_ip_config() in setup.sh:
# Nginx takes the visitor's address from Cloudflare, and from nobody else, and
# a server where the admin already told Nginx which proxies to believe keeps
# that, whatever file of the http block it is in. What the settings do is
# checked on a real server by installer/tests/vm/cloudflare.sh.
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

config="$(cloudflare_visitors)"

[[ "$(grep -c '^set_real_ip_from ' <<<"$config")" == "${#CLOUDFLARE_RANGES[@]}" ]] \
    || fail "not every range of Cloudflare has its line, or there are others"

for range in 104.16.0.0/13 2606:4700::/32; do
    grep -qxF "set_real_ip_from $range;" <<<"$config" || fail "Cloudflare's $range is not believed"
done

[[ "$(grep '^real_ip_header ' <<<"$config")" == 'real_ip_header CF-Connecting-IP;' ]] \
    || fail "the visitor is not read from CF-Connecting-IP"

# Every line is one of these, so nothing else is believed.
grep -vE '^(set_real_ip_from [0-9a-f.:]+/[0-9]+;|real_ip_header CF-Connecting-IP;|)$' <<<"$config" \
    && fail "a line that does not belong there"

# setup.sh tells of an error wherever a command fails, also where it goes on.
set -E
trap 'echo "line $LINENO" >>"$work/errors"' ERR

# expect FILE WHAT: the file own_real_ip_config names; empty for none.
expect() {
    local got
    got="$(own_real_ip_config "$work/nginx")"
    [[ "$got" == "${1:+$work/nginx/$1}" ]] || fail "$2: got '$got'"
    [[ ! -e "$work/errors" ]] || fail "$2: setup.sh would tell of an error at $(cat "$work/errors")"
}

expect '' "a server without Nginx configuration"

mkdir -p "$work/nginx/conf.d"
printf 'http {\n    # set_real_ip_from 10.0.0.1;\n    include conf.d/*.conf;\n}\n' >"$work/nginx/nginx.conf"
cloudflare_visitors >"$work/nginx/conf.d/rayxo-sites.conf"
expect '' "RAYXO's own file and a comment do not count"

printf 'set_real_ip_from 10.0.0.1;\n' >"$work/nginx/conf.d/zz-balancer.conf"
expect conf.d/zz-balancer.conf "a load balancer in a file of the admin"

rm "$work/nginx/conf.d/zz-balancer.conf"
printf 'http {\n\treal_ip_header X-Real-IP;\n}\n' >"$work/nginx/nginx.conf"
expect nginx.conf "nginx.conf itself"

echo "PASS"
