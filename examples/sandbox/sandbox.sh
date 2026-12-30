#!/usr/bin/env bash
# Runs a command of a rule in a container that sees only the workdir and the files of this run.
# Usage in a rule: run = "${var.sandbox} claude -p '...'", stop = "docker kill fabrk-${run.id}"
set -euo pipefail

options=(--rm --init --name "fabrk-$FABRK_RUN_ID" --user "$(id -u):$(id -g)" --volume "$PWD:/work" --workdir /work)

# The files that the command writes for fabrk must exist, or Docker makes directories of them.
# Each of them is a mount, so write them in place: a rename over one fails.
for file in "$FABRK_OUTPUT" "$FABRK_QUESTION" "$FABRK_STATUS"; do
  : >>"$file"
  options+=(--volume "$file:$file")
done
for file in "$FABRK_ANSWERS" "${FABRK_RUNS:-}"; do
  if [[ -n $file ]]; then options+=(--volume "$file:$file:ro"); fi
done

# Only names, so that no value is visible in the list of processes.
for name in $(compgen -e FABRK_) ${SANDBOX_ENV:-}; do
  options+=(--env "$name")
done

exec docker run "${options[@]}" "${SANDBOX_IMAGE:?the image to use}" "$@"
