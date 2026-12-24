#!/usr/bin/env bash
# check-bench-regression.sh — Parse benchstat output for significant regressions.
#
# Usage: bash scripts/check-bench-regression.sh [--flagged FILE | --confirm FILE] <benchstat-output-file>
# Exits 0 if no regressions >10% with p<0.05, exits 1 otherwise. More time,
# bytes/op and allocs/op are worse; less byte throughput is worse. A significant
# increase from zero in a cost metric is also a regression: the percent change
# is undefined. Comparisons with missing pairs or fewer than 10 samples on
# either side are rejected.
#
# --flagged FILE also writes the regressed rows there, one per line as package,
# metric, benchmark and row separated by tabs. Incomplete evidence leaves it
# empty, so it can never be retried as if it were a measured regression.
# --confirm FILE reads those rows back and judges the comparison as a second,
# independent set: a row regresses only when both sets flag it by the rules
# above. A flagged row the second set did not measure is missing evidence.
#
# Expected input: benchstat comparison output containing lines like:
#   BenchmarkName-N  1.23µ ± 1%  1.45µ ± 2%  +17.89% (p=0.001 n=10)

set -euo pipefail

THRESHOLD=10   # percent
P_MAX="0.05"   # p-value significance level
MIN_SAMPLES=10  # benchstat's documented minimum for meaningful comparisons

FLAGGED_OUT=""
CONFIRM_IN=""
case "${1:-}" in
  --flagged) FLAGGED_OUT="${2:-}"; shift 2 || true ;;
  --confirm) CONFIRM_IN="${2:-}"; shift 2 || true
    if [ ! -s "$CONFIRM_IN" ]; then
      echo "Error: no flagged rows to confirm: $CONFIRM_IN"
      exit 1
    fi ;;
esac
COMPARISON_FILE="${1:-}"
if [ "$#" -ne 1 ] || [ -z "$COMPARISON_FILE" ]; then
  echo "Usage: $0 [--flagged FILE | --confirm FILE] <benchstat-output-file>"
  exit 1
fi
if [ -n "$FLAGGED_OUT" ]; then
  : > "$FLAGGED_OUT"
fi

if [ ! -f "$COMPARISON_FILE" ]; then
  echo "Error: comparison file not found: $COMPARISON_FILE"
  exit 1
fi

TMPFILE=$(mktemp)
LOW_SAMPLE_FILE=$(mktemp)
ROWS_FILE=$(mktemp)
CONFIRMED_FILE=$(mktemp)
CLEARED_FILE=$(mktemp)
trap 'rm -f "$TMPFILE" "$LOW_SAMPLE_FILE" "$ROWS_FILE" "$CONFIRMED_FILE" "$CLEARED_FILE"' EXIT

# Parse the evidence and judge the same delta field, not a sign elsewhere in
# the row (for example in a benchmark label). Incomplete evidence takes
# precedence over the regression verdict below.
LC_ALL=C awk -v minimum="$MIN_SAMPLES" -v threshold="$THRESHOLD" -v p_max="$P_MAX" \
  -v insufficient="$LOW_SAMPLE_FILE" -v findings="$TMPFILE" -v measured="$ROWS_FILE" '
BEGIN {
  number = "[0-9]+(\\.[0-9]+)?"
  scale = "(m|µ|n|p|f|a|z|y|[kKMGTPEZY]i?)?"
  interval = "(" number "%|\\?|∞)([[:space:]]+(⁰|¹|²|³|⁴|⁵|⁶|⁷|⁸|⁹)+)?"
}
# When benchstat prints ? for the delta, require two real measurement columns
# with a zero base and a positive candidate. A ? in an interval is allowed:
# benchstat cannot express a relative interval around some near-zero medians.
function zero_to_positive(prefix, columns, candidate) {
  if (split(prefix, columns, /[[:space:]]+±[[:space:]]+/) != 3 ||
      columns[1] !~ ("^[^[:space:]]+[[:space:]]+0(\\.0+)?" scale "$") ||
      columns[2] !~ ("^" interval "[[:space:]]+" number scale "$") ||
      columns[3] !~ ("^" interval "$")) {
    return 0
  }
  candidate = columns[2]
  sub(/^.*[[:space:]]/, "", candidate)
  return candidate + 0 > 0
}
{
  row = $0
  sub(/^[[:space:]]+/, "", row)
  if (row ~ /^pkg: /) {
    package = row
    sub(/^pkg:[[:space:]]+/, "", package)
    sub(/[[:space:]]+$/, "", package)
    next
  }
  # Go SetBytes reports throughput (normally tidied to B/s), where a
  # decrease is worse. Other metrics and headerless input are costs.
  if (row ~ /^(│|\|).*vs base/) {
    header = row
    gsub(/│/, "|", header)
    if (split(header, columns, /\|/) >= 3) {
      metric = columns[2]
      gsub(/^[[:space:]]+|[[:space:]]+$/, "", metric)
      higher_is_better = (metric ~ /^([kKMGTPE]i?)?B\/s$/)
    }
    next
  }
  if (row !~ /^[^[:space:]]+[[:space:]]+[0-9]/ ||
      row ~ /^[^[:space:]]+:[[:space:]]/ || row ~ /^geomean[[:space:]]/) {
    next
  }
  rows++
  # Benchstat leaves one measurement column blank when a benchmark or metric
  # exists on only one side. Do not guess the missing side from padding.
  if (row ~ ("^[^[:space:]]+[[:space:]]+" number scale "[[:space:]]+±[[:space:]]+" interval "[[:space:]]*$")) {
    print "Missing paired measurement: " row > insufficient
    unpaired++
    next
  }
  intervals = row
  # Only a change rounded to zero can be unsigned. Match the entire delta
  # token so its suffix cannot impersonate a zero.
  if (gsub(/±/, "", intervals) != 2 ||
      !match(row, /[[:space:]]+(~|0(\.0+)?%|[-+][0-9]+(\.[0-9]+)?%|\?)[[:space:]]+\(p=[0-9]+\.[0-9]+ (n=[0-9]+|n1=[0-9]+ n2=[0-9]+)\)/)) {
    print "Unpaired or malformed benchmark: " row > insufficient
    next
  }
  prefix = substr(row, 1, RSTART-1)
  comparison = substr(row, RSTART, RLENGTH)
  delta = comparison
  sub(/^[[:space:]]+/, "", delta)
  sub(/[[:space:]].*$/, "", delta)
  if (delta == "?" && !zero_to_positive(prefix)) {
    print "Cannot determine direction of undefined benchmark delta: " row > insufficient
    next
  }
  match(comparison, /p=[0-9]+\.[0-9]+/)
  pvalue = substr(comparison, RSTART+2, RLENGTH-2) + 0
  if (pvalue > 1) {
    print "Invalid p-value: " row > insufficient
    next
  }
  if (match(comparison, /n=[0-9]+/)) {
    samples = substr(comparison, RSTART+2, RLENGTH-2) + 0
    other_samples = samples
  } else {
    match(comparison, /n1=[0-9]+/)
    samples = substr(comparison, RSTART+3, RLENGTH-3) + 0
    match(comparison, /n2=[0-9]+/)
    other_samples = substr(comparison, RSTART+3, RLENGTH-3) + 0
  }
  if (samples < minimum || other_samples < minimum) {
    print "Under-sampled benchmark: " row > insufficient
    next
  }
  label = metric == "" ? "" : "[" metric "] "
  name = row
  sub(/[[:space:]].*$/, "", name)
  key = package "\t" metric "\t" name "\t"
  print key label row > measured
  if (pvalue >= p_max) {
    next
  }
  if (delta == "?") {
    if (!higher_is_better) {
      print key label row " (zero baseline; percent change undefined)" > findings
    }
  } else if (delta ~ /^[-+]/) {
    pct = delta + 0
    if ((higher_is_better ? -pct : pct) > threshold) {
      print key label row > findings
    }
  }
}
END {
  if (rows == 0) {
    print "No paired benchmark comparisons found." > insufficient
  }
  if (unpaired) {
    print "Check bench-baseline.txt and bench-results.txt for missing or renamed series." > insufficient
    print "For an intentional new series, land the benchmark fixture before measuring a code change against it." > insufficient
  }
}' "$COMPARISON_FILE"

# Judge each first-set row by the second set's own verdict on the same row.
if [ -n "$CONFIRM_IN" ]; then
  LC_ALL=C awk -F '\t' -v confirmed="$CONFIRMED_FILE" -v cleared="$CLEARED_FILE" \
    -v insufficient="$LOW_SAMPLE_FILE" '
  function text(line) {
    sub(/^[^\t]*\t[^\t]*\t[^\t]*\t/, "", line)
    return line
  }
  { key = $1 FS $2 FS $3 }
  FILENAME == ARGV[1] { second[key] = text($0); next }
  FILENAME == ARGV[2] { flagged[key]; next }
  !(key in second) { print "Flagged row missing from the confirmation: " text($0) >> insufficient; next }
  {
    out = (key in flagged) ? confirmed : cleared
    print $1 > out
    print "  first:  " text($0) > out
    print "  second: " second[key] > out
  }' "$ROWS_FILE" "$TMPFILE" "$CONFIRM_IN"
fi

low_sample_count=$(wc -l < "$LOW_SAMPLE_FILE" | tr -d ' ')
if [ "$low_sample_count" -ne 0 ]; then
  echo "BENCHMARK EVIDENCE INSUFFICIENT"
  echo "==============================="
  echo "Every measured row needs a complete comparison with at least ${MIN_SAMPLES} samples per side:"
  sed 's/^/  /' "$LOW_SAMPLE_FILE"
  exit 1
fi

if [ -n "$CONFIRM_IN" ]; then
  if [ -s "$CLEARED_FILE" ]; then
    echo "Flagged once and not confirmed by the second set:"
    sed 's/^/  /' "$CLEARED_FILE"
    echo ""
  fi
  if [ ! -s "$CONFIRMED_FILE" ]; then
    echo "No benchmark regressed in both independent sets (threshold: >${THRESHOLD}% or cost increase from zero, p<${P_MAX})."
    exit 0
  fi
  echo "BENCHMARK REGRESSION DETECTED"
  echo "============================="
  echo "Threshold: >${THRESHOLD}% or cost increase from zero, with p<${P_MAX}, in both independent sets"
  echo ""
  sed 's/^/  /' "$CONFIRMED_FILE"
  exit 1
fi

count=$(wc -l < "$TMPFILE" | tr -d ' ')

if [ "$count" -eq 0 ]; then
  echo "No significant benchmark regressions detected (threshold: >${THRESHOLD}% or cost increase from zero, p<${P_MAX})."
  exit 0
else
  if [ -n "$FLAGGED_OUT" ]; then
    cp "$TMPFILE" "$FLAGGED_OUT"
    echo "BENCHMARKS FLAGGED BY THE FIRST SET"
    echo "==================================="
  else
    echo "BENCHMARK REGRESSION DETECTED"
    echo "============================="
  fi
  echo "Threshold: >${THRESHOLD}% or cost increase from zero, with p<${P_MAX}"
  echo ""
  echo "$count regressed benchmark(s):"
  cut -f4- "$TMPFILE" | sed 's/^/  /'
  echo ""
  if [ -n "$FLAGGED_OUT" ]; then
    echo "A second independent set decides whether these are regressions."
    exit 1
  fi
  echo "Reproduce the paired base/candidate comparison on the same idle host before"
  echo "classifying the change as intentional."
  exit 1
fi
