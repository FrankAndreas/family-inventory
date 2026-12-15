#!/usr/bin/env bash
# The memory a backend uses, from /proc/<pid>/status: VmRSS (split into RssAnon and RssFile), VmSwap and the sums
# (swap counted, so a process pushed out to swap doesn't look small). For a container, its main process (on a NAS:
# run it with sudo).
#   scripts/measure-memory.sh <pid|container>
set -euo pipefail

if [ $# -ne 1 ]; then
    echo "usage: $0 <pid|container>" >&2
    exit 2
fi
if [[ "$1" =~ ^[0-9]+$ ]]; then
    pid="$1"
else
    pid="$(docker inspect -f '{{.State.Pid}}' "$1")"
    if [ "$pid" = 0 ]; then
        echo "container $1 is not running" >&2
        exit 1
    fi
fi

status="/proc/$pid/status"
if [ ! -r "$status" ]; then
    echo "cannot read $status" >&2
    exit 1
fi
awk -v pid="$pid" '
    /^Name:/ { name = $2 }
    /^VmRSS:/ { rss = $2 }
    /^RssAnon:/ { anon = $2 }
    /^RssFile:/ { file = $2 }
    /^VmSwap:/ { swap = $2 }
    function line(label, kb) { printf "%-17s %8d kB  %7.1f MiB\n", label, kb, kb / 1024 }
    END {
        printf "%s (pid %s)\n", name, pid
        line("VmRSS", rss)
        line("  RssAnon", anon)
        line("  RssFile", file)
        line("VmSwap", swap)
        line("VmRSS + VmSwap", rss + swap)
        line("RssAnon + VmSwap", anon + swap)
        print "RssAnon + VmSwap is the memory that competes for RAM and swap; RssFile is mapped files (shared"
        print "libraries such as libvips), which the kernel drops and reads again rather than swapping."
    }' "$status"
