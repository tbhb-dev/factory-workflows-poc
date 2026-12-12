<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright Tony Burns -->

# Spike deployment

Spike only. The native stack runs as plain processes on one host, and nothing else runs: the events edge
(`factory/events`, binary `tbhbdev-events`), the dispatcher (`factory/dispatcher`), the `tbhbdev-workflows` worker
(`factory/workflows`) and the read-only web UI (`factory/ui`, `127.0.0.1:8190`). NATS and the Temporal dev server come
from `native/infra.sh`.

## Changing workflow code

Workflows in flight replay their history on every worker restart, so workflow code must stay deterministic and a
change must not alter the order of commands that existing histories already recorded. Either wrap the change in
`workflow.GetVersion` (keep both branches until no old history is open), or ship it as a new build id under worker
versioning so open workflows finish on the old build (see below).

## Build ids and deploy (native stack)

The edge (`factory/events`) mirrors the production events service: it verifies the signature and publishes the body
unchanged on `events.github.<event>` in the NATS `EVENTS` stream, with the delivery metadata in `Event-*` headers and
`github:<delivery>` as the message ID, so JetStream drops a redelivery. The dispatcher (`dispatcher serve`: durable
consumer `dispatcher`, routes by `routes.yaml`) consumes `events.github.>`, and the `tbhbdev-workflows` worker runs the
workflows. The UI lists them through Temporal visibility and queries.

The workflows worker uses Temporal worker deployment versioning (SDK `DeploymentOptions`, deployment `tbhbdev-workflows`, build id
`b-<first 12 of the commit sha>`, set by `SPIKE_BUILD_ID`). Workflows default to **Pinned**: one in flight finishes on the
build it started on, and a new one starts on the deployment's current version. The build id is in the spike UI (`build …` in the nav bar) and, per workflow, in the Temporal UI.

```sh
native/deploy.sh REF                  # build REF, start the edge, dispatcher, workflows worker and ui on it, make it current
native/watch-main.sh                  # self-deploy: when main's `conclusion` check is green on a new main, run deploy.sh
native/rollback.sh [BUILD_ID]         # the escape hatch, below
```

Builds live in `$SPIKE_STATE_DIR/builds/<id>/`; `deploy/current` and `deploy/previous` name the build ids. A deploy
restarts the edge, dispatcher, workflows worker and ui on the new binaries and keeps the old workflows binary running
worker-only (a *drainer*, pid files `run/drain-workflows-*`) so pinned workflows keep their pollers. Reap a drainer once `temporal worker deployment describe-version`
says the build is `drained`. "Main is green" is the merge queue's `conclusion` check run on the commit main points at, since
`ci.yml` has no `push` trigger.

### Escape hatch: roll back to the previous build

A merged change can break the service that would fix it (the webhook, the worker, the UI). On the host:

```sh
cd deploy/spike && SPIKE_LOCAL_ENV=… native/rollback.sh        # or: native/rollback.sh b-<sha12>
```

It pauses the watcher (`deploy/pause`), restarts the edge, dispatcher, workflows worker and ui from the previous build's binary in `builds/`, makes
that build current, and demotes the broken build to a drainer. It needs only the state folder, the binaries and the
`temporal` CLI. Afterwards: fix main (revert is a human choice), then `rm $SPIKE_STATE_DIR/deploy/pause`. Workflows
pinned to the broken build keep running on its drainer; terminate them by hand if the build is unusable.

## Telemetry

A file-backed OpenTelemetry Collector (contrib, pinned 0.166.0) receives OTLP on `127.0.0.1:4317/4318` and writes traces, metrics and logs as JSON lines, rotated (20 MB, 7 days, 10 backups), to `$SPIKE_STATE_DIR/otel/{traces,metrics,logs}/`. No other exporter and nothing beyond localhost.

- `native/otel.sh install|start|stop|status` (the release binary and its checksum come from the collector's GitHub release; `install` is the one network step). Stop with SIGTERM so the batch flushes.
- Exports carry host-identifying attributes; they never go in the repo.
