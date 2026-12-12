#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright Tony Burns
# Usage: services.sh start|stop|kill NAME   (NAME: edge | dispatcher | workflows | ui)   |  services.sh status
# Starts an instance as the current build (deploy/current). deploy.sh and rollback.sh normally do this.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); export SPIKE_LOCAL_ENV=${SPIKE_LOCAL_ENV:-}; . "$here/env.sh"; . "$here/cutover.sh"
alive() { alive_pid "$S/run/$1.pid"; }
case "${1:-}" in
start)
  alive "$2" && { echo "$2 already up"; exit 0; }
  cur=$(cat "$D/current" 2>/dev/null || true); [ -n "$cur" ] || { echo "no current build: run deploy.sh first" >&2; exit 1; }
  start_inst "$2" "$cur" ;;
stop) stop_pid "$S/run/$2.pid" ;;
kill) alive "$2" && kill -KILL "$(cat "$S/run/$2.pid")"; rm -f "$S/run/$2.pid" ;;
status) for n in $INSTANCES; do alive "$n" && echo "$n up pid $(cat "$S/run/$n.pid")" || echo "$n down"; done ;;
*) echo "usage: services.sh start|stop|kill NAME | status" >&2; exit 2 ;;
esac
