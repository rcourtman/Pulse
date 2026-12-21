#!/usr/bin/env bash
# Report the compiler embedded in each binary, not the runner's Go version.
# This reads build info without running either measured binary or downloading Go.
set -euo pipefail

out_dir=${1:?memory comparison output directory}

printf '\n### Compilers embedded in the measured builds\n\n'
for side in baseline candidate; do
  binary="$out_dir/pulse-$side"
  compiler=unavailable
  if [[ -f "$binary" ]] &&
     observed=$(GOTOOLCHAIN=local go version "$binary" 2>/dev/null) &&
     [[ "$observed" == "$binary: "* ]]; then
    observed=${observed#"$binary: "}
    # Only one supported version token may enter the Markdown/artifact.
    if [[ "$observed" =~ ^go[0-9]+\.[0-9]+(\.[0-9]+)?((beta|rc)[0-9]+)?$ ]]; then
      compiler=$observed
    fi
  fi
  printf -- '- %s: %s\n' "$side" "$compiler"
done
printf '\nDifferent compilers are a comparison variable; this readback does not attribute RSS changes.\n'
