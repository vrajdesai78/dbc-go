# Client guide

Call `instructions.NewDbcClient(rpcURL)` once per endpoint, reuse the client across
requests and call `client.Close()` on shutdown. Reads use confirmed commitment.
For writes, keep each returned instruction slice in order in one transaction.
Add a recent blockhash and fee payer, collect signatures, submit and confirm.
See the [signing and confirmation helper](../examples/devnet/main.go).

For parameter types and field comments, run `go doc github.com/MeteoraAg/dbc-go/instructions.SwapParams`
from your Go module.

## Addresses, amounts and time

A pool holds trading state. Its config holds rules that several pools can
share. A mint identifies a token. Use the pool address for trades and the
mint address for balances. The owner of the pool account is the DBC
program. Read `pool.Config` to find its config.

Convert a decimal string to integer base units using the mint decimals.
For example, "0.01" SOL is 10,000,000 lamports. Reject excess precision.
A Q64.64 square-root price stores the square root scaled by 2⁶⁴.
Squaring the unscaled value gives quote units per base unit. Adjust by
10^(base decimals − quote decimals) for a human-readable token price.

Activation and fee periods use either slots or Unix seconds. Use both values
from the chain clock. Confirmed reads can change before finalization.
A finalized clock can lag a newly confirmed pool. Separate calls can see
different slots even with the same commitment.

## Read pools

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

These reads need no signatures or transaction fees. Pool and config reads
each fetch one account. Progress reads the pool and its config separately.
Each listing queries standard and hook accounts separately and combines
the results. These multi-request reads do not share a guaranteed slot.

Both list methods require an RPC endpoint that supports `getProgramAccounts`.
Each entry has an `Address` and decoded `State`. An empty slice means no matches.

## Build a swap from a quote

A buy spends quote tokens and receives base tokens. A sell reverses the trade.
Use integer base units for all amounts and basis points for slippage
(50 bps = 0.5%). Refresh the pool and chain clock before trading if either
the price or the fee schedule may have changed.

For a complete, unsigned buy, run the [quickstart](../README.md#get-a-quote).
Replace the temporary trader with the signing wallet's public key before
building a real trade.

Use `client.SwapQuote` with `instructions.SwapQuoteParams` when you already
have the pool, config and clock. It makes no RPC calls. Use `client.Swap`
with `instructions.SwapParams` to resolve accounts again from confirmed state.
The Devnet example shows [both calls](../examples/devnet/main.go).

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
and cleanup on that side. The trader funds missing accounts and temporary
rent. For an exact-output SOL buy, fund the maximum input. Closing the
temporary account returns unused SOL and rent. An existing WSOL account
stays open. Setup, swap and cleanup must execute together in that order.

With quote-token fee collection, a buy pays fees on input and a sell pays
fees on output. With output collection, both trades pay on output.

### Fees, referrals and the first buy

`SwapQuote` uses the supplied pool, config, slot and Unix timestamp. It
supports linear and exponential schedules, dynamic fees and legacy rate
limiters. It returns an error before activation or after curve completion.
It also refuses trades whose output rounds to zero, which the program would execute.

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
  See the [bundled buy test](../instructions/quote_test.go) for the initial snapshot.

Use `client.Swap` for `swap2`. For legacy swaps, `instructions.SwapWithRPC`
looks up both mint owners. The offline `instructions.Swap` assumes classic SPL
mints. Both legacy builders support exact input and include the instructions
sysvar for fee checks. Use `client.Swap` for exact output, partial fills,
transfer hooks and automatic account setup.

## Reuse a pool snapshot

For an existing pool, `GetSwapSnapshot` discovers the
config and mints, then reads them again with the pool and clock in one
confirmed RPC response. `Slot()` identifies that response. The snapshot
checks the pool address and mint owners and selects the active Token-2022
fee for the observed epoch.

The [quickstart](../README.md#get-a-quote) uses `snapshot.Quote` and
`client.SwapFromSnapshot`. For a different mode, change the request and
both swap amount fields together using the [mode table](#build-a-swap-from-a-quote).
Pass the same pool, config and mint addresses or leave the resolved fields
empty. A conflicting address returns `ErrPoolConfigMismatch`.

`Quote` runs offline. `SwapFromSnapshot` reuses the resolved accounts and
may fetch rent for temporary WSOL. Refresh the snapshot before signing if
another trade, a fee period or an epoch boundary could change the result.
Use the original `SwapQuote` and `Swap` for a buy bundled with pool creation.

Use `errors.Is(err, instructions.ErrPoolNotActive)` to distinguish an early
trade from a completed curve (`ErrPoolCompleted`). Other quote and swap errors
include `ErrInvalidParams`, `ErrUnsupported`, `ErrPoolConfigMismatch`,
`ErrInsufficientLiquidity`, `ErrExceededInputAmount` and `ErrMathOverflow`.
RPC errors retain the underlying cause.

## Create a config and a pool

A config defines the rules for one or more pools. Use the complete
[Devnet example](../examples/devnet/main.go) as a starting point for
`ConfigParameters`, including the curve, fee and liquidity allocation.
Import `github.com/MeteoraAg/dbc-go/generated` as `dbc` for the program types.

1. **[Create the config](../examples/devnet/main.go).** Generate a fresh config keypair. Call
   `client.CreateConfig(ctx, params)` using `instructions.CreateConfigParams` with
   `Config`, `Payer`, `FeeClaimer`, `LeftoverReceiver`, `QuoteMint` and
   [ConfigParameters](../generated/type_config_parameters.go). Both the
   config keypair and payer sign the transaction containing `create_config2`.
   Wait for confirmation before reading the config.
2. **[Create the pool](../examples/devnet/main.go).** Generate a fresh mint keypair. Call
   `client.CreatePool(ctx, params)` using `instructions.CreatePoolParams` with
   `Config`, `BaseMint`, `PoolCreator`, `Payer`, `Name`, `Symbol` and `URI`.
   The new base mint, creator and payer sign. The payer covers rent and
   any pool creation fee. The creator and payer may use the same keypair.
3. **Derive the address.** Use
   `helpers.FindDbcPoolPDA(quoteMint, baseMint, configAddress)` from
   `github.com/MeteoraAg/dbc-go/helpers`. The pool itself needs no keypair.

Config creation reads the quote mint and badge accounts. Pool creation
reads the config and resolves the quote mint before building the instruction.
Both calls can fail before signing if the accounts or parameters are invalid.
The payer funds the new config account and pool setup.

New configs allow 1–16 curve points and linear or exponential schedules.
The SDK still reads and trades existing 20-point and rate-limited pools.

### Build a fixed-supply curve

Both [curve builders](../instructions/curve_builder.go) return a modified copy
of a DAMM v2 config and an error. They replace the supply and curve with a
single range and require zero locked token vesting. Pass either result to
`CreateConfig`. Use the smallest base units for supply and quote units for caps.

| Call | Effect |
| --- | --- |
| `instructions.BuildCurve(params, supply, 2500)` | Target 25% of supply for migration using the configured quote threshold |
| `instructions.BuildCurveWithMarketCap(params, supply, initialCap, migrationCap)` | Derive the threshold and curve from two increasing market caps |

See [both examples](../instructions/migration_test.go) for concrete inputs.

### Token-2022, transfer fees and hooks

Set `ConfigParameters.TokenType` to `0` for classic SPL or `1` for Token-2022.
`CreatePool` selects the corresponding initialization instruction.

- **Base transfer fee.** Set `CreateConfigParams.TransferFeeParameters`
  for a Token-2022 base mint. This requires constant supply, no locked
  vesting, customizable migration fees and compounding. A nil fee omits
  the extension. An explicit zero rate still configures authorities.
  See the [config tests](../instructions/config_test.go).
- **Quote transfer fee.** For a Token-2022 quote mint, pass the current
  epoch's rate and cap in `QuoteTransferFee: &instructions.TransferFee{BasisPoints: bps, MaximumFee: cap}`.
  Use `&instructions.TransferFee{}` for a verified fee-free Token-2022
  mint and nil for classic SPL. Refresh the snapshot when the epoch changes.
  The result reports `BaseTransferFee` and `QuoteTransferFee` separately.
- **Transfer hooks.** Set `CreateConfigParams.TransferHookProgram` and omit
  `TransferFeeParameters`. Supply the hook's ordered account metas in
  `BaseHookAccounts` for swaps and fee claims, plus `ReferralHookAccounts`
  for a base-token referral. The caller resolves hook-specific accounts.
  See the [counter example](../instructions/state_test.go).

## Claim fees and transfer the creator role

Fee claims read the pool and config, then return account setup, the claim
and any cleanup. The payer funds missing accounts. Creator transfer reads the
pool and returns one instruction. It requires a distinct new creator and
rejects transfers during migration.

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
stay unchanged. See the [claim and transfer test](../instructions/claim_test.go) and
[creator transfer example](../examples/transfer_pool_creator.go).

## Partner metadata and migration

| Call | How to use it |
| --- | --- |
| `client.CreatePartnerMetadata(profile)` | Set `Payer`, `FeeClaimer`, `Name`, `Website` and `Logo` in `instructions.PartnerMetadataParams`. The payer and fee claimer sign. |
| `client.GetPartnerMetadata(ctx, feeClaimer)` | Read the profile by fee claimer public key. |
| `client.MigrateToDammV2(ctx, params)` | After the threshold, supply `Pool`, `Payer`, `FirstPositionMint` and `SecondPositionMint` in `instructions.MigrateToDammV2Params`. The payer and both fresh mint keypairs sign. |
| `client.WithdrawMigrationFee(ctx, request)` | Withdraw the signer's migration fee share once the curve is complete. |
| `client.WithdrawSurplus(ctx, request)` | Withdraw the signer's share of reserves above the threshold. |

Partner registration builds a single instruction offline. The payer funds
the new account. The profile read needs only the fee claimer address.
Migration and withdrawals read the pool and config separately. Migration
requires a complete, unmigrated DAMM v2 pool. Keep the compute budget before
the migration instruction and budget for rent on new accounts. Withdrawals
include idempotent quote account setup before the payout.

For either withdrawal, use `instructions.WithdrawalParams{Pool: address, Signer: owner, Role: role}`.
Choose `instructions.CreatorShare` or `instructions.PartnerShare`. Each role can
claim each payout once. The signer receives quote tokens in their associated
token account, including WSOL. See the [migration test](../instructions/migration_test.go).
