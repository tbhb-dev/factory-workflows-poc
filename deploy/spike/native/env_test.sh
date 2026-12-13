#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright Tony Burns
# Tests for the deploy environment: the Claude token file, TODO_STATUS_ID and the SPIKE_STATUS_* ids. Usage: bash env_test.sh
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
"project list") echo '{"projects":[{"number":3,"id":"PVT_old","title":"Old"},{"number":7,"id":"PVT_work","title":"Work"}]}' ;;
"project field-list")
  [ "$3" = 7 ] || { echo "wrong project $3" >&2; exit 1; }
  case $GH_MODE in
  ok) echo '{"fields":[{"id":"F_t","name":"Title"},{"id":"F_s","name":"Status","options":[{"id":"aaa","name":"Backlog"},{"id":"f75ad846","name":"Todo"},{"id":"bbb","name":"In progress"},{"id":"ccc","name":"In review"}]}]}' ;;
  noreview) echo '{"fields":[{"id":"F_s","name":"Status","options":[{"id":"aaa","name":"Backlog"},{"id":"bbb","name":"In progress"}]}]}' ;;
  esac ;;
*) exit 1 ;;
esac
GH
chmod +x "$tmp/bin/gh"
export PATH=$tmp/bin:$PATH SPIKE_STATE_DIR=$tmp/state; unset SPIKE_LOCAL_ENV TODO_STATUS_ID SPIKE_CLAUDE_TOKEN_FILE
mkdir -p "$SPIKE_STATE_DIR"

got=$(. "$here/env.sh"; echo "${SPIKE_CLAUDE_TOKEN_FILE-unset}")
check "token file" "$got" /Users/tony/.config/claude-agent/oauth-token.secondary

got=$(. "$here/env.sh"; echo "${TODO_STATUS_ID-unset}/${SPIKE_STATUS_PROJECT_ID-unset}")
check "nothing before a deploy" "$got" unset/unset

# Todo is the name a status_changed event carries ({"id": 2, "name": "Backlog"}), not the Projects v2 option id (f75ad846).
out=$(GH_MODE=ok "$here/todo-status.sh" 2>&1); rc=$?
check "resolve rc" "$rc" 0
check "resolve prints Todo by name" "$out" Todo
got=$(. "$here/env.sh"; echo "$TODO_STATUS_ID $SPIKE_STATUS_PROJECT_ID $SPIKE_STATUS_FIELD_ID $SPIKE_STATUS_IN_PROGRESS_ID $SPIKE_STATUS_IN_REVIEW_ID")
check "env.sh exports Todo and the Work project's ids" "$got" "Todo PVT_work F_s bbb ccc"

out=$(SPIKE_TODO_STATUS=3 GH_MODE=ok "$here/todo-status.sh" 2>&1)
check "a native numeric id can be named" "$out" 3

rm -f "$SPIKE_STATE_DIR/todo-status-id" "$SPIKE_STATE_DIR/status.env"
out=$(GH_MODE=noreview "$here/todo-status.sh" 2>&1); rc=$?
check "no In Review option fails" "$rc" 1
case $out in *"In Review"*) check "failure message" ok ok ;; *) check "failure message" "$out" "mentions In Review" ;; esac
check "no file left behind" "$(ls "$SPIKE_STATE_DIR")" ""

exit $fail
