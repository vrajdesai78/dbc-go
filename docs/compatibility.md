# Compatibility

## Installation options

The [quickstart](../README.md#install) creates a new project. For an existing
application, run these commands beside its go.mod. The consuming application
sets the replacement. Keep imports under `github.com/MeteoraAg/dbc-go`.

```bash
export GOWORK=off
go mod edit -replace=github.com/MeteoraAg/dbc-go=github.com/vrajdesai78/dbc-go@v0.0.0-20261221150807-f70f383c2fd6
go get github.com/MeteoraAg/dbc-go/instructions@v0.0.0
go list -m github.com/MeteoraAg/dbc-go
```

The final line should point to the fork revision ending in `f70f383c2fd6`.
To upgrade, update the replacement to the chosen Go pseudo-version, rerun
the commands and test the application. The earlier `135100a` revision lacks
`GetSwapSnapshot`, `SwapFromSnapshot` and the nested config codec fix.
Existing `Swap` and `SwapQuote` calls still work.

For local development, substitute your checkout's absolute path below.
Restore the remote pin before building on another machine.

```bash
export GOWORK=off
go mod edit -replace="github.com/MeteoraAg/dbc-go=/absolute/path/to/dbc-go"
go get github.com/MeteoraAg/dbc-go/instructions@v0.0.0
go list -m github.com/MeteoraAg/dbc-go
```

## Tested versions

| Component | Revision |
| --- | --- |
| [Go SDK](https://github.com/vrajdesai78/dbc-go/tree/f70f383c2fd6c4c246f7e9928d8e5f4156064864) | `f70f383c2fd6c4c246f7e9928d8e5f4156064864` |
| Go | 1.26.0 minimum, local suite run with 1.27.5 |
| [Solana Foundation Go SDK](https://github.com/solana-foundation/solana-go/blob/v1.26.0/go.mod) | `github.com/gagliardetto/solana-go` v1.26.0 |
| [DBC IDL](../codegen/idl.json) | 0.2.2 from TypeScript SDK `a13081cb03131fc12a36eb6c4ebd04235ca5824b` |
| [Codama Go renderer](../codegen/package-lock.json) | 2.1.1 |
| DBC program | `dbcij3LWUppWqq96dh6gJWwBifmcGfLSB5D4DuSMaqN` |
| [DBC binary](../scripts/test-localnet.sh) | Same TypeScript revision as the IDL, SHA-256 `85f43457764052cb243060c3c6eed131861cf89419b121a2ea5a6f6009b52c7e` |
| Local validator | Agave 3.1.6 |

## Feature support

Devnet evidence records the specific flows exercised. A simulation or unsigned
build does not establish that a transaction landed. The [receipts](../README.md#run-the-devnet-example)
are from an earlier run of the same basic flow.

| Capability | Implemented | Local validator evidence | Devnet evidence | Limit |
| --- | --- | --- | --- | --- |
| SPL config, pool and buy | Yes | [Pool creation](../instructions/pool_test.go) | Confirmed transactions | Use the correct pool address |
| All three swap modes, both directions | Yes | [Quote comparison](../instructions/quote_test.go) | Fixed-fee snapshot replay and simulations | Only the example buy has a live swap receipt here |
| Snapshot quotes and builds | Yes | [Native SOL and Token-2022](../instructions/swap2_test.go) | Read and unsigned build | Existing pools only |
| Activation and fee schedules | Yes | [Both clocks](../instructions/activation_test.go) | No schedule sweep | Refresh near boundaries |
| Legacy limiter and 20 points | Existing pools | [Seeded pools](../instructions/quote_legacy_test.go) | No | New configs reject both |
| Token-2022 base and transfer fees | Yes | [Buy and sell](../instructions/swap2_test.go) | No | DBC base fee settings apply before migration |
| Token-2022 quote transfer fees | Yes | [Zero and capped fees](../instructions/pool_test.go) | No | Supply the active epoch fee for manual quotes |
| Base transfer hooks | Yes | [Counter fixture](../instructions/state_test.go) | No | Caller supplies ordered hook accounts |
| Creator, partner and role transfer | Yes | [Claims and transfer](../instructions/claim_test.go) | No | Requires current authority |
| Curve builders and partner metadata | Yes | [Launch tests](../instructions/migration_test.go) | No | Builders use one range without locked vesting |
| DAMM v2 migration and withdrawals | Yes | [Positive surplus and repeat rejection](../instructions/migration_test.go) | No | No post-migration trading or lock inspection |
| DAMM v1 migration | No | None | None | Outside this client |
