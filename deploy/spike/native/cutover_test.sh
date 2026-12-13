#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright Tony Burns
# Tests that the deployed stack runs in the live namespace: every instance gets --namespace, the worker deployment calls
# name it, and the namespace is created when missing. Fake binaries record their arguments. Usage: bash cutover_test.sh
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
fail=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$3] got [$2]"; fail=1; fi; }

mkdir "$tmp/bin"
cat >"$tmp/bin/temporal" <<'T'
#!/bin/sh
echo "$*" >>"$TMP_CALLS"
case "$*" in *"namespace describe"*) [ -e "$TMP_HAVE_NS" ] ;; *"namespace create"*) touch "$TMP_HAVE_NS" ;; esac
T
chmod +x "$tmp/bin/temporal"
export PATH=$tmp/bin:$PATH SPIKE_STATE_DIR=$tmp/state TMP_CALLS=$tmp/calls TMP_HAVE_NS=$tmp/have-ns
unset SPIKE_LOCAL_ENV SPIKE_NAMESPACE
mkdir -p "$SPIKE_STATE_DIR/builds/b-1"
for n in tbhbdev-events dispatcher tbhbdev-workflows ui; do
  printf '#!/bin/sh\necho "$0 $*" >>"$TMP_ARGS"\nsleep 30\n' >"$SPIKE_STATE_DIR/builds/b-1/$n"; chmod +x "$SPIKE_STATE_DIR/builds/b-1/$n"
done
export TMP_ARGS=$tmp/args
. "$here/env.sh"; . "$here/cutover.sh"
trap 'for f in "$S"/run/*.pid; do kill "$(cat "$f")" 2>/dev/null; done; rm -rf "$tmp"' EXIT

check "the default namespace is live" "$NAMESPACE" workflows-live
case $NAMESPACE in *-live) check "mode.FromNamespace would say live" ok ok ;; *) check "mode.FromNamespace would say live" "$NAMESPACE" "*-live" ;; esac

check "namespace missing: create" "$(ensure_namespace >/dev/null; grep -c 'operator namespace create workflows-live' "$TMP_CALLS")" 1
ensure_namespace >/dev/null
check "namespace present: no second create" "$(grep -c 'operator namespace create' "$TMP_CALLS")" 1

for i in dispatcher workflows ui drain-workflows; do start_inst "$i" b-1 >/dev/null; done
sleep 1
for n in dispatcher tbhbdev-workflows ui; do
  check "$n gets --namespace" "$(grep -c -- "/$n .*--namespace workflows-live" "$TMP_ARGS")" "$(if [ $n = tbhbdev-workflows ]; then echo 2; else echo 1; fi)"
done

: >"$TMP_CALLS"; sleep() { :; }; wait_pollers b-1 >/dev/null 2>&1; unset -f sleep
check "describe-version names the namespace" "$(grep -c 'describe-version' "$TMP_CALLS") $(grep -c -- 'describe-version --namespace workflows-live' "$TMP_CALLS")" "40 40"

SPIKE_NAMESPACE=other-live; . "$here/cutover.sh"
check "SPIKE_NAMESPACE overrides" "$NAMESPACE" other-live

exit $fail
