<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright Tony Burns -->

# ui

The read-only web UI of the factory workflows, moved out of loop-worker and pointed at `factory/workflows`.

- `/` lists the issue, build and PR workflows from Temporal visibility (`WorkflowId STARTS_WITH 'issue/'`, `'build/'`, `'pr/'`). The stage of an issue or PR comes from the workflow's `state` query.
- `/workflow?id=<workflow id>` shows one workflow: its `state` query, its child workflows (`ParentWorkflowId`), and its history (signals, activities, children, the end).
- A build workflow is a stub with no query. Its result shows in its history.
- GET and HEAD only, on loopback. The default address is `127.0.0.1:8190` (`--addr` or `SPIKE_UI_ADDR`). `--temporal` and `--namespace` default to `TEMPORAL_ADDRESS` and `TEMPORAL_NAMESPACE`.

Build it with `go build .` in this directory.
