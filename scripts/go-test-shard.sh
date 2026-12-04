#!/usr/bin/env bash
set -euo pipefail

if (( $# < 3 )); then
  echo "Usage: $0 <package> <shard-index-1-based> <shard-total> [go-test-flags...]" >&2
  exit 2
fi

pkg=$1
shard=$2
total=$3
shift 3

if ! [[ "$shard" =~ ^[0-9]+$ && "$total" =~ ^[0-9]+$ ]] || (( total < 1 || shard < 1 || shard > total )); then
  echo "Invalid shard specification: $shard/$total (expected 1 <= shard <= total)" >&2
  exit 2
fi

workers=${SHARD_WORKERS:-2}
chunk_size=${SHARD_CHUNK_SIZE:-12}
if ! [[ "$workers" =~ ^[0-9]+$ && "$chunk_size" =~ ^[0-9]+$ ]] || (( workers < 1 || chunk_size < 1 )); then
  echo "Invalid SHARD_WORKERS=$workers or SHARD_CHUNK_SIZE=$chunk_size" >&2
  exit 2
fi

build_flags=()
run_flags=()
verbose=false
while (( $# > 0 )); do
  case "$1" in
    -race)
      build_flags+=(-race)
      shift
      ;;
    -tags)
      (( $# >= 2 )) || { echo "Missing value for -tags" >&2; exit 2; }
      build_flags+=(-tags "$2")
      shift 2
      ;;
    -tags=*)
      build_flags+=("$1")
      shift
      ;;
    -timeout)
      (( $# >= 2 )) || { echo "Missing value for -timeout" >&2; exit 2; }
      run_flags+=("-test.timeout=$2")
      shift 2
      ;;
    -timeout=*)
      run_flags+=("-test.timeout=${1#-timeout=}")
      shift
      ;;
    -count)
      (( $# >= 2 )) || { echo "Missing value for -count" >&2; exit 2; }
      run_flags+=("-test.count=$2")
      shift 2
      ;;
    -count=*)
      run_flags+=("-test.count=${1#-count=}")
      shift
      ;;
    -v)
      verbose=true
      run_flags+=(-test.v)
      shift
      ;;
    -test.*)
      run_flags+=("$1")
      shift
      ;;
    *)
      echo "Unsupported go test flag for go-test-shard.sh: $1" >&2
      exit 2
      ;;
  esac
done

pkg_dir=$(go list ${build_flags[@]+"${build_flags[@]}"} -f '{{.Dir}}' "$pkg")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

bin="$tmp/pkg.test"
go test ${build_flags[@]+"${build_flags[@]}"} -c -o "$bin" "$pkg"

raw=$(cd "$pkg_dir" && "$bin" -test.list '^Test')
tests=()
while IFS= read -r line; do
  if [[ "$line" == Test* ]]; then
    tests+=("$line")
  fi
done < <(printf '%s\n' "$raw" | LC_ALL=C sort)

if (( ${#tests[@]} == 0 )); then
  echo "No tests found in $pkg" >&2
  exit 1
fi

selected=()
for i in "${!tests[@]}"; do
  if (( (i % total) + 1 == shard )); then
    selected+=("${tests[$i]}")
  fi
done

if (( ${#selected[@]} == 0 )); then
  echo "Running shard $shard/$total for $pkg (0/${#tests[@]} tests)"
  exit 0
fi

# Spread similarly named tests across chunks so slow suites do not clump into one worker.
num_chunks=$(( (${#selected[@]} + chunk_size - 1) / chunk_size ))
if (( workers > num_chunks )); then
  workers=$num_chunks
fi

for i in "${!selected[@]}"; do
  chunk_file=$(printf '%s/chunk-%04d.list' "$tmp" $(( i % num_chunks )))
  printf '%s\n' "${selected[$i]}" >> "$chunk_file"
done

chunk_files=()
for f in "$tmp"/chunk-*.list; do
  chunk_files+=("$f")
done

echo "Running shard $shard/$total for $pkg (${#selected[@]}/${#tests[@]} tests in ${#chunk_files[@]} chunks, $workers workers)"

cat > "$tmp/run-chunk.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
chunk=$1
pkg_dir=$2
bin=$3
shift 3

pattern="^($(paste -sd'|' "$chunk"))\$"
start=$(date +%s)
if (cd "$pkg_dir" && "$bin" -test.run "$pattern" ${1+"$@"}) > "$chunk.log" 2>&1; then
  status=ok
else
  status=FAIL
fi
printf '%s %d\n' "$status" $(( $(date +%s) - start )) > "$chunk.st"
EOF
chmod +x "$tmp/run-chunk.sh"

start=$(date +%s)
printf '%s\n' "${chunk_files[@]}" | \
  xargs -P "$workers" -I{} "$tmp/run-chunk.sh" {} "$pkg_dir" "$bin" ${run_flags[@]+"${run_flags[@]}"} || true

failed=0
for chunk in "${chunk_files[@]}"; do
  status=FAIL
  secs='?'
  if [[ -f "$chunk.st" ]]; then
    read -r status secs < "$chunk.st"
  fi
  count=$(wc -l < "$chunk" | tr -d ' ')
  first=$(head -n 1 "$chunk")
  last=$(tail -n 1 "$chunk")
  header="${chunk##*/} $status ($count tests, ${secs}s): $first .. $last"
  if [[ "${GITHUB_ACTIONS:-}" == true ]]; then
    echo "::group::$header"
    cat "$chunk.log" 2>/dev/null || true
    echo "::endgroup::"
  elif [[ "$status" != ok || "$verbose" == true ]]; then
    echo "=== $header ==="
    cat "$chunk.log" 2>/dev/null || true
  fi
  if [[ "$status" != ok ]]; then
    failed=1
    if [[ "${GITHUB_ACTIONS:-}" == true ]]; then
      grep -E '^(--- FAIL|FAIL|panic|WARNING: DATA RACE)' "$chunk.log" 2>/dev/null || echo "${chunk##*/}: chunk exited without status"
    fi
  fi
done

elapsed=$(( $(date +%s) - start ))
echo "Shard $shard/$total finished in ${elapsed}s (slowest chunks):"
for chunk in "${chunk_files[@]}"; do
  if [[ -f "$chunk.st" ]]; then
    read -r status secs < "$chunk.st"
    printf '%5ds  %-4s  %s (%s .. %s)\n' "$secs" "$status" "${chunk##*/}" "$(head -n 1 "$chunk")" "$(tail -n 1 "$chunk")"
  fi
done | sort -rn | head -n 5

exit "$failed"
