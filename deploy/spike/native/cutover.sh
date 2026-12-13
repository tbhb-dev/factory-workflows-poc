#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright Tony Burns
# Shared by deploy.sh, rollback.sh and services.sh; source it, do not run it. Needs env.sh sourced (SPIKE_STATE_DIR) and
# the `temporal` CLI. A build lives in $S/builds/<build id>/{tbhbdev-events,dispatcher,tbhbdev-workflows,ui}. Four
# instances run as the current build: edge (factory/events: verifies the GitHub signature, publishes to NATS),
# dispatcher (factory/dispatcher serve: NATS to Temporal), workflows (factory/workflows, the Temporal worker) and ui
# (factory/ui, the read-only web UI). The workflows worker of the build they replace keeps polling, worker-only (a
# "drainer"), so workflows pinned to that build finish on it. Nothing else runs.
S=$SPIKE_STATE_DIR; D=$S/deploy; B=$S/builds
DEPLOYMENT=${SPIKE_DEPLOYMENT:-tbhbdev-workflows}
export SPIKE_DEPLOYMENT=$DEPLOYMENT
INSTANCES="edge dispatcher workflows ui"
# The Temporal namespace of the deployed stack. A name ending in -live runs the workflows in live mode (real reads, writes
# and runs); any other, `default` included, runs the skeleton: Build is an empty stub and PR.review never runs.
NAMESPACE=${SPIKE_NAMESPACE:-workflows-live}
TADDR=${TEMPORAL_ADDRESS:-127.0.0.1:${SPIKE_TEMPORAL_PORT:-7233}}
mkdir -p "$D" "$B" "$S/run" "$S/logs"

tcli() { (cd "$S" && temporal --address "$TADDR" "$@"); }  # the mise shim resolves its version from $S/mise.toml
# take_lock WAIT_SECONDS: mkdir is the portable lock (no flock on macOS); a stale lock names a dead pid and is stolen.
take_lock() {
  for _ in $(seq "$1"); do
    if mkdir "$D/lock.d" 2>/dev/null; then echo $$ >"$D/lock.d/pid"; trap 'rm -rf "$D/lock.d"' EXIT; return 0; fi
    kill -0 "$(cat "$D/lock.d/pid" 2>/dev/null || echo 0)" 2>/dev/null || rm -rf "$D/lock.d"
    sleep 1
  done
  return 1
}
log() { echo "$(date -u +%FT%TZ) deploy: $*" | tee -a "$S/logs/deploy.log"; }
alive_pid() { [ -s "$1" ] && kill -0 "$(cat "$1")" 2>/dev/null; }
stop_pid() { # file: TERM, then KILL after 20 s
  alive_pid "$1" || { rm -f "$1"; return 0; }
  local p; p=$(cat "$1"); kill -TERM "$p" 2>/dev/null || true
  for _ in $(seq 40); do kill -0 "$p" 2>/dev/null || break; sleep 0.5; done
  kill -KILL "$p" 2>/dev/null || true; rm -f "$1"
}
edge_bin() { [ -x "$B/$1/tbhbdev-events" ] && echo tbhbdev-events || echo webhooks; }  # builds from before the rename have webhooks
has_build() { # build id -> 0 when the build has the binaries of the workflows stack (a build from before it has none of them)
  [ -x "$B/$1/$(edge_bin "$1")" ] && [ -x "$B/$1/dispatcher" ] && [ -x "$B/$1/tbhbdev-workflows" ]
}
ui_bin() { [ -x "$B/$1/ui" ] && echo "$B/$1/ui"; }  # a build from before the UI move has no ui
start_inst() { # instance build-id: the instance's process, as that build; "drain-workflows" is the worker only
  local inst=$1 id=$2 pidf=$S/run/$1.pid
  case $inst in
  edge)
    SPIKE_BUILD_ID=$id nohup "$B/$id/$(edge_bin "$id")" --instance edge --addr "127.0.0.1:${SPIKE_WEBHOOK_PORT:-47650}" \
      --repo "$SPIKE_REPO" --secret-file "$SPIKE_WEBHOOK_SECRET_FILE" --nats "${NATS_URL:-nats://127.0.0.1:4222}" \
      >>"$S/logs/edge.log" 2>&1 & ;;
  dispatcher)
    SPIKE_BUILD_ID=$id nohup "$B/$id/dispatcher" serve --temporal "$TADDR" --nats "${NATS_URL:-nats://127.0.0.1:4222}" \
      --parks "$S/parks" --namespace "$NAMESPACE" >>"$S/logs/dispatcher.log" 2>&1 & ;;
  workflows)
    SPIKE_BUILD_ID=$id nohup "$B/$id/tbhbdev-workflows" --addr "$TADDR" --namespace "$NAMESPACE" >>"$S/logs/workflows.log" 2>&1 & ;;
  ui)
    [ -n "$(ui_bin "$id")" ] || { log "build $id has no ui binary; ui not started"; return 0; }
    SPIKE_BUILD_ID=$id nohup "$B/$id/ui" --addr "127.0.0.1:${SPIKE_UI_PORT:-8190}" --temporal "$TADDR" --namespace "$NAMESPACE" \
      >>"$S/logs/ui.log" 2>&1 & ;;
  drain-workflows)
    pidf=$S/run/drain-workflows-$id.pid
    SPIKE_BUILD_ID=$id nohup "$B/$id/tbhbdev-workflows" --addr "$TADDR" --namespace "$NAMESPACE" >>"$S/logs/drain-workflows-$id.log" 2>&1 & ;;
  esac
  echo $! >"$pidf"; log "started $inst on build $id pid $!"
}
wait_pollers() { # build id: the build's workflow task queue lists pollers (a versioned worker is described by its version)
  for _ in $(seq 40); do
    tcli worker deployment describe-version --namespace "$NAMESPACE" --deployment-name "$DEPLOYMENT" --build-id "$1" 2>/dev/null | grep -qE '^[[:space:]]+workflows[[:space:]]+workflow' && return 0
    sleep 1
  done
  return 1
}
wait_serving() { # dispatcher-log-offset: the processes are up, the edge accepts connections and the
  # dispatcher has logged "serving" (its JetStream subscription exists) since this start. A process that exited fails at once.
  local port=${SPIKE_WEBHOOK_PORT:-47650} edge=0 disp=0
  for _ in $(seq 40); do
    alive_pid "$S/run/edge.pid" && alive_pid "$S/run/dispatcher.pid" || return 1
    (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null && edge=1
    tail -c "+$(($1 + 1))" "$S/logs/dispatcher.log" 2>/dev/null | grep -q 'INFO serving' && disp=1
    # a build without a ui binary starts none (no pid file); a ui that was started and died (port taken) fails the deploy
    local ui=1
    if [ -e "$S/run/ui.pid" ]; then alive_pid "$S/run/ui.pid" || return 1; (exec 3<>"/dev/tcp/127.0.0.1/${SPIKE_UI_PORT:-8190}") 2>/dev/null || ui=0; fi
    [ $edge = 1 ] && [ $disp = 1 ] && [ $ui = 1 ] && return 0
    sleep 1
  done
  return 1
}
restore_old() { # old-id: stop the new build, start OLD's instances again (nothing was made current)
  local old=$1
  for i in $INSTANCES; do stop_pid "$S/run/$i.pid"; done
  if [ -n "$old" ] && has_build "$old"; then
    stop_pid "$S/run/drain-workflows-$old.pid"
    for i in $INSTANCES; do start_inst "$i" "$old"; done
    log "restored $old (nothing was made current)"
  fi
}

ensure_namespace() { # a fresh namespace has no workflows: create it once (a dev server has only `default`)
  tcli operator namespace describe "$NAMESPACE" >/dev/null 2>&1 && return 0
  tcli operator namespace create "$NAMESPACE" >>"$S/logs/deploy.log" 2>&1 && log "created Temporal namespace $NAMESPACE"
}

# cutover NEW_ID: make NEW_ID the current build. Used for a deploy and, with the previous id, for a rollback.
cutover() {
  local new=$1 old; old=$(cat "$D/current" 2>/dev/null || true)
  has_build "$new" || { log "build $new is missing tbhbdev-events, dispatcher or tbhbdev-workflows; it is not started"; return 1; }
  ensure_namespace || { log "cannot create Temporal namespace $NAMESPACE"; return 1; }
  # A drainer already running for NEW (a rollback target) is replaced by the full worker below.
  stop_pid "$S/run/drain-workflows-$new.pid"
  if [ "$old" = "$new" ]; then log "build $new is already current; restarting"; fi
  # The old worker hands its pinned workflows to a drainer when the old build has a workflows worker.
  if [ -n "$old" ] && [ "$old" != "$new" ] && alive_pid "$S/run/workflows.pid"; then
    stop_pid "$S/run/workflows.pid"
    if has_build "$old"; then start_inst drain-workflows "$old"
    else log "build $old has no workflows worker: no drainer"; fi
  else stop_pid "$S/run/workflows.pid"; fi
  # The edge, the dispatcher and the ui are not versioned; they restart on the new build (their ports are freed first).
  for i in edge dispatcher ui; do stop_pid "$S/run/$i.pid"; done
  local doff
  doff=$(wc -c <"$S/logs/dispatcher.log" 2>/dev/null || echo 0)
  for i in $INSTANCES; do start_inst "$i" "$new"; done
  if ! wait_pollers "$new"; then
    log "build $new never registered pollers; stopping it"
    restore_old "$old"; return 1
  fi
  if ! wait_serving "$doff"; then
    log "build $new: the webhook listener or the dispatcher subscription did not come up; stopping it"
    restore_old "$old"; return 1
  fi
  tcli worker deployment set-current-version --namespace "$NAMESPACE" --deployment-name "$DEPLOYMENT" --build-id "$new" --yes >>"$S/logs/deploy.log" 2>&1 ||
    { log "set-current-version $new failed; stopping it"; restore_old "$old"; return 1; }
  [ -n "$old" ] && [ "$old" != "$new" ] && echo "$old" >"$D/previous"
  echo "$new" >"$D/current"
  log "current build is now $new (previous ${old:-none})"
}
