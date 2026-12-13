#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright Tony Burns
# Build a ref of the spike repo and make it the current build: the events edge, the dispatcher, the workflows worker and the ui.
# Workflows in flight finish on the build they started on (worker deployment versioning, Pinned); new ones start on this build.
# Usage: deploy.sh [--from PATH_OR_URL] REF      (default source: the public repo's origin)
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
export SPIKE_LOCAL_ENV=${SPIKE_LOCAL_ENV:-}; . "$here/env.sh"; . "$here/cutover.sh"
from=${SPIKE_DEPLOY_REMOTE:-https://github.com/$SPIKE_REPO.git}
while [ $# -gt 1 ]; do case $1 in --from) from=$2; shift 2 ;; *) break ;; esac; done
ref=${1:?usage: deploy.sh [--from PATH] REF}
take_lock 1 || { log "another deploy or rollback is running"; exit 1; }

# The dispatcher drops every Status change without Todo's value, and SetIssueStatus is a stub without the Work project's
# ids: write both now, or fail the deploy before building.
todo=$("$here/todo-status.sh") || exit 1
export TODO_STATUS_ID=$todo
. "$SPIKE_STATE_DIR/status.env"

src=$D/src
[ -d "$src/.git" ] || git clone -q --no-checkout "$from" "$src"
git -C "$src" fetch -q "$from" "$ref"
sha=$(git -C "$src" rev-parse FETCH_HEAD); id=b-${sha:0:12}
git -C "$src" checkout -q --detach "$sha"
log "building $id from $ref"
mkdir -p "$B/$id"
(cd "$src/factory/events" && go build -o "$B/$id/tbhbdev-events" ./cmd/tbhbdev-events)
(cd "$src/factory/dispatcher" && go build -o "$B/$id/dispatcher" .)
(cd "$src/factory/workflows" && go build -o "$B/$id/tbhbdev-workflows" ./cmd/tbhbdev-workflows)
(cd "$src/factory/ui" && go build -o "$B/$id/ui" .)

cutover "$id"
mkdir -p "$S/bin"
for n in tbhbdev-events dispatcher tbhbdev-workflows ui; do ln -sfn "$B/$id/$n" "$S/bin/$n.current"; done
