# Meteora DBC Go SDK

Create and trade tokens on Meteora's [Dynamic Bonding Curve](https://github.com/MeteoraAg/dynamic-bonding-curve)
program on Solana. The SDK reads pool state, calculates quotes offline and
builds unsigned instructions. Your application signs and sends transactions.

[Install](#install) · [Get a quote](#get-a-quote) · [Run the Devnet example](#run-the-devnet-example) · [Client guide](#client-guide) · [Tests](#run-the-tests) · [Codama](#regenerate-the-bindings)

## Install

Use [Go 1.26 or later](https://go.dev/doc/install). The SDK uses
`github.com/gagliardetto/solana-go` v1.26.0. The generated bindings are
included, so you only need Go to use the SDK.

**From this branch:** download or clone the branch containing this README.
Open a terminal in the SDK root, where `go.mod` and `instructions/` live.
These commands create a separate Go application next to the SDK.

```bash
SDK_DIR="$(pwd)"
mkdir ../dbc-quickstart
cd ../dbc-quickstart
go mod init example.com/dbc-quickstart
go mod edit -replace="github.com/MeteoraAg/dbc-go=$SDK_DIR"
go get github.com/MeteoraAg/dbc-go/instructions@v0.0.0
```

For an existing Go module, set `SDK_DIR` to the absolute path of this checkout
and run only the last two commands from your application root. The local
`replace` points Go at the checkout. Here `v0.0.0` is a placeholder for this
unpublished version. Keep the checkout available while using it.

## Get a quote

Save this complete program as `main.go` in `dbc-quickstart`. It quotes a
**0.01 SOL buy** with **1% slippage** on an existing Devnet pool. You don't
need a wallet or any SOL.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/MeteoraAg/dbc-go/instructions"
	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
	"github.com/gagliardetto/solana-go/sysvar"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	const endpoint = "https://api.devnet.solana.com"
	address := solana.MustPublicKeyFromBase58("AUTDiQT67UB9uoc4ygihzcgY2S2s988iUbsCa2CKuybu")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := instructions.NewDbcClient(endpoint)
	if err != nil {
		return err
	}
	defer client.Close()

	pool, err := client.GetPool(ctx, address)
	if err != nil {
		return err
	}
	cfg, err := client.GetPoolConfig(ctx, pool.Config)
	if err != nil {
		return err
	}

	// Read the slot and timestamp together at the same commitment as the pool.
	r := rpc.NewWithCommitment(endpoint, rpc.CommitmentConfirmed)
	defer r.Close()
	info, err := r.GetAccountInfoWithOpts(ctx, solana.SysVarClockPubkey, &rpc.GetAccountInfoOpts{
		Commitment: rpc.CommitmentConfirmed,
	})
	if err != nil {
		return err
	}
	clock, err := sysvar.DecodeClock(info.Value.Data.GetBinary())
	if err != nil {
		return err
	}

	quote, err := client.SwapQuote(instructions.SwapQuoteParams{
		Pool: pool, Config: cfg,
		CurrentSlot: clock.Slot, CurrentTimestamp: uint64(clock.UnixTimestamp),
		Direction: instructions.Buy, Mode: instructions.ExactIn,
		Amount: 10_000_000, SlippageBps: 100,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Spend %d lamports for %d base units (minimum %d)\n",
		quote.AmountIn, quote.AmountOut, quote.MinimumAmountOut)
	return nil
}
```

Run it from the application directory.

```bash
go mod tidy
go run .
```

A sample run printed the following. Amounts change as people trade.

```text
Spend 10000000 lamports for 9897060 base units (minimum 9798089)
```

If the [sample pool](https://explorer.solana.com/address/AUTDiQT67UB9uoc4ygihzcgY2S2s988iUbsCa2CKuybu?cluster=devnet)
has migrated or disappeared, replace `address` with the **pool address** printed
by the example below. A mint or config address identifies a different account.

If the public RPC returns HTTP 429 or times out, wait and retry the read.
For repeated requests, use your own Devnet endpoint. If a transaction has
already printed a signature, check its status before submitting again.

## Run the Devnet example

The [full example](./examples/devnet/main.go) **sends three transactions**
on each run. It creates a config, launches a new DEMO/SOL pool, quotes a
buy and spends 0.01 Devnet SOL. Budget 0.1 Devnet SOL for the trade, rent
and fees. The example checks the Devnet genesis hash before signing.

Use a Solana CLI JSON keypair outside the repository. If you need a new
test wallet, run these commands with the Solana CLI installed.

```bash
mkdir -p "$HOME/.config/solana"
solana-keygen new --outfile "$HOME/.config/solana/dbc-devnet.json"
solana-keygen pubkey "$HOME/.config/solana/dbc-devnet.json"
```

Fund the **public address** at the [Solana faucet](https://faucet.solana.com).
Return to the SDK root (`cd "$SDK_DIR"` from the quickstart). Set both
variables, adjusting the path if you already have a test wallet.

```bash
export SOLANA_RPC_URL=https://api.devnet.solana.com
export SOLANA_KEYPAIR_PATH="$HOME/.config/solana/dbc-devnet.json"
go run ./examples/devnet
```

The program prints the addresses and each transaction signature, then waits
for confirmation before the next step. The offline quote has no signature.

| Step | Verified Devnet run |
| --- | --- |
| Create config | [Config transaction](https://explorer.solana.com/tx/gfwGyKjmn3G3C6HYoeCmnynSpt3ZGgAsADpytCXnRX9Z9RSjo3sz82odNGozGTu4tfgwdCaJWBRDzhnZMPURPtu?cluster=devnet) |
| Create pool | [Pool transaction](https://explorer.solana.com/tx/5E7HfxZqCeWgWryvvY1696wqEhbrN8hFR4ZgHcfgyjFvBmkUxnKhG3hj1qWPyAYwdRh6tqSATbvzNvxfnHFDQmdR?cluster=devnet) |
| Quote | 10,000,000 lamports in, 9,899,019 DEMO base units out, 9,800,028 minimum |
| Swap | [Swap transaction](https://explorer.solana.com/tx/2J7c7vhsXeD2nivFeWhuprRPTHmeU2mM4vP2VPZwdGruU7Px7CH5AhEmZZGbZPyvGmF9cKRr78rDMzqpRjUDYvxZ?cluster=devnet) delivered exactly 9,899,019 base units |

## Client guide

Call `instructions.NewDbcClient(rpcURL)` once per endpoint, reuse the client across
requests and call `client.Close()` on shutdown. Reads use confirmed commitment.
For writes, keep each returned instruction slice in order in one transaction.
Add a recent blockhash and fee payer, collect signatures, submit and confirm.
See the [signing and confirmation helper](./examples/devnet/main.go#L149).

### Read pools

The base mint is the launched token. The quote mint is the asset used to buy
it, such as wrapped SOL. In the calls below, `address` is a pool public key
and `pool` is the result of `GetPool`. Each call also returns an error.

| Call | Result |
| --- | --- |
| `client.GetPool(ctx, address)` | Creator, config address, base mint, vaults, reserves and current price |
| `client.GetPoolConfig(ctx, pool.Config)` | Quote mint, fee settings, curve and migration threshold |
| `client.GetPoolFeeMetrics(ctx, address)` | Unclaimed fees in `Current` and lifetime fees in `Total` |
| `client.GetPoolsByConfig(ctx, pool.Config)` | Every pool sharing the config |
| `client.GetPoolsByCreator(ctx, pool.Creator)` | Every pool with that current creator |
| `client.GetBondingCurveProgress(ctx, address)` | Quote reserve divided by migration threshold, clamped to 0–1 |

Both list methods require an RPC endpoint that supports `getProgramAccounts`.
Each entry has an `Address` and decoded `State`. An empty slice means no matches.

### Build a swap from a quote

A buy spends quote tokens and receives base tokens. A sell reverses the trade.
Use integer base units for all amounts and basis points for slippage
(50 bps = 0.5%). Refresh the pool and chain clock before trading if either
the price or the fee schedule may have changed.

To try the builder, paste this before the final `return nil` in the
[quickstart](#get-a-quote). The temporary address is enough to build the
instructions. For a real trade, use the signing wallet’s public key.

```go
trader := solana.NewWallet().PublicKey()
ixs, err := client.Swap(ctx, instructions.SwapParams{
	Pool: address, Payer: trader,
	Direction: instructions.Buy, Mode: instructions.ExactIn,
	AmountIn: quote.AmountIn, MinOut: quote.MinimumAmountOut,
})
if err != nil {
	return err
}
fmt.Printf("Built %d unsigned instructions\n", len(ixs))
```

Keep `Direction` and `Mode` identical in the quote and swap. Leave unused
amount fields at zero. A zero `MinOut` removes output protection.

| Mode | `SwapQuoteParams.Amount` | Fields to pass to `Swap` |
| --- | --- | --- |
| `ExactIn` | Input to spend | `AmountIn` and `MinOut: quote.MinimumAmountOut` |
| `PartialFill` | Maximum input | Original budget in `AmountIn` and `MinOut: quote.MinimumAmountOut` |
| `ExactOut` | Output to receive | `AmountOut` and `MaxIn: quote.MaximumAmountIn` |

For partial fills, `quote.AmountIn` is the predicted spend and may be less
than the budget. The trader signs as `Payer`. The builder resolves both mint
owners, creates missing associated token accounts and handles native SOL
with a temporary wrapped account. Set `KeepWrappedSOL: true` to use an
existing WSOL balance. Explicit input or output accounts bypass setup
and cleanup on that side.

<details>
<summary>Fees, referrals and the first buy</summary>

`SwapQuote` uses the supplied pool, config, slot and Unix timestamp. It
supports linear and exponential schedules, dynamic fees and legacy rate
limiters. It returns an error before activation or after curve completion.

- `AmountIn` and `AmountOut` are wallet amounts. `NextSqrtPrice` is the
  predicted square-root price in Q64.64 format.
- `TradingFee`, `ProtocolFee` and `ReferralFee` are separate shares of the
  DBC fee. `FeeOnInput` identifies whether the fee uses the input or output mint.
- For a referral, set `HasReferral: true` on the quote and provide an existing
  `ReferralTokenAccount` for the fee mint on the swap. Otherwise omit both
  fields. The builder supplies the DBC program ID placeholder.
- For a first buy bundled immediately after pool creation, set
  `BundledInitialization: true` on both requests. Pass `Config` and the fresh
  `BaseMint` to `Swap`. The reduced fee requires an enabled config, no prior
  trade, no referral and a top-level initialization in the same transaction.
  See the [bundled buy test](./instructions/quote_test.go) for the initial snapshot.

The legacy `instructions.Swap` assumes classic SPL mints. Use
`instructions.SwapWithRPC` for the legacy instruction with mint owner
lookup, or `client.Swap` for the current `swap2` builder.

</details>

### Create a config and a pool

A config defines the rules for one or more pools. Use the complete
[Devnet example](./examples/devnet/main.go) as a starting point for
`ConfigParameters`, including the curve, fee and liquidity allocation.
Import `github.com/MeteoraAg/dbc-go/generated` as `dbc` for the program types.

1. **[Create the config](./examples/devnet/main.go#L57).** Generate a fresh config keypair. Call
   `client.CreateConfig(ctx, params)` using `instructions.CreateConfigParams` with
   `Config`, `Payer`, `FeeClaimer`, `LeftoverReceiver`, `QuoteMint` and
   [ConfigParameters](./generated/type_config_parameters.go). Both the
   config keypair and payer sign the transaction containing `create_config2`.
   Wait for confirmation before reading the config.
2. **[Create the pool](./examples/devnet/main.go#L72).** Generate a fresh mint keypair. Call
   `client.CreatePool(ctx, params)` using `instructions.CreatePoolParams` with
   `Config`, `BaseMint`, `PoolCreator`, `Payer`, `Name`, `Symbol` and `URI`.
   The new base mint, creator and payer sign. The payer covers rent and
   any pool creation fee. The creator and payer may use the same keypair.
3. **Derive the address.** Use
   `helpers.FindDbcPoolPDA(quoteMint, baseMint, configAddress)` from
   `github.com/MeteoraAg/dbc-go/helpers`. The pool itself needs no keypair.

New configs allow 1–16 curve points and linear or exponential schedules.
The SDK still reads and trades existing 20-point and rate-limited pools.

<details>
<summary>Build a fixed-supply curve</summary>

Both [curve builders](./instructions/curve_builder.go) return a modified copy
of a DAMM v2 config and an error. They replace the supply and curve with a
single range and require zero locked token vesting. Pass either result to
`CreateConfig`. Use the smallest base units for supply and quote units for caps.

| Call | Effect |
| --- | --- |
| `instructions.BuildCurve(params, supply, 2500)` | Target 25% of supply for migration using the configured quote threshold |
| `instructions.BuildCurveWithMarketCap(params, supply, initialCap, migrationCap)` | Derive the threshold and curve from two increasing market caps |

See [both examples](./instructions/migration_test.go) for concrete inputs.

</details>

<details>
<summary>Token-2022, transfer fees and hooks</summary>

Set `ConfigParameters.TokenType` to `0` for classic SPL or `1` for Token-2022.
`CreatePool` selects the corresponding initialization instruction.

- **Base transfer fee.** Set `CreateConfigParams.TransferFeeParameters`
  for a Token-2022 base mint. This requires constant supply, no locked
  vesting, customizable migration fees and compounding. A nil fee omits
  the extension. An explicit zero rate still configures authorities.
  See the [config tests](./instructions/config_test.go).
- **Quote transfer fee.** For a Token-2022 quote mint, pass the current
  epoch's rate and cap in `QuoteTransferFee: &instructions.TransferFee{BasisPoints: bps, MaximumFee: cap}`.
  Use `&instructions.TransferFee{}` for a verified fee-free Token-2022
  mint and nil for classic SPL. Refresh the snapshot when the epoch changes.
  The result reports `BaseTransferFee` and `QuoteTransferFee` separately.
- **Transfer hooks.** Set `CreateConfigParams.TransferHookProgram` and omit
  `TransferFeeParameters`. Supply the hook's ordered account metas in
  `BaseHookAccounts` for swaps and fee claims, plus `ReferralHookAccounts`
  for a base-token referral. The caller resolves hook-specific accounts.
  See the [counter example](./instructions/state_test.go).

</details>

### Claim fees and transfer the creator role

Both fee methods take `instructions.ClaimTradingFeeParams`. Set `Pool`,
`Claimer`, `MaxBaseAmount` and `MaxQuoteAmount`. A zero cap skips that token.
Use `math.MaxUint64` from Go's standard library to claim the available balance.

| Call | Required authority |
| --- | --- |
| `client.ClaimCreatorTradingFee(ctx, claim)` | Set `Claimer` to `pool.Creator` |
| `client.ClaimPartnerTradingFee(ctx, claim)` | Set `Claimer` to `cfg.FeeClaimer` |
| `client.TransferPoolCreator(ctx, instructions.TransferPoolCreatorParams{Pool: address, Creator: pool.Creator, NewCreator: next})` | Current creator signs the transfer |

For each claim, `Payer` and `Receiver` default to the claimer. Both payer and
claimer sign. Native SOL payouts include the temporary account's rent refund.
Set `KeepWrappedSOL: true` to receive WSOL. Transferring the creator role
also transfers access to unclaimed creator fees. Mint and metadata authorities
stay unchanged. See the [claim and transfer test](./instructions/claim_test.go).

### Partner metadata and migration

| Call | How to use it |
| --- | --- |
| `client.CreatePartnerMetadata(profile)` | Set `Payer`, `FeeClaimer`, `Name`, `Website` and `Logo` in `instructions.PartnerMetadataParams`. Both wallets sign once. |
| `client.GetPartnerMetadata(ctx, feeClaimer)` | Read the profile by fee claimer public key. |
| `client.MigrateToDammV2(ctx, params)` | After the threshold, supply `Pool`, `Payer`, `FirstPositionMint` and `SecondPositionMint` in `instructions.MigrateToDammV2Params`. The payer and both fresh mint keypairs sign. |
| `client.WithdrawMigrationFee(ctx, request)` | Withdraw the signer's migration fee share once the curve is complete. |
| `client.WithdrawSurplus(ctx, request)` | Withdraw the signer's share of reserves above the threshold. |

For either withdrawal, use `instructions.WithdrawalParams{Pool: address, Signer: owner, Role: role}`.
Choose `instructions.CreatorShare` or `instructions.PartnerShare`. Each role can
claim each payout once. The signer receives quote tokens in their associated
token account, including WSOL. See the [migration test](./instructions/migration_test.go).

## Run the tests

From the SDK root, run the full suite with a disposable local validator.

```bash
./scripts/test-localnet.sh
```

You need Bash, Go, `solana-test-validator` (tested with 3.1.6), curl, awk and
either sha256sum or shasum. The [runner](./scripts/test-localnet.sh) creates
temporary wallets and ledgers, funds accounts locally and stops its validators
on exit. Leave RPC ports 18999 and 19009 free.

The suite compares quotes with executed swaps, checks both activation clocks,
and exercises legacy pools, Token-2022, fees, creator transfers and migration.
The command fails on skipped tests or missing required results. Plain
`go test ./...` can skip localnet tests when the validator environment is absent.

<details>
<summary>Fixtures and offline runs</summary>

The runner verifies SHA-256 checksums for four [pinned program binaries](https://github.com/MeteoraAg/dynamic-bonding-curve-sdk/tree/a13081cb03131fc12a36eb6c4ebd04235ca5824b/packages/dynamic-bonding-curve/tests/fixtures).
Set `FIXTURES` to a directory containing `dynamic_bonding_curve.so`, `cp_amm.so`,
`metaplex.so` and `transfer_hook_counter.so` to use local copies. Cache Go
dependencies first for offline runs. The [DAMM v2 config](./instructions/testdata/damm-v2-config.json)
is a public 25 bps Devnet account snapshot.

The [activation tests](./instructions/activation_test.go) move activation
points into the future on a seeded validator. The [legacy tests](./instructions/quote_legacy_test.go)
seed a rate limiter and a 20-point curve because new configs reject them.
Validators also need ports 18997–19000, 19008–19011 and available dynamic
ports in 18800–18900 and 19020–19120.

</details>

## Regenerate the bindings

Only maintainers changing the IDL need Node.js and npm. From the SDK root,
run the [generation script](./codegen/generate.mjs). It uses the
[Codama Go renderer](https://github.com/codama-idl/renderers-go) directly,
without the Anchor CLI.

```bash
npm ci --prefix codegen
node codegen/generate.mjs
go build ./generated
```

The [local IDL](./codegen/idl.json) comes from the [TypeScript SDK at a13081c](https://github.com/MeteoraAg/dynamic-bonding-curve-sdk/blob/a13081cb03131fc12a36eb6c4ebd04235ca5824b/packages/dynamic-bonding-curve/src/idl/dynamic-bonding-curve/idl.json)
for program `dbcij3LWUppWqq96dh6gJWwBifmcGfLSB5D4DuSMaqN`.
The only IDL change renames `_padding_0` to `_padding_0b` in
`MeteoraDammMigrationMetadata` to avoid a Go field collision. Field order
and types are unchanged. The script adds Borsh option tags to `TokenSupply`
and `DynamicFee` so nested options encode correctly. Regeneration replaces
[generated/](./generated/). Keep edits in the IDL or generation script.
