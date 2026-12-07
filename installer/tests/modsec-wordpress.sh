#!/usr/bin/env bash
#
# Unit test for modsec_wordpress_rules() in setup.sh: the rules turn the OWASP
# CRS's WordPress exclusions on, use ids nothing else on the server uses (an
# id used twice stops Apache from reading its configuration), and let the
# block editor's content through on WordPress's REST API (custom post types,
# reusable blocks, templates, menus, widgets; with and without pretty
# permalinks) while comments and every other path stay checked. The content
# must carry the names Apache's ModSecurity 2 gives JSON keys (content, not
# ModSecurity 3's json.content), and a comment must not slip through by the
# case of its route, its URL encoding or a second rest_route. The regexes are
# checked with Perl, whose regexes ModSecurity's PCRE follows; that part skips
# when Perl is not installed. The end-to-end check, with ModSecurity itself,
# is the WAF test that installer/test-in-vm.sh runs on a clean server.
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

rules="$(modsec_wordpress_rules)"

grep -qF 'setvar:tx.crs_exclusions_wordpress=1' <<<"$rules" ||
    fail "the rules do not turn the CRS's WordPress exclusions on"

ids="$(grep -o 'id:[0-9]*' <<<"$rules" | cut -d: -f2)"
[[ -n "$ids" ]] || fail "the rules have no ids"
[[ -z "$(sort <<<"$ids" | uniq -d)" ]] || fail "an id is used twice: $(tr '\n' ' ' <<<"$ids")"

while read -r id; do
    # The admin's own rules (1-99999), the package's modsecurity.conf
    # (the 200000s) and the CRS (900000-999999, crs-setup.conf's 900130
    # among them).
    if ((id < 100000 || (id >= 200000 && id < 300000) || (id >= 900000 && id < 1000000))); then
        fail "id $id is in a range the admin's rules, modsecurity.conf or the CRS use"
    fi
done <<<"$ids"

# rule ID prints the rule with that id and the rules chained to it.
rule() {
    awk -v RS= -v id="id:$1," 'index($0, id)' <<<"$rules"
}

for id in 1910002 1910003; do
    [[ -n "$(rule "$id")" ]] || fail "there is no rule $id"

    # A name ModSecurity 2 never gives (json.content) would let nothing through.
    for target in ARGS:content ARGS:instance.raw.content; do
        grep -qF -e "OWASP_CRS;$target," -e "OWASP_CRS;$target\"" <<<"$(rule "$id")" ||
            fail "rule $id does not let $target through, ModSecurity 2's name for the editor's content"
    done
done

grep -qF 't:urlDecodeUni' <<<"$(rule 1910002)" ||
    fail "rule 1910002 does not URL-decode the path: /wp-json/wp/v2/%63omments would skip the comment check"
grep -qF '&ARGS:rest_route "@eq 1"' <<<"$(rule 1910003)" ||
    fail "rule 1910003 lets two rest_route values through: ?rest_route=/wp/v2/posts/1&rest_route=/wp/v2/comments would skip the comment check"

perl="$(command -v perl)" || {
    echo "SKIP: perl tidak terpasang"
    exit 0
}

path_regex="$(sed -n 's/^SecRule REQUEST_FILENAME "@rx \(.*\)" \\$/\1/p' <<<"$rules")"
route_regex="$(sed -n 's/^ *SecRule ARGS_GET:rest_route "@rx \(.*\)" \\$/\1/p' <<<"$rules")"
[[ -n "$path_regex" ]] || fail "no rule for the REST API's paths"
[[ -n "$route_regex" ]] || fail "no rule for the REST API without pretty permalinks"

# check REGEX WANT SUBJECT...: every subject, URL-decoded as ModSecurity
# decodes it first, matches REGEX (WANT 1) or does not (WANT 0).
check() {
    local regex="$1" want="$2" subject got
    shift 2

    for subject in "$@"; do
        got="$(REGEX="$regex" "$perl" -e '
            (my $subject = $ARGV[0]) =~ s/%([0-9A-Fa-f]{2})/chr(hex($1))/ge;
            print(($subject =~ /$ENV{REGEX}/) ? 1 : 0)' "$subject")" ||
            fail "perl could not use the regex $regex"
        [[ "$got" == "$want" ]] || fail "$subject: want match=$want for $regex, got $got"
    done
}

# What the block editor saves: let through.
check "$path_regex" 1 \
    /wp-json/wp/v2/posts/12/autosaves \
    /wp-json/wp/v2/pages/3 \
    /wp-json/wp/v2/travel-package/7 \
    /wp-json/wp/v2/blocks/5 \
    /wp-json/wp/v2/templates/twentytwentyfive//home \
    /wp-json/wp/v2/navigation/9 \
    /wp-json/wp/v2/widgets/block-2 \
    /blog/wp-json/wp/v2/posts/1

# Comments, however their route is written, other plugins' APIs and
# everything else: still checked.
check "$path_regex" 0 \
    /wp-json/wp/v2/comments \
    /wp-json/wp/v2/comments/4 \
    /wp-json/wp/v2/Comments \
    /wp-json/wp/v2/%63omments/4 \
    /wp-json/wc/v3/products/1 \
    /wp-json/wp/v2/ \
    /api/v2/posts/1 \
    /index.php

check "$route_regex" 1 /wp/v2/posts/12 /wp/v2/travel-package/7 /wp/v2/widgets/block-2
check "$route_regex" 0 /wp/v2/comments /wp/v2/comments/4 /wp/v2/COMMENTS /wc/v3/products/1 /plugin/wp/v2/posts/1

echo "PASS: modsec_wordpress_rules lets the block editor save and keeps comments checked"
