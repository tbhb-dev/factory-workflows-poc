# SPDX-License-Identifier: Apache-2.0
# Copyright Tony Burns
# Source me. Values here are names of local files and ids that are public on the App's page; no secrets.
# The App key is not on disk: serve reads it from 1Password Connect at startup (SPIKE_APP_OP_REF, set in SPIKE_LOCAL_ENV).
# Names of this machine (agent hosts, a tmux pane) live in a file that is not in the repo: SPIKE_LOCAL_ENV.
[ -n "${SPIKE_LOCAL_ENV:-}" ] && . "$SPIKE_LOCAL_ENV"
export SPIKE_STATE_DIR=${SPIKE_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/pr-workflow-spike}
export SPIKE_WEBHOOK_SECRET_FILE=$SPIKE_STATE_DIR/secrets/webhook.secret
export SPIKE_GITHUB_APP_ID=6137721
export SPIKE_GITHUB_INSTALLATION_ID=190959502
export SPIKE_CLAUDE_TOKEN_FILE=${SPIKE_CLAUDE_TOKEN_FILE:-/Users/tony/.config/claude-agent/oauth-token.secondary}
# todo-status.sh (run by deploy.sh) writes Todo as a status_changed event carries it (todo-status-id) and the Work project's
# SPIKE_STATUS_* ids for SetIssueStatus (status.env); both are unset until a deploy has run.
[ -s "$SPIKE_STATE_DIR/todo-status-id" ] && export TODO_STATUS_ID=${TODO_STATUS_ID:-$(cat "$SPIKE_STATE_DIR/todo-status-id")}
[ -s "$SPIKE_STATE_DIR/status.env" ] && . "$SPIKE_STATE_DIR/status.env"
export SPIKE_REPO=${SPIKE_REPO:-tbhb-dev/factory-workflows-poc}  # keep equal to client.Repo
# Ports are overridable so a second stack (a test) can run beside the real one. Same names as the open PR #119.
export SPIKE_NATS_PORT=${SPIKE_NATS_PORT:-4222} SPIKE_TEMPORAL_PORT=${SPIKE_TEMPORAL_PORT:-7233} SPIKE_TEMPORAL_UI_PORT=${SPIKE_TEMPORAL_UI_PORT:-8233}
export SPIKE_WEBHOOK_PORT=${SPIKE_WEBHOOK_PORT:-47650} SPIKE_UI_PORT=${SPIKE_UI_PORT:-8190}
export TEMPORAL_ADDRESS=${TEMPORAL_ADDRESS:-127.0.0.1:$SPIKE_TEMPORAL_PORT}
export NATS_URL=${NATS_URL:-nats://127.0.0.1:$SPIKE_NATS_PORT}
