# Tests and bindings

From a directory where you want to create the checkout, run the following.
In an existing SDK root, run only the last command.

```bash
git clone --branch dbc-go-sdk --single-branch https://github.com/vrajdesai78/dbc-go.git
cd dbc-go
git switch --detach 985c4104b38b6d950f47c84aff898d8a0134e915
GOWORK=off ./scripts/test-localnet.sh
```

You need Bash, Go, `solana-test-validator` (tested with 3.1.6), curl, awk and
either sha256sum or shasum. The [runner](../scripts/test-localnet.sh) creates
temporary wallets and ledgers, funds accounts locally and stops its validators
on exit. Leave RPC ports 18999 and 19009 free.

The suite compares quotes with executed swaps, checks both activation clocks,
and exercises legacy pools, Token-2022, fees, creator transfers and migration.
The migration test uses small exact-output buys to accumulate a positive
surplus, checks both payouts and simulates repeat withdrawals. The [Devnet receipts](../README.md#run-the-devnet-example) cover the basic launch and buy. The optional features were
tested on localnet. DAMM v1 migration and post-migration trading are outside
this client.

The command fails on skipped tests or missing required results. Plain
`go test ./...` can skip localnet tests when the validator environment is absent.

## Fixtures and offline runs

Run `GOWORK=off go test ./instructions -run '^Test(TypeScript|Validator)Quotes$'` to
replay two sets of quotes without a validator or a wallet.

- [TypeScript](../instructions/testdata/typescript-quotes.json) contains the
  Devnet accounts and clock from slot 534265452. All 12 expected results were
  checked against `swapQuote2` at SDK revision `a13081c`.
- [Validator](../instructions/testdata/validator-quotes.json) contains pricing
  inputs from 13 signed localnet trades against the pinned Rust program.
  Expected values come from wallet and referral balance changes, fee counter
  deltas and the confirmed pool price. The cases include legacy rate limits,
  range crossings, transfer fees and a discounted first buy.

The runner verifies SHA-256 checksums for four [pinned program binaries](https://github.com/MeteoraAg/dynamic-bonding-curve-sdk/tree/a13081cb03131fc12a36eb6c4ebd04235ca5824b/packages/dynamic-bonding-curve/tests/fixtures).
Set `FIXTURES` to a directory containing `dynamic_bonding_curve.so`, `cp_amm.so`,
`metaplex.so` and `transfer_hook_counter.so` to use local copies. Cache Go
dependencies first for offline runs. The [DAMM v2 config](../instructions/testdata/damm-v2-config.json)
is a public 25 bps Devnet account snapshot. The [test token badge](../instructions/testdata/quote-token-badge.json)
lets the validator accept a Token-2022 quote mint with a capped transfer fee.

The [activation tests](../instructions/activation_test.go) move activation
points into the future on a seeded validator. The [legacy tests](../instructions/quote_legacy_test.go)
seed a rate limiter and a 20-point curve because new configs reject them.
Validators also need ports 18997–19000, 19008–19011 and available dynamic
ports in 18800–18900 and 19020–19120.

## Regenerate the bindings

Only maintainers changing the IDL need Node.js and npm. From the SDK root,
run the [generation script](../codegen/generate.mjs). It uses the
[Codama Go renderer](https://github.com/codama-idl/renderers-go) directly,
without the Anchor CLI.

```bash
npm ci --prefix codegen
node codegen/generate.mjs
GOWORK=off go build ./generated
git diff --exit-code -- generated
```

The [local IDL](../codegen/idl.json) comes from the [TypeScript SDK at a13081c](https://github.com/MeteoraAg/dynamic-bonding-curve-sdk/blob/a13081cb03131fc12a36eb6c4ebd04235ca5824b/packages/dynamic-bonding-curve/src/idl/dynamic-bonding-curve/idl.json)
for program `dbcij3LWUppWqq96dh6gJWwBifmcGfLSB5D4DuSMaqN`.
The only IDL change renames `_padding_0` to `_padding_0b` in
`MeteoraDammMigrationMetadata` to avoid a Go field collision. Field order
and types are unchanged. The script adds Borsh option tags to `TokenSupply`
and `DynamicFee` so nested options encode correctly. It also shares the
`PoolConfig` field encoder and decoder with `ConfigWithTransferHook`.
Only the outer account carries a discriminator. Regeneration replaces
[generated/](../generated/). Keep edits in the IDL or generation script.
