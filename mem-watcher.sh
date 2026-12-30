#!/usr/bin/env bash
# mem-watcher.sh: every INTERVAL seconds, records the RAM use of each running registered
# service into services.json (mem_samples, newest WINDOW kept) and sets mem_r to their average.
#
# Usage: ./mem-watcher.sh [path/to/services.json]
# Default: the services.json next to this script.

set -uo pipefail

SERVICES="${1:-$(dirname "$(readlink -f "$0")")/services.json}"
INTERVAL=30 # seconds between samples (tunable)
WINDOW=30   # samples kept per service (tunable)

sample() {
    # 1. read each running service's memory into a JSON object: {"unit.service": KiB, ...}
    local samples='{}'
    local units unit port bytes

    units=$(jq -r '.[] | "\(.systemd_name) \(.port)"' "$SERVICES") || return 1

    while read -r unit port; do
        systemctl --user is-active --quiet "$unit" || continue # not running: skip

        # still starting: systemd says "active" as soon as the process exists, before the app
        # has allocated its memory. Only sample once its port is listening, the same point at
        # which the cacher treats it as up.
        [[ -n "$(ss -Htln "sport = :$port" 2>/dev/null)" ]] || continue

        bytes=$(systemctl --user show -p MemoryCurrent --value "$unit") || continue
        [[ "$bytes" =~ ^[0-9]+$ ]] || continue # "[not set]" or "infinity": no accounting, skip

        samples=$(jq --arg u "$unit" --argjson k $((bytes / 1024)) '. + {($u): $k}' <<<"$samples") || return 1
    done <<<"$units"

    [[ "$samples" == '{}' ]] && return 0 # nothing running: leave the file alone

    # 2. add the samples to services.json in one pass, trim to WINDOW, recompute mem_r
    local tmp
    tmp=$(mktemp "$(dirname "$SERVICES")/.services-XXXXXX.json") || return 1

    if jq --argjson s "$samples" --argjson w "$WINDOW" '
        map(
            if $s[.systemd_name] != null then
                .mem_samples = ((.mem_samples // []) + [$s[.systemd_name]])[-$w:]
                | .mem_r = ((.mem_samples | add) / (.mem_samples | length) | floor)
            else
                .
            end
        )' "$SERVICES" >"$tmp"; then
        chmod 644 "$tmp"
        mv "$tmp" "$SERVICES"

        # 3. one line saying what was sampled and what each mem_r is now (MiB, 1 decimal)
        jq -r --argjson s "$samples" '
            def mib: . / 1024 * 10 | floor / 10;
            [ .[] | select($s[.systemd_name] != null)
              | "\(.systemd_name) \($s[.systemd_name] | mib) MiB (mem_r now \(.mem_r | mib) MiB over \(.mem_samples | length) samples)" ]
            | "sampled " + join(", ")' "$SERVICES"
    else
        rm -f "$tmp"
        return 1
    fi
}

while true; do
    sample || echo "mem-watcher: sampling failed, will retry in ${INTERVAL}s" >&2
    sleep "$INTERVAL"
done
