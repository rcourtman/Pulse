#!/usr/bin/env bash
# Run the CI benchmark sample. When a baseline tree is supplied, execute the
# base and candidate on the same host in alternating order so host-to-host
# variance and run order are not mistaken for code regressions.

set -euo pipefail

CURRENT_DIR="${PULSE_BENCH_CURRENT_DIR:-$(pwd)}"
BASELINE_DIR="${PULSE_BENCH_BASELINE_DIR:-}"
SAMPLE_COUNT="${PULSE_BENCH_SAMPLE_COUNT:-10}"
BENCHTIME="${PULSE_BENCH_BENCHTIME:-100ms}"
# CI partitions packages, never a package's paired samples, across three
# isolated runners. Ordinary local collection still covers the full inventory.
SHARD="${PULSE_BENCH_SHARD:-all}"
# Wall-clock seconds a paired run may take, warm-up included; unset means no
# limit. Checked after every round, so a suite that has outgrown its budget
# stops early and names each package's cost instead of meeting a step timeout.
BUDGET_SECONDS="${PULSE_BENCH_BUDGET_SECONDS:-}"
# Rows that check-bench-regression.sh --flagged wrote for a finished paired run.
# When set, collect a second, independent paired set of only those top-level
# benchmarks, within whatever the first run left of the budget.
CONFIRM_ROWS="${PULSE_BENCH_CONFIRM_ROWS:-}"

if ! [[ "${SAMPLE_COUNT}" =~ ^[1-9][0-9]*$ ]]; then
  echo "PULSE_BENCH_SAMPLE_COUNT must be a positive integer." >&2
  exit 2
fi
if [[ -n "${BUDGET_SECONDS}" && ! "${BUDGET_SECONDS}" =~ ^[0-9]+$ ]]; then
  echo "PULSE_BENCH_BUDGET_SECONDS must be a whole number of seconds." >&2
  exit 2
fi
if [[ ! "${SHARD}" =~ ^(all|0|1|2)$ ]]; then
  echo "PULSE_BENCH_SHARD must be all, 0, 1 or 2." >&2
  exit 2
fi
if [[ ! -d "${CURRENT_DIR}" ]]; then
  echo "Benchmark candidate tree not found: ${CURRENT_DIR}" >&2
  exit 2
fi
if [[ -n "${BASELINE_DIR}" && ! -d "${BASELINE_DIR}" ]]; then
  echo "Benchmark baseline tree not found: ${BASELINE_DIR}" >&2
  exit 2
fi

if [[ -n "${CONFIRM_ROWS}" ]]; then
  if [[ -z "${BASELINE_DIR}" || ! -s "${CONFIRM_ROWS}" ]]; then
    echo "Confirmation needs a baseline tree and a non-empty list of flagged rows." >&2
    exit 2
  fi
  if [[ -n "${BUDGET_SECONDS}" ]]; then
    spent="$(sed -n 's/^elapsed_seconds=//p' "${CURRENT_DIR}/bench-metadata.txt" 2>/dev/null || true)"
    if ! [[ "${spent}" =~ ^[0-9]+$ ]]; then
      echo "Cannot confirm: the first run did not record how much of the budget it used." >&2
      exit 1
    fi
    if ((spent >= BUDGET_SECONDS)); then
      echo "Cannot confirm: the first run used ${spent}s of the ${BUDGET_SECONDS}s budget." >&2
      exit 1
    fi
    BUDGET_SECONDS=$((BUDGET_SECONDS - spent))
  fi
fi

# Declare package order and shard membership together. A slot suffix
# selects half of a split package's benchmark names, not half its Go graph.
BENCHMARK_INVENTORY=(
  ./pkg/metrics/,1:0,2:1
  ./pkg/auth/,1
  ./internal/api/,1
  ./internal/monitoring/,0:0,2:1
  ./internal/unifiedresources/,0:0,1:1
  ./internal/dockeragent/,0
  ./cmd/pulse-agent/,2
  ./internal/hostagent/,0
  ./internal/hostmetrics/,2
)
PACKAGES=()
PACKAGE_SLOTS=()
for entry in "${BENCHMARK_INVENTORY[@]}"; do
  package="${entry%%,*}"
  assignments="${entry#*,}"
  case "${assignments}" in
    0|1|2|0:0,1:1|0:0,2:1|1:0,2:1) ;;
    *) echo "Benchmark package has no valid shard: ${package}" >&2; exit 2 ;;
  esac
  if [[ "${SHARD}" == all ]]; then
    PACKAGES+=("${package}")
    PACKAGE_SLOTS+=("")
  elif [[ "${assignments}" == "${SHARD}" ]]; then
    PACKAGES+=("${package}")
    PACKAGE_SLOTS+=("")
  elif [[ ",${assignments}," == *",${SHARD}:0,"* ]]; then
    PACKAGES+=("${package}")
    PACKAGE_SLOTS+=(0)
  elif [[ ",${assignments}," == *",${SHARD}:1,"* ]]; then
    PACKAGES+=("${package}")
    PACKAGE_SLOTS+=(1)
  fi
done

work_dir="$(mktemp -d)"
trap 'rm -rf "${work_dir}"' EXIT

# An archived tree nested inside another checkout must not inherit its SHA.
is_git_root() {
  local prefix
  prefix="$(git -C "$1" rev-parse --show-prefix 2>/dev/null)" && [[ -z "${prefix}" ]]
}

# Paths whose committed content differs between the two trees. Uncommitted
# edits to tracked files would be measured but not seen, so they fail.
changed_paths() {
  local label tree
  for label in baseline candidate; do
    tree="${CURRENT_DIR}"
    [[ "${label}" != baseline ]] || tree="${BASELINE_DIR}"
    is_git_root "${tree}" || return 1
    [[ -z "$(git -C "${tree}" status --porcelain --untracked-files=no)" ]] || return 1
    git -C "${tree}" ls-tree -r --full-tree HEAD | LC_ALL=C sort > "${work_dir}/${label}.files" ||
      return 1
  done
  LC_ALL=C comm -3 "${work_dir}/baseline.files" "${work_dir}/candidate.files" |
    awk -F '\t' '{ print $NF }' | LC_ALL=C sort -u
}

# Exit 0 when a changed path reaches the package's benchmarks, 1 when none
# does, and 2 when the package graph cannot be read. A test file compiles only
# into its own package's test binary; any other file reaches every package
# that imports its directory, including through embeds and testdata below it.
package_affected() {
  local package="$1" changed="$2" root="$3" closure="${work_dir}/closure"
  # Do not ask Go to continue on errors here. A deleted dependency has no
  # directory in the partial graph, so its changed files can otherwise
  # disappear from the intersection and be reported as no work.
  (cd "${CURRENT_DIR}" && go list -deps -test \
    -f '{{with .Module}}{{if .Main}}{{$.Dir}}{{end}}{{end}}' "${package}") > "${closure}" ||
    return 2
  [[ -s "${closure}" ]] || return 2
  package="${package#./}"
  awk -v root="${root}" -v own="${package%/}" '
    FILENAME == ARGV[1] {
      if ($0 == root) dirs["."]
      else if (index($0, root "/") == 1) dirs[substr($0, length(root) + 2)]
      next
    }
    /_test\.go$/ {
      dir = $0
      if (!sub(/\/[^\/]*$/, "", dir)) dir = "."
      if (dir == own) { hit = 1; exit }
      next
    }
    {
      if ("." in dirs) { hit = 1; exit }
      dir = $0
      while (sub(/\/[^\/]*$/, "", dir)) if (dir in dirs) { hit = 1; exit }
    }
    END { exit hit ? 0 : 1 }
  ' "${closure}" "${changed}"
}

# A paired run measures only packages whose in-module dependency closure the
# candidate changes. Elsewhere both trees compile identical code, so samples
# add runner time and noise but no evidence. Module files, or trees or a
# package graph that cannot be read, select every package in the assigned shard.
# Keep indices so selected packages retain the same split slots and order.
SELECTED_INDICES=("${!PACKAGES[@]}")
selection="all (no baseline)"
select_packages() {
  local changed="${work_dir}/changed-paths" index root status picked=()
  if ! changed_paths > "${changed}"; then
    selection="all (trees are not both clean Git checkouts)"
    return
  fi
  if grep -qxE 'go\.(mod|sum|work|work\.sum)' "${changed}"; then
    selection="all (module files changed)"
    return
  fi
  # The root is the same for every dependency lookup in this checkout.
  if ! root="$(cd "${CURRENT_DIR}" && go list -m -f '{{.Dir}}')" ||
      [[ "${root}" != /* || "${root}" == *$'\n'* ]]; then
    selection="all (package graph unreadable)"
    return
  fi
  for index in "${!PACKAGES[@]}"; do
    status=0
    package_affected "${PACKAGES[index]}" "${changed}" "${root}" || status=$?
    case "${status}" in
      0) picked+=("${index}") ;;
      1) ;;
      *)
        selection="all (package graph unreadable)"
        return
        ;;
    esac
  done
  SELECTED_INDICES=("${picked[@]}")
  selection="affected"
}
# Resolve flagged rows (package, metric, name) to the assigned packages and
# their top-level functions. A row that resolves to neither fails the run.
CONFIRM_FILTERS=()
select_flagged() {
  local index package names total mapped=0 rows picked=()
  total="$(wc -l < "${CONFIRM_ROWS}")"
  for index in "${!PACKAGES[@]}"; do
    package="${PACKAGES[index]#./}"
    names="$(awk -F '\t' -v suffix="/${package%/}" '
      length($1) > length(suffix) &&
      substr($1, length($1) - length(suffix) + 1) == suffix {
        name = $3
        if (!sub(/\/.*$/, "", name)) sub(/-[0-9]+$/, "", name)
        if (name ~ /^[A-Za-z0-9_]+$/) print name
      }' "${CONFIRM_ROWS}")"
    [[ -n "${names}" ]] || continue
    rows="$(wc -l <<< "${names}")"
    mapped=$((mapped + rows))
    picked+=("${index}")
    CONFIRM_FILTERS+=("^($(sed 's/^/Benchmark/' <<< "${names}" | LC_ALL=C sort -u | paste -sd'|'))\$")
  done
  if ((mapped != total)); then
    echo "Cannot confirm: ${mapped} of ${total} flagged rows belong to a package in shard ${SHARD}." >&2
    exit 1
  fi
  SELECTED_INDICES=("${picked[@]}")
  selection="flagged rows"
}
if [[ -n "${CONFIRM_ROWS}" ]]; then
  select_flagged
elif [[ -n "${BASELINE_DIR}" ]]; then
  select_packages
fi

# Balance benchmark work across the three isolated runners while keeping every
# benchmark function's baseline, candidate, warm-up and all ten paired rounds on
# the same host. The three heaviest packages (internal/monitoring,
# internal/unifiedresources, and pkg/metrics) split their discovered top-level
# Benchmark* union across two shards using measured per-sample medians from four
# 28 Dec 2026 hosted PR runs (52245806190, 52236435851, 52222456878,
# 52206680608; unknown/new benchmarks default to 1.00s and still land in
# exactly one shard).
# Fail closed if the package inventory grows without a shard assignment.
benchmark_weight_table() {
  cat <<'WEIGHTS'
./pkg/metrics/ BenchmarkQuerySingleMetricOfWideResource 3.46
./pkg/metrics/ BenchmarkQueryAllBatch 1.37
./pkg/metrics/ BenchmarkLoadTest500Nodes_ConcurrentDashboardLoad 1.26
./pkg/metrics/ BenchmarkLoadTest500Nodes_QuerySingle 1.25
./pkg/metrics/ BenchmarkLoadTest500Nodes_QueryAllDashboard 1.22
./pkg/metrics/ BenchmarkLoadTest500Nodes_QueryAllBatchDashboard 1.18
./pkg/metrics/ BenchmarkLoadTest500Nodes_RollupTierBatched 0.97
./pkg/metrics/ BenchmarkWriteBatchSync 0.56
./pkg/metrics/ BenchmarkQueryAll 0.44
./pkg/metrics/ BenchmarkQuery 0.41
./pkg/metrics/ BenchmarkRollupCandidate 0.37
./pkg/metrics/ BenchmarkLoadTest500Nodes_RollupAtScale 0.31
./pkg/metrics/ BenchmarkLoadTest500Nodes_WriteBatch 0.25
./pkg/metrics/ BenchmarkConcurrentReadWrite 0.21
./pkg/metrics/ BenchmarkQueryManyResources 0.20
./pkg/metrics/ BenchmarkWriteBuffered 0.18
./pkg/metrics/ BenchmarkRollupTierBatched 0.16
./internal/monitoring/ BenchmarkBroadcastMetricsSnapshot 6.69
./internal/monitoring/ BenchmarkMetadataMonitorProjection 5.94
./internal/monitoring/ BenchmarkPMGBackupReadPoll 1.42
./internal/monitoring/ BenchmarkMockMetricsTargetResolutionAfterTick 1.33
./internal/monitoring/ BenchmarkHistoryReadFilter 1.20
./internal/monitoring/ BenchmarkHostSensorTemperature 1.18
./internal/monitoring/ BenchmarkAgentFleetDiagnosticRead 1.07
./internal/monitoring/ BenchmarkLivePointReads 0.97
./internal/monitoring/ BenchmarkDiagnosticSnapshotLockedWork 0.96
./internal/monitoring/ BenchmarkGetGuestMetricsForChartBatch 0.87
./internal/monitoring/ BenchmarkBackupPollingReadCost 0.79
./internal/monitoring/ BenchmarkLiveRegistryMetricsTargetResolution 0.74
./internal/monitoring/ BenchmarkAgentIdentityLookup 0.61
./internal/monitoring/ BenchmarkPVEBackupCarryForwardCost 0.57
./internal/monitoring/ BenchmarkGetNodeMetricsForChartBatch 0.53
./internal/monitoring/ BenchmarkBroadcastInventoryCounts 0.52
./internal/monitoring/ BenchmarkPreviousGuestContextHostProjection 0.50
./internal/monitoring/ BenchmarkMetricWindowNodeAlertPass 0.47
./internal/monitoring/ BenchmarkGuestNICReportRead 0.40
./internal/monitoring/ BenchmarkAdaptiveSchedulerInventoryPlan 0.40
./internal/monitoring/ BenchmarkSnapshotGuestReadCost 0.30
./internal/monitoring/ BenchmarkPollProviderFallbackRoster 0.29
./internal/monitoring/ BenchmarkBroadcastProxmoxPlatformJSON 0.27
./internal/monitoring/ BenchmarkAgentLivenessSweep 0.25
./internal/monitoring/ BenchmarkRecordGuestMetricHistory 0.25
./internal/monitoring/ BenchmarkAdaptiveSchedulerSuccessor 0.25
./internal/monitoring/ BenchmarkPeriodicDockerAlertInventory 0.24
./internal/monitoring/ BenchmarkAvailabilityProbeAlertHeartbeats 0.24
./internal/monitoring/ BenchmarkMonitorAdaptivePlanFreshness 0.24
./internal/monitoring/ BenchmarkStalenessTrackerSnapshot 0.18
./internal/unifiedresources/ BenchmarkRegistryProjectionSnapshot 3.85
./internal/unifiedresources/ BenchmarkTopLevelOwnerIndexResolver 2.94
./internal/unifiedresources/ BenchmarkTopLevelOwnerIndexPass 2.67
./internal/unifiedresources/ BenchmarkRegistryMetadataDirtyReads 1.40
./internal/unifiedresources/ BenchmarkFindCandidates 0.91
./internal/unifiedresources/ BenchmarkGuestIntentLookup 0.87
./internal/unifiedresources/ BenchmarkHistoryIdentityQuery 0.83
./internal/unifiedresources/ BenchmarkIngestRecords_MergeDedup 0.74
./internal/unifiedresources/ BenchmarkRegistryMetadataBulkReads 0.62
./internal/unifiedresources/ BenchmarkCanonicalAliasesVocabulary 0.56
./internal/unifiedresources/ BenchmarkTopLevelOwnerIndexConnectedDemo 0.51
./internal/unifiedresources/ BenchmarkIngestRecords_NewResources 0.43
./internal/unifiedresources/ BenchmarkRegistryChangeEmission1000VMs 0.36
./internal/unifiedresources/ BenchmarkCanonicalResourceSort 0.32
./internal/unifiedresources/ BenchmarkResourceRegistry_GetByCanonicalAlias 0.28
./internal/unifiedresources/ BenchmarkSuccessionGroupSettlement 0.25
./internal/unifiedresources/ BenchmarkMonitorAdapterReplaceRegistry1000VMs 0.23
./internal/unifiedresources/ BenchmarkRegistry_DirtyVMCacheRead 0.22
./internal/unifiedresources/ BenchmarkRegistry_CachedVMReads 0.18
./internal/unifiedresources/ BenchmarkRefreshPlatformScopes 0.17
./internal/unifiedresources/ BenchmarkClassifyResourceSensitivity 0.17
./internal/unifiedresources/ BenchmarkRegistryList1000VMs 0.15
./internal/unifiedresources/ BenchmarkIngestMixed 0.13
./internal/unifiedresources/ BenchmarkIdentityMatcher_Add 0.12
./internal/unifiedresources/ BenchmarkSourceSpecificID 0.12
./internal/unifiedresources/ BenchmarkRegistryIngestSnapshot1000VMs 0.12
WEIGHTS
}

# Function layout seed of the binaries in use; empty is the linker's own order.
LAYOUT=""
# Alignment alone does not make two layouts equivalent: the same source still
# times differently when functions move relative to each other, and a rerun of
# the same bytes repeats that exactly. A confirmation therefore links both trees
# in a fresh random function order for every two rounds, one in each run order.
# A slowdown in the code follows it into every layout.
confirm_layout() { echo $((($1 + 1) / 2)); }

compiled_binary_path() {
  local label="$1" package="$2"
  local pkg_rel="${package#./}"
  pkg_rel="${pkg_rel%/}"
  local pkg_base="${pkg_rel##*/}"
  printf '%s/bins/%s/%s.test' "${work_dir}" "${label}${LAYOUT:+.${LAYOUT}}" "${pkg_base}"
}

compile_tree_binaries() {
  local tree="$1" label="$2"
  shift 2
  local bin_dir="${work_dir}/bins/${label}${LAYOUT:+.${LAYOUT}}"
  local package pkg_rel pkg_base bin_path
  local -A seen_bases=()
  for package in "$@"; do
    pkg_rel="${package#./}"
    pkg_rel="${pkg_rel%/}"
    pkg_base="${pkg_rel##*/}"
    if [[ -n "${seen_bases[${pkg_base}]:-}" ]]; then
      echo "Duplicate benchmark test binary basename '${pkg_base}.test' for ${seen_bases[${pkg_base}]} and ${package}." >&2
      return 2
    fi
    seen_bases["${pkg_base}"]="${package}"
  done
  mkdir -p "${bin_dir}"
  # The linker packs functions at 32-byte boundaries, so any added code can move
  # an unchanged function by half a 64-byte cache line. That alone changed tight
  # loops by 12 to 27%. Start every function of both trees on a line of its own.
  # Required backend shards already own go vet, and these ephemeral binaries
  # never need DWARF debug tables (-w matches plain go test).
  (cd "${tree}" && go test -c -vet=off -o "${bin_dir}/" \
    "-ldflags=-w -funcalign=64${LAYOUT:+ -randlayout=${LAYOUT}}" "$@")
  for package in "$@"; do
    bin_path="$(compiled_binary_path "${label}" "${package}")"
    if [[ ! -x "${bin_path}" ]]; then
      echo "Compiled benchmark test binary missing for ${package} (${label}): ${bin_path}" >&2
      return 1
    fi
  done
}

# Precompile all selected packages' test binaries in one `go test -c -o <dir>/`
# invocation per tree for paired runs. Batching per tree avoids repeated module
# graph loads and lets Go compile shared dependencies and link test binaries in
# parallel across runner cores, while preserving per-round SHA-256 verification
# of every executed binary.
if [[ -n "${BASELINE_DIR}" && ${#SELECTED_INDICES[@]} -gt 0 ]]; then
  selected_packages=()
  for index in "${SELECTED_INDICES[@]}"; do
    selected_packages+=("${PACKAGES[index]}")
  done
  if [[ -z "${CONFIRM_ROWS}" ]]; then
    layouts=("")
  else
    # Only linking repeats; the build cache already holds the compiled packages.
    mapfile -t layouts < <(seq 1 "$(confirm_layout "${SAMPLE_COUNT}")")
  fi
  for LAYOUT in "${layouts[@]}"; do
    compile_tree_binaries "${BASELINE_DIR}" baseline "${selected_packages[@]}"
    compile_tree_binaries "${CURRENT_DIR}" candidate "${selected_packages[@]}"
  done
  LAYOUT=""
fi

list_package_benchmarks() {
  local package="$1"
  local combined="${work_dir}/bench-list.raw"
  local list_dir="${work_dir}/list-data"
  local label tree out pkg_rel run_dir bin_path
  pkg_rel="${package#./}"
  pkg_rel="${pkg_rel%/}"
  mkdir -p "${list_dir}"
  : > "${combined}"
  for label in baseline candidate; do
    tree="${CURRENT_DIR}"
    [[ "${label}" != baseline ]] || tree="${BASELINE_DIR}"
    [[ -n "${tree}" ]] || continue
    out="${work_dir}/bench-list-${label}.out"
    if [[ -n "${BASELINE_DIR}" ]]; then
      bin_path="$(compiled_binary_path "${label}" "${package}")"
      run_dir="${tree}/${pkg_rel}"
      [[ -d "${run_dir}" ]] || run_dir="${tree}"
      if ! (cd "${run_dir}" && PULSE_DATA_DIR="${list_dir}" "${bin_path}" -test.list '^Benchmark') > "${out}"; then
        echo "Failed to list benchmarks for ${package} (${label})." >&2
        return 1
      fi
    else
      if ! (cd "${tree}" && PULSE_DATA_DIR="${list_dir}" go test -vet=off -list '^Benchmark' "${package}") > "${out}"; then
        echo "Failed to list benchmarks for ${package} (${label})." >&2
        return 1
      fi
    fi
    grep -E '^Benchmark[A-Za-z0-9_]+$' "${out}" >> "${combined}" || true
  done
  if [[ ! -s "${combined}" ]]; then
    echo "No benchmarks discovered for split package: ${package}" >&2
    return 1
  fi
  LC_ALL=C sort -u "${combined}"
}

select_split_filter() {
  local package="$1" target_slot="$2"
  local names_file="${work_dir}/bench-names"
  local weights_file="${work_dir}/bench-weights"
  local picked_file="${work_dir}/bench-picked"
  list_package_benchmarks "${package}" > "${names_file}" || return 1
  benchmark_weight_table > "${weights_file}"
  awk -v pkg="${package}" '
    FILENAME == ARGV[1] {
      if ($1 == pkg) w[$2] = $3 + 0
      next
    }
    {
      weight = ($1 in w) ? w[$1] : 1.0
      printf "%.6f\t%s\n", weight, $1
    }
  ' "${weights_file}" "${names_file}" |
    LC_ALL=C sort -k1,1nr -k2,2 |
    awk -F '\t' -v target="${target_slot}" '
      BEGIN { load[0] = 0; load[1] = 0 }
      {
        slot = (load[0] <= load[1]) ? 0 : 1
        load[slot] += $1 + 0
        if (slot == target) print $2
      }
    ' | LC_ALL=C sort > "${picked_file}"
  if [[ ! -s "${picked_file}" ]]; then
    printf ''
    return 0
  fi
  local joined
  joined="$(paste -sd'|' "${picked_file}")"
  printf '^(%s)$' "${joined}"
}

UNSPLIT_PACKAGES=()
SPLIT_PACKAGES=()
SPLIT_FILTERS=()

SELECTED=()
for index in "${SELECTED_INDICES[@]}"; do
  package="${PACKAGES[index]}"
  slot="${PACKAGE_SLOTS[index]}"
  if [[ -n "${CONFIRM_ROWS}" ]]; then
    SPLIT_PACKAGES+=("${package}")
    SPLIT_FILTERS+=("${CONFIRM_FILTERS[${#SELECTED[@]}]}")
  elif [[ -n "${slot}" ]]; then
    filter="$(select_split_filter "${package}" "${slot}")" || exit 1
    [[ -n "${filter}" ]] || continue
    SPLIT_PACKAGES+=("${package}")
    SPLIT_FILTERS+=("${filter}")
  else
    UNSPLIT_PACKAGES+=("${package}")
  fi
  SELECTED+=("${package}")
done
echo "Benchmark packages, ${selection}, shard ${SHARD}: ${SELECTED[*]:-none}"

# Retain provenance without dumping credentials, remote URLs or working paths.
# PR checkouts may be synthetic merges; Go selects a toolchain for each tree.
output_prefix="${CURRENT_DIR}/bench"
[[ -z "${CONFIRM_ROWS}" ]] || output_prefix="${CURRENT_DIR}/bench-confirm"
metadata="${output_prefix}-metadata.txt"
revision() {
  is_git_root "$1" || { echo unavailable; return; }
  git -C "$1" rev-parse --verify "$2" 2>/dev/null || echo unavailable
}
{
  printf 'started_at=%s\nsamples=%s\nbenchtime=%s\n' \
    "$(date -u +%FT%TZ)" "${SAMPLE_COUNT}" "${BENCHTIME}"
  printf 'platform=%s\n' "$(uname -sm)"
  printf 'gomaxprocs=%s\n' "${GOMAXPROCS:-runtime-default}"
  printf 'selection=%s\n' "${selection}"
  printf 'shard=%s\nshard_count=3\n' "${SHARD}"
  printf 'packages=%s\n' "${SELECTED[*]:-}"
  for ((i = 0; i < ${#SPLIT_PACKAGES[@]}; i++)); do
    printf 'bench_filter=%s,%s\n' "${SPLIT_PACKAGES[i]}" "${SPLIT_FILTERS[i]}"
  done
  for label in candidate baseline; do
    tree="${CURRENT_DIR}"
    [[ "${label}" != baseline ]] || tree="${BASELINE_DIR}"
    [[ -n "${tree}" ]] || continue
    printf '%s.commit=%s\n' "${label}" "$(revision "${tree}" HEAD)"
    printf '%s.tree=%s\n' "${label}" "$(revision "${tree}" 'HEAD^{tree}')"
    printf '%s.go=%s\n' "${label}" "$(cd "${tree}" && go version)"
  done
} > "${metadata}"

# Hash the actual executable Go is about to run, not a later reconstruction.
# Keep hashing outside benchmark timing and never log binary paths or arguments.
binary_wrapper="${work_dir}/record-binary"
cat > "${binary_wrapper}" <<'WRAPPER'
#!/usr/bin/env bash
set -euo pipefail
digest="$(sha256sum -- "$1")"
digest="${digest%% *}"
printf 'binary=%s,%s,%s,%s\n' "${PULSE_BENCH_LABEL}" \
  "${PULSE_BENCH_ROUND}" "${1##*/}" "${digest}" >> "${PULSE_BENCH_METADATA}"
exec "$@"
WRAPPER
chmod +x "${binary_wrapper}"
export PULSE_BENCH_METADATA="${metadata}"

run_tree_benchmarks() {
  local tree="$1"
  local label="$2"
  local round="$3"
  local count="$4"
  local benchtime="$5"
  local use_exec="$6"
  local data_dir="$7"
  local i exec_args=()
  if [[ "${use_exec}" == yes ]]; then
    exec_args=(-exec "${binary_wrapper}")
  fi
  (
    cd "${tree}"
    if ((${#UNSPLIT_PACKAGES[@]} > 0)); then
      PULSE_BENCH_LABEL="${label}" PULSE_BENCH_ROUND="${round}" \
      PULSE_DATA_DIR="${data_dir}" go test "${exec_args[@]}" -vet=off \
        -bench=. -benchmem -count="${count}" -run='^$' \
        -benchtime="${benchtime}" -timeout=5m \
        "${UNSPLIT_PACKAGES[@]}"
    fi
    for ((i = 0; i < ${#SPLIT_PACKAGES[@]}; i++)); do
      PULSE_BENCH_LABEL="${label}" PULSE_BENCH_ROUND="${round}" \
      PULSE_DATA_DIR="${data_dir}" go test "${exec_args[@]}" -vet=off \
        -bench="${SPLIT_FILTERS[i]}" -benchmem -count="${count}" -run='^$' \
        -benchtime="${benchtime}" -timeout=5m \
        "${SPLIT_PACKAGES[i]}"
    done
  )
}

run_compiled_package() {
  local tree="$1"
  local label="$2"
  local round="$3"
  local count="$4"
  local benchtime="$5"
  local use_exec="$6"
  local data_dir="$7"
  local package="$8"
  local filter="$9"
  local pkg_rel run_dir bin_path start_ns end_ns elapsed
  local exec_prefix=()
  pkg_rel="${package#./}"
  pkg_rel="${pkg_rel%/}"
  run_dir="${tree}/${pkg_rel}"
  [[ -d "${run_dir}" ]] || run_dir="${tree}"
  bin_path="$(compiled_binary_path "${label}" "${package}")"
  if [[ "${use_exec}" == yes ]]; then
    exec_prefix=("${binary_wrapper}")
  fi
  start_ns="$(date +%s%N 2>/dev/null || true)"
  (
    cd "${run_dir}"
    PULSE_BENCH_LABEL="${label}" PULSE_BENCH_ROUND="${round}" \
    PULSE_DATA_DIR="${data_dir}" "${exec_prefix[@]}" "${bin_path}" \
      "-test.bench=${filter}" -test.benchmem "-test.count=${count}" \
      -test.run='^$' "-test.benchtime=${benchtime}" -test.timeout=5m
  )
  end_ns="$(date +%s%N 2>/dev/null || true)"
  if [[ "${start_ns}" =~ ^[0-9]+$ && "${end_ns}" =~ ^[0-9]+$ ]]; then
    elapsed="$(awk -v s="${start_ns}" -v e="${end_ns}" 'BEGIN { d = (e - s) / 1e9; if (d < 0) d = 0; printf "%.3f", d }')"
  else
    elapsed="0.000"
  fi
  printf 'ok  \t%s\t%ss\n' "${package}" "${elapsed}"
}

run_paired_tree_benchmarks() {
  local tree="$1"
  local label="$2"
  local round="$3"
  local count="$4"
  local benchtime="$5"
  local use_exec="$6"
  local data_dir="$7"
  local i package
  if ((${#UNSPLIT_PACKAGES[@]} > 0)); then
    for package in "${UNSPLIT_PACKAGES[@]}"; do
      run_compiled_package "${tree}" "${label}" "${round}" "${count}" "${benchtime}" "${use_exec}" "${data_dir}" "${package}" "."
    done
  fi
  for ((i = 0; i < ${#SPLIT_PACKAGES[@]}; i++)); do
    run_compiled_package "${tree}" "${label}" "${round}" "${count}" "${benchtime}" "${use_exec}" "${data_dir}" "${SPLIT_PACKAGES[i]}" "${SPLIT_FILTERS[i]}"
  done
}

run_sample() {
  local tree="$1"
  local output="$2"
  local label="$3"
  local round="$4"
  local data_dir="${work_dir}/${label}-${round}"

  mkdir -p "${data_dir}"
  if [[ -n "${CONFIRM_ROWS}" ]]; then
    LAYOUT="$(confirm_layout "${round}")"
    printf 'layout=%s,%s,%s\n' "${label}" "${round}" "${LAYOUT}" >> "${metadata}"
  fi
  printf 'sample=%s,%s,%s\n' "${label}" "${round}" "$(date -u +%FT%TZ)" >> "${metadata}"
  echo "=== ${label} benchmark sample ${round}/${SAMPLE_COUNT} ==="
  run_paired_tree_benchmarks "${tree}" "${label}" "${round}" 1 "${BENCHTIME}" yes "${data_dir}" | tee -a "${output}"
}

run_unpaired() {
  local output="${CURRENT_DIR}/bench-results.txt"
  local data_dir="${work_dir}/candidate"

  mkdir -p "${data_dir}"
  run_tree_benchmarks "${CURRENT_DIR}" candidate unpaired "${SAMPLE_COUNT}" "${BENCHTIME}" yes "${data_dir}" | tee "${output}"
}

if [[ -z "${BASELINE_DIR}" ]]; then
  run_unpaired
  exit 0
fi

baseline_output="${output_prefix}-baseline.txt"
candidate_output="${output_prefix}-results.txt"
: > "${baseline_output}"
: > "${candidate_output}"

if ((${#SELECTED[@]} == 0)); then
  echo "No benchmarked package depends on a changed file; nothing to compare."
  exit 0
fi

# Project the whole run from the rounds measured so far. Stop once it would
# reach the budget, naming each package's mean seconds per sample.
check_budget() {
  local round="$1" elapsed="${SECONDS}" projected
  [[ -n "${BUDGET_SECONDS}" ]] || return 0
  ((round < SAMPLE_COUNT)) || return 0
  projected=$((elapsed + (elapsed - sampling_started) * (SAMPLE_COUNT - round) / round))
  ((projected >= BUDGET_SECONDS)) || return 0
  {
    echo "Benchmark budget exceeded: ${round} of ${SAMPLE_COUNT} paired rounds took ${elapsed}s" \
      "including warm-up, projecting ${projected}s against a ${BUDGET_SECONDS}s budget."
    echo "Mean seconds per sample by package:"
    awk '$1 == "ok" { total[$2] += $3; count[$2]++ }
      END { for (p in total) printf "%8.1f  %s\n", total[p] / count[p], p }' \
      "${baseline_output}" "${candidate_output}" | sort -rn
  } >&2
  exit 1
}

# Populate build and filesystem caches without adding a timed sample. This
# avoids consistently charging the first measured tree for cold setup.
mkdir -p "${work_dir}/warmup"
for LAYOUT in "${layouts[@]}"; do
  run_paired_tree_benchmarks "${BASELINE_DIR}" baseline warmup 1 1x no "${work_dir}/warmup" >/dev/null
  run_paired_tree_benchmarks "${CURRENT_DIR}" candidate warmup 1 1x no "${work_dir}/warmup" >/dev/null
done

sampling_started="${SECONDS}"
for ((round = 1; round <= SAMPLE_COUNT; round++)); do
  if ((round % 2 == 1)); then
    run_sample "${BASELINE_DIR}" "${baseline_output}" baseline "${round}"
    run_sample "${CURRENT_DIR}" "${candidate_output}" candidate "${round}"
  else
    run_sample "${CURRENT_DIR}" "${candidate_output}" candidate "${round}"
    run_sample "${BASELINE_DIR}" "${baseline_output}" baseline "${round}"
  fi
  check_budget "${round}"
done
# A confirmation may use only what this run leaves of the shared budget.
printf 'elapsed_seconds=%s\n' "${SECONDS}" >> "${metadata}"
