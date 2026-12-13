# SPDX-License-Identifier: Apache-2.0
# Copyright Tony Burns

# Fast preflight. Fails with one line per problem, in seconds, before Bazel starts.
# Usage: tools/preflight.sh BASE_SHA HEAD_REF
set -euo pipefail
base=${1:?base sha} head_ref=${2:-}
rc=0

# Every source file carries the SPDX header (the monorepo's REUSE rule, in miniature).
while IFS= read -r f; do
  [[ -f $f ]] || continue
  case $f in
    *.go|*.py|*.bazel|*.bzl|*.sh|*.yml|*.toml|*.md|.bazelrc|.gitignore|go.work) ;;
    *) continue ;;
  esac
  if ! head -n 3 "$f" | grep -q 'SPDX-License-Identifier: Apache-2.0'; then
    echo "::error file=$f::missing SPDX-License-Identifier header"; rc=1
  fi
done < <(git diff --name-only "$base" HEAD)

# gofmt on changed Go files, and a Python compile check on changed Python files.
mapfile -t go_files < <(git diff --name-only --diff-filter=d "$base" HEAD -- '*.go')
if ((${#go_files[@]})) && command -v gofmt >/dev/null; then
  bad=$(gofmt -l "${go_files[@]}" || true)
  if [[ -n $bad ]]; then echo "::error::gofmt needed: $bad"; rc=1; fi
fi
mapfile -t py_files < <(git diff --name-only --diff-filter=d "$base" HEAD -- '*.py')
if ((${#py_files[@]})); then
  python3 -m py_compile "${py_files[@]}" || rc=1
fi
exit $rc
