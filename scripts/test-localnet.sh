#!/usr/bin/env bash
# Run the entire Go suite against disposable loopback validators.
set -euo pipefail
cd "$(dirname "$0")/.."

for tool in go solana-test-validator curl awk; do
    command -v "$tool" >/dev/null || { echo "Missing required command: $tool" >&2; exit 1; }
done
if command -v sha256sum >/dev/null; then
    checksum=(sha256sum)
elif command -v shasum >/dev/null; then
    checksum=(shasum -a 256)
else
    echo "Install sha256sum or shasum to verify the program binaries" >&2
    exit 1
fi

work=$(mktemp -d /tmp/dbc-test.XXXXXXXX)
validator_pid=
cleanup() {
    if [[ -n "$validator_pid" ]]; then
        kill -TERM "$validator_pid" 2>/dev/null || true
        wait "$validator_pid" 2>/dev/null || true
    fi
    rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

revision=a13081cb03131fc12a36eb6c4ebd04235ca5824b
url="https://raw.githubusercontent.com/MeteoraAg/dynamic-bonding-curve-sdk/$revision/packages/dynamic-bonding-curve/tests/fixtures"
fixture() {
    local file=$1 hash=$2
    if [[ -n "${FIXTURES:-}" ]]; then
        cp "$FIXTURES/$file" "$work/$file"
    else
        curl --fail --silent --show-error --location --retry 2 --max-time 90 "$url/$file" -o "$work/$file"
    fi
    (cd "$work" && printf '%s  %s\n' "$hash" "$file" | "${checksum[@]}" -c -)
}

go version
solana-test-validator --version
echo "Verifying Meteora fixtures at $revision"
fixture dynamic_bonding_curve.so 85f43457764052cb243060c3c6eed131861cf89419b121a2ea5a6f6009b52c7e
fixture cp_amm.so 586ed1f98c38db6cc4f3f03382575a2ae82671c0532a29aeddd8aa77c56924c9
fixture metaplex.so 28d1fcad13c77e5c976289a6983d1258309af4a9762cf50aef80b5537732e87f
fixture transfer_hook_counter.so febe404b8319df20dc08d2c4703d5379be1c0983d5042a11b78fe723f9246b44

# Ignore filters, cached results and addresses from earlier manual runs.
export GOFLAGS=""
unset DBC_LEGACY_POOL DBC_2022_MINT DBC_SPL_MINT
export DBC_LOCALNET_RPC=http://127.0.0.1:18999
export DBC_ACTIVATION_PROGRAM="$work/dynamic_bonding_curve.so"
go test -list '^Test' ./... > "$work/list" || { cat "$work/list" >&2; exit 1; }
awk '/^Test[[:alnum:]_]+$/ { print }' "$work/list" > "$work/expected"
# Require every bundled first buy, even if a test loop loses a case.
for schedule in linear exponential; do
    for mode in exact_in exact_out partial_fill; do
        for minimum in false true; do
            for referral in false true; do
                echo "TestSwapQuoteBundledLocalnet/$schedule/$mode/minimum$minimum/referral$referral" >> "$work/expected"
            done
        done
    done
done
# The time-sensitive suites must run every fixture even if a loop changes.
for clock in slot timestamp; do
    for schedule in linear exponential; do
        echo "TestSwapActivationLocalnet/$clock/$schedule" >> "$work/expected"
    done
done
echo "TestCreatePoolLocalnet/capped_quote_fee" >> "$work/expected"
for case_name in seed single_range twenty_ranges; do
    echo "TestSwapQuoteLegacyLocalnet/$case_name" >> "$work/expected"
done

rpc_ready() {
    curl -fsS --max-time 2 -H 'Content-Type: application/json' \
        -d '{"jsonrpc":"2.0","id":1,"method":"getHealth"}' "$1" 2>/dev/null | grep -q '"ok"'
}
for port in 18999 19009; do
    if rpc_ready "http://127.0.0.1:$port"; then
        echo "RPC port $port already in use. Stop the conflicting validator first." >&2
        exit 1
    fi
done

solana-test-validator --quiet --bind-address 127.0.0.1 --ledger "$work/ledger" \
    --rpc-port 18999 --faucet-port 18998 --gossip-port 18997 --dynamic-port-range 18800-18900 \
    --account 5674FRCfzNwwMuJQpvi4diLeJX5M6pnnD6a7zVfAGeYW instructions/testdata/quote-token-badge.json \
    --account 7F6dnUcRuyM2TwR8myT1dYypFXpPSxqwKNSFNkxyNESd instructions/testdata/damm-v2-config.json \
    --bpf-program cpamdpZCGKUy5JxQXB4dcpGPiikHawvSWAd6mEn1sGG "$work/cp_amm.so" \
    --bpf-program dbcij3LWUppWqq96dh6gJWwBifmcGfLSB5D4DuSMaqN "$DBC_ACTIVATION_PROGRAM" \
    --bpf-program metaqbxxUerdq28cj1RbAWkYQm3ybzjb6a8bt518x1s "$work/metaplex.so" \
    --bpf-program EBZDYx7599krFc4m2govwBdZcicr4GgepqC78m71nsHS "$work/transfer_hook_counter.so" &
validator_pid=$!
deadline=$((SECONDS+30))
until rpc_ready "$DBC_LOCALNET_RPC"; do
    if ! kill -0 "$validator_pid" 2>/dev/null || (( SECONDS >= deadline )); then
        echo "Local validator failed to start" >&2
        tail -40 "$work/ledger/validator.log" >&2 || true
        exit 1
    fi
    sleep 0.25
done

echo "Running all localnet tests on $DBC_LOCALNET_RPC"
# Stream one package at a time, keeping four concurrent activation subtests.
go test -count=1 -p 1 -parallel 4 -timeout 5m -v ./... | tee "$work/results"
awk '
    NR==FNR { expected[$1]++; next }
    $1=="---" && $2=="SKIP:" { print "Skipped:",$3; skipped++ }
    $1=="---" && $2=="PASS:" { passed[$3]++; count++ }
    END {
        for (name in expected) if (passed[name]<expected[name]) {
            print "Missing pass:",name
            missing++
        }
        printf "Localnet: %d tests and subtests passed, %d skipped, %d missing\n",count,skipped,missing
        if (!count || skipped || missing) exit 1
    }
' "$work/expected" "$work/results"
