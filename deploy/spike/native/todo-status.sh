#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Write what the dispatcher and the workflows worker need to know about Status, and print the Todo value. deploy.sh runs this;
# it fails the deploy with a message when something can't be read. Needs SPIKE_STATE_DIR and gh.
#  - $SPIKE_STATE_DIR/todo-status-id: Todo as an issues `status_changed` event carries it. The event has GitHub's native
#    issue Status ({"id": 2, "name": "Backlog"}), not the Projects v2 option id, so Todo is its name (SPIKE_TODO_STATUS,
#    default Todo; a native numeric id works too). env.sh exports it as TODO_STATUS_ID.
#  - $SPIKE_STATE_DIR/status.env: SPIKE_STATUS_PROJECT_ID, _FIELD_ID, _IN_PROGRESS_ID and _IN_REVIEW_ID, read from the Work
#    project's Status field. SetIssueStatus writes the Work project (Projects v2), so these are its ids. env.sh sources it.
# Overrides: SPIKE_PROJECT_OWNER (default tbhb-dev), SPIKE_WORK_PROJECT (a project number; default: the owner's project
# titled "Work").
set -euo pipefail
owner=${SPIKE_PROJECT_OWNER:-tbhb-dev}
die() { echo "todo-status: cannot set the Status ids: $*" >&2; exit 1; }

projects=$(gh project list --owner "$owner" --format json 2>/dev/null) || die "gh project list --owner $owner failed"
num=${SPIKE_WORK_PROJECT:-}
[ -n "$num" ] || num=$(jq -r '[.projects[] | select(.title == "Work")][0].number // empty' <<<"$projects")
[ -n "$num" ] || die "$owner has no project titled Work (set SPIKE_WORK_PROJECT)"
pid=$(jq -r --argjson n "$num" '[.projects[] | select(.number == $n)][0].id // empty' <<<"$projects")
[ -n "$pid" ] || die "$owner has no project number $num"
field=$(gh project field-list "$num" --owner "$owner" --format json 2>/dev/null |
  jq -c '[.fields[] | select(.name == "Status")][0] // empty') || die "gh project field-list $num --owner $owner failed"
[ -n "$field" ] || die "project $num has no Status field"
fid=$(jq -r '.id' <<<"$field")
opt() { jq -r --arg n "$1" '[.options[]? | select(.name | ascii_downcase == $n)][0].id // empty' <<<"$field"; }
ip=$(opt "in progress"); [ -n "$ip" ] || die "the Status field of project $num has no option In Progress"
ir=$(opt "in review"); [ -n "$ir" ] || die "the Status field of project $num has no option In Review"

mkdir -p "$SPIKE_STATE_DIR"
todo=${SPIKE_TODO_STATUS:-Todo}
echo "$todo" >"$SPIKE_STATE_DIR/todo-status-id"
printf 'export SPIKE_STATUS_PROJECT_ID=%s SPIKE_STATUS_FIELD_ID=%s SPIKE_STATUS_IN_PROGRESS_ID=%s SPIKE_STATUS_IN_REVIEW_ID=%s\n' \
  "$pid" "$fid" "$ip" "$ir" >"$SPIKE_STATE_DIR/status.env"
echo "$todo"
