#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright Tony Burns
# Read the option id of Todo in the Status field of the Work project with gh, write it to $SPIKE_STATE_DIR/todo-status-id
# (env.sh exports it as TODO_STATUS_ID to every instance) and print it. deploy.sh runs this; it fails the deploy with a
# message when the id can't be read. Needs SPIKE_STATE_DIR. Overrides: SPIKE_PROJECT_OWNER (default tbhb-dev),
# SPIKE_WORK_PROJECT (a project number; default: the owner's project titled "Work").
set -euo pipefail
owner=${SPIKE_PROJECT_OWNER:-tbhb-dev}
die() { echo "todo-status: cannot set TODO_STATUS_ID: $*" >&2; exit 1; }

num=${SPIKE_WORK_PROJECT:-}
if [ -z "$num" ]; then
  num=$(gh project list --owner "$owner" --format json 2>/dev/null | jq -r '[.projects[] | select(.title == "Work")][0].number // empty') ||
    die "gh project list --owner $owner failed"
  [ -n "$num" ] || die "$owner has no project titled Work (set SPIKE_WORK_PROJECT)"
fi
id=$(gh project field-list "$num" --owner "$owner" --format json 2>/dev/null |
  jq -r '[.fields[] | select(.name == "Status") | .options[]? | select(.name == "Todo")][0].id // empty') ||
  die "gh project field-list $num --owner $owner failed"
[ -n "$id" ] || die "project $num has no Status option named Todo"

mkdir -p "$SPIKE_STATE_DIR"
echo "$id" >"$SPIKE_STATE_DIR/todo-status-id"
echo "$id"
