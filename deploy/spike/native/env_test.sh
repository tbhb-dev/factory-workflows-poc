#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright Tony Burns
# Tests for the deploy environment: the Claude token file and TODO_STATUS_ID. Usage: bash env_test.sh
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
fail=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$3] got [$2]"; fail=1; fi; }

# A fake gh: GH_MODE picks what it prints.
mkdir "$tmp/bin"
cat >"$tmp/bin/gh" <<'GH'
#!/bin/sh
case "$1 $2" in
"project list") echo '{"projects":[{"number":3,"title":"Old"},{"number":7,"title":"Work"}]}' ;;
"project field-list")
  [ "$3" = 7 ] || { echo "wrong project $3" >&2; exit 1; }
  case $GH_MODE in
  ok) echo '{"fields":[{"name":"Title"},{"name":"Status","options":[{"id":"aaa","name":"Backlog"},{"id":"f75ad846","name":"Todo"}]}]}' ;;
  notodo) echo '{"fields":[{"name":"Status","options":[{"id":"aaa","name":"Backlog"}]}]}' ;;
  esac ;;
*) exit 1 ;;
esac
GH
chmod +x "$tmp/bin/gh"
export PATH=$tmp/bin:$PATH SPIKE_STATE_DIR=$tmp/state; unset SPIKE_LOCAL_ENV TODO_STATUS_ID SPIKE_CLAUDE_TOKEN_FILE
mkdir -p "$SPIKE_STATE_DIR"

got=$(. "$here/env.sh"; echo "${SPIKE_CLAUDE_TOKEN_FILE-unset}")
check "token file" "$got" /Users/tony/.config/claude-agent/oauth-token.secondary

got=$(. "$here/env.sh"; echo "${TODO_STATUS_ID-unset}")
check "no id before a deploy" "$got" unset

out=$(GH_MODE=ok "$here/todo-status.sh" 2>&1); rc=$?
check "resolve rc" "$rc" 0
check "resolve prints the Todo option id" "$out" f75ad846
got=$(. "$here/env.sh"; echo "${TODO_STATUS_ID-unset}")
check "env.sh exports the resolved id" "$got" f75ad846

rm -f "$SPIKE_STATE_DIR/todo-status-id"
out=$(GH_MODE=notodo "$here/todo-status.sh" 2>&1); rc=$?
check "no Todo option fails" "$rc" 1
case $out in *TODO_STATUS_ID*Todo*) check "failure message" ok ok ;; *) check "failure message" "$out" "mentions TODO_STATUS_ID and Todo" ;; esac
check "no file left behind" "$(ls "$SPIKE_STATE_DIR")" ""

exit $fail
