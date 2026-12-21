# Integration workflows

Start with the [pinned Go module](../README.md#install). Use
`github.com/MeteoraAg/dbc-go/instructions` and
`github.com/gagliardetto/solana-go` v1.26.0. Check the
[compatibility table](compatibility.md) before using a feature.

## Required

- Reuse one `DbcClient` per endpoint and close it on shutdown. Pass a context with a deadline for RPC calls.
- Use integer base units, fresh account state and the Solana clock. Return a quote error if the SDK cannot price a trade exactly.
- Return instructions in order with the user's limits intact. Keep private keys, transaction signing and submission outside the SDK. Check signatures before retrying an uncertain submission.
- Use `GOWORK=off go doc github.com/MeteoraAg/dbc-go/instructions.DbcClient` to check available methods. A TypeScript SDK method may have no Go counterpart.

## Workflows

The [client guide](client-guide.md) lists parameter types, costs and constraints.
Each row names a runnable test. From the SDK root run
`GOWORK=off ./scripts/test-localnet.sh` and look for the named pass.
Plain go test can skip integration tests.

| Task and inputs | Calls in order | Signers and result | Verify or debug |
| --- | --- | --- | --- |
| Read a pool, amount and direction | GetSwapSnapshot → Quote | None. Return slot, expected amounts, fees and limit. | TestTypeScriptQuotes. Refresh on stale state. |
| Launch with config, new mint and metadata | CreateConfig → caller confirms → CreatePool → caller confirms → GetPool | Payer and config sign first. Payer, creator and mint sign second. Check config and creator. | TestCreatePoolLocalnet. Confirm config before loading it. |
| Exact input | Quote with ExactIn → SwapFromSnapshot using AmountIn and MinimumAmountOut as MinOut | Trader signs ordered instructions. Check actual receipt. | TestSwapNativeLocalnet/buy. Requote on slippage. |
| Exact output | Quote with ExactOut → SwapFromSnapshot using AmountOut and MaximumAmountIn as MaxIn | Trader signs. Fund up to MaxIn plus costs. | TestSwapNativeLocalnet/buy_exact_output. Check WSOL funding. |
| Partial fill near threshold | Quote with PartialFill → SwapFromSnapshot using original budget and MinimumAmountOut as MinOut | Trader signs. Verify actual spend and refund. | TestSwapNativeLocalnet/partial_buy. Do not replace the budget with predicted spend. |
| Creator or partner claim | GetPool → GetPoolConfig → ClaimCreatorTradingFee or ClaimPartnerTradingFee → caller confirms → GetPoolFeeMetrics | Payer and current claimer sign. Check recipient balances. | TestClaimAndTransferLocalnet. Check caps and authority. |

## Optional

| Task | Workflow | Verification |
| --- | --- | --- |
| Token-2022 base | Set TokenType to 1. Configure supported fees or hooks. Follow the launch signer sequence above. Fetch a fresh snapshot before trading. | TestTransferFeeLocalnet and TestStateTransferHookLocalnet. Check epoch and hook accounts. |
| DAMM v2 migration | GetPool → GetPoolConfig → check threshold and unmigrated state → MigrateToDammV2. Payer and two fresh position mint keypairs sign. Confirm destination ownership. | TestMigrationLocalnet. Reject early or duplicate migration. |
| External consumer | Follow the [README](../README.md#get-a-quote) in a clean Go module. Run go mod verify and go run . with GOWORK=off. | No signers. Expect a slot, quote and unsigned instructions. Check the module replacement if a method is missing. |

## Unsupported

No DAMM v1 migration, post-migration DAMM trading, automatic hook account
resolution or position lock verification. Snapshots need an existing pool.
Use the [bundled initialization flow](client-guide.md#fees-referrals-and-the-first-buy)
for a new pool in the same transaction.

## Verification

From the SDK root, run the following before reporting SDK changes as tested.

```bash
export GOWORK=off
go build ./...
go vet ./...
go test -race ./...
./scripts/test-localnet.sh
```

Report skipped or missing results. The [Devnet launch](../README.md#run-the-devnet-example)
spends test funds and requires explicit authorization. The older files directly
under examples are low-level references with placeholders. Use the README
quickstart or the cluster-checked Devnet example for new integrations.
