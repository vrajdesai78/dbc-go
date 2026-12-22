# Meteora DBC Go SDK

Use Go to launch tokens, read pools and trade on Meteora's
[Dynamic Bonding Curve](https://github.com/MeteoraAg/dynamic-bonding-curve)
program on Solana. The SDK calculates quotes offline and builds instructions.
Your application signs and sends the transaction.

[Quickstart](#install) · [Devnet launch](#run-the-devnet-example) · [Client guide](docs/client-guide.md) · [Compatibility](docs/compatibility.md) · [Troubleshooting](docs/troubleshooting.md)

## Install

Install [Go 1.26 or later](https://go.dev/doc/install) and check `go version`.
The generated bindings are included. Start in a directory where you can
create a new Go project.

```bash
export GOWORK=off
mkdir dbc-quickstart
cd dbc-quickstart
go mod init example.com/dbc-quickstart
go mod edit -replace=github.com/MeteoraAg/dbc-go=github.com/vrajdesai78/dbc-go@v0.0.0-20261222092612-985c4104b38b
go get github.com/MeteoraAg/dbc-go/instructions@v0.0.0
```

Go now resolves `github.com/MeteoraAg/dbc-go` to [fork commit 985c410](https://github.com/vrajdesai78/dbc-go/tree/985c4104b38b6d950f47c84aff898d8a0134e915).
The replacement pins the code. The required version `v0.0.0` is a placeholder.
For an existing application, upgrading or using a checkout, see
[installation options](docs/compatibility.md#installation-options).

## Get a quote

Save this as `main.go` inside `dbc-quickstart`. It reads an existing Devnet
pool, quotes a **0.01 SOL buy with 1% slippage** offline and builds unsigned
instructions. It needs no funded wallet or keypair file and sends no transaction.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/MeteoraAg/dbc-go/instructions"
	"github.com/gagliardetto/solana-go"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	endpoint := os.Getenv("SOLANA_RPC_URL")
	if endpoint == "" {
		endpoint = "https://api.devnet.solana.com"
	}
	client, err := instructions.NewDbcClient(endpoint)
	if err != nil {
		return err
	}
	defer client.Close()

	pool, err := solana.PublicKeyFromBase58("AUTDiQT67UB9uoc4ygihzcgY2S2s988iUbsCa2CKuybu")
	if err != nil {
		return err
	}
	snapshot, err := client.GetSwapSnapshot(ctx, pool)
	if err != nil {
		return err
	}
	request := instructions.QuoteRequest{
		Direction: instructions.Buy, Mode: instructions.ExactIn,
		Amount: 10_000_000, SlippageBps: 100,
	}
	quote, err := snapshot.Quote(request)
	if err != nil {
		return err
	}
	fmt.Printf("Slot %d: %d lamports for %d base units (minimum %d)\n",
		snapshot.Slot(), quote.AmountIn, quote.AmountOut, quote.MinimumAmountOut)

	// Only a public address is needed to build instructions.
	trader := solana.NewWallet().PublicKey()
	ixs, err := client.SwapFromSnapshot(ctx, snapshot, instructions.SwapParams{
		Pool: pool, Payer: trader, Direction: request.Direction, Mode: request.Mode,
		AmountIn: request.Amount, MinOut: quote.MinimumAmountOut,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Built %d unsigned instructions\n", len(ixs))
	return nil
}
```

Run these commands from `dbc-quickstart`.

```bash
export GOWORK=off
export SOLANA_RPC_URL=https://api.devnet.solana.com
go mod tidy
go mod verify
go run .
```

One run against the [sample pool](https://explorer.solana.com/address/AUTDiQT67UB9uoc4ygihzcgY2S2s988iUbsCa2CKuybu?cluster=devnet) printed

```text
Slot 535543433: 10000000 lamports for 9897060 base units (minimum 9798089)
Built 6 unsigned instructions
```

The slot and price can change. If this pool completes its curve or disappears,
replace its address with the pool address from a new launch below.
`GetSwapSnapshot` reads the pool, config, both mints and chain clock together
after discovering their addresses. `Quote` uses those values offline.
`SwapFromSnapshot` may still fetch rent for temporary wrapped SOL.

## Client methods

Create one `DbcClient` with `instructions.NewDbcClient(rpcURL)`, reuse it and
call `Close` on shutdown. Builders return unsigned instructions in execution order.
The [client guide](docs/client-guide.md) covers parameters, signers and costs.

| Method | Purpose |
| --- | --- |
| `CreateConfig` | Build `create_config2`, with optional base transfer fees or a hook program |
| `CreatePool` | Launch an SPL or Token-2022 token under a config |
| `SwapQuote` | Quote a trade offline from pool state, config and chain time |
| `Swap` | Build `swap2` for exact-in, exact-out or partial-fill, with account setup |
| `GetSwapSnapshot`, `SwapFromSnapshot` | Read all quote inputs in one response and trade against them |
| `GetPool`, `GetPoolConfig` | Decode pool and config accounts |
| `GetPoolFeeMetrics` | Read unclaimed and lifetime trading fees |
| `GetPoolsByConfig`, `GetPoolsByCreator` | List pools |
| `GetBondingCurveProgress` | Progress to migration, from 0 to 1 |
| `ClaimCreatorTradingFee`, `ClaimPartnerTradingFee` | Claim trading fees |
| `TransferPoolCreator` | Hand the creator role to another wallet |
| `CreatePartnerMetadata`, `GetPartnerMetadata` | Register and read a partner profile |
| `MigrateToDammV2` | Migrate a completed pool |
| `WithdrawMigrationFee`, `WithdrawSurplus` | Withdraw partner or creator payouts |

`instructions.BuildCurve` and `instructions.BuildCurveWithMarketCap` compute a
[fixed-supply curve](docs/client-guide.md#build-a-fixed-supply-curve) for `CreateConfig`.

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
Use a dedicated Devnet wallet. From your application directory, run the
example at the same revision you installed.

```bash
export GOWORK=off
export SOLANA_RPC_URL=https://api.devnet.solana.com
export SOLANA_KEYPAIR_PATH="$HOME/.config/solana/dbc-devnet.json"
go run github.com/MeteoraAg/dbc-go/examples/devnet
```

The other files under `examples/` are low-level references with placeholder keys.

From an SDK checkout, the equivalent command is `GOWORK=off go run ./examples/devnet`.

The example adds a recent blockhash and fee payer, collects signatures,
submits each transaction and prints its signature before waiting for confirmation.
The payer signs all three transactions. The new config and mint sign their
respective creation transactions. Here the payer is also the creator.
If confirmation times out, [check the signature before retrying](docs/troubleshooting.md).
The quote itself has no signature.

| Step | Verified Devnet run |
| --- | --- |
| Create config | [Config transaction](https://explorer.solana.com/tx/gfwGyKjmn3G3C6HYoeCmnynSpt3ZGgAsADpytCXnRX9Z9RSjo3sz82odNGozGTu4tfgwdCaJWBRDzhnZMPURPtu?cluster=devnet) |
| Create pool | [Pool transaction](https://explorer.solana.com/tx/5E7HfxZqCeWgWryvvY1696wqEhbrN8hFR4ZgHcfgyjFvBmkUxnKhG3hj1qWPyAYwdRh6tqSATbvzNvxfnHFDQmdR?cluster=devnet) |
| Quote | 10,000,000 lamports in, 9,899,019 DEMO base units out, 9,800,028 minimum |
| Swap | [Swap transaction](https://explorer.solana.com/tx/2J7c7vhsXeD2nivFeWhuprRPTHmeU2mM4vP2VPZwdGruU7Px7CH5AhEmZZGbZPyvGmF9cKRr78rDMzqpRjUDYvxZ?cluster=devnet) delivered exactly 9,899,019 base units |

## Run the tests

From the SDK repository root, with Go and `solana-test-validator` installed, run

```bash
GOWORK=off ./scripts/test-localnet.sh
```

The run at `985c410` passed **93 tests and subtests**, with zero skipped and
zero missing. Plain `go test ./...` can skip validator tests.
See [checkout, fixtures and offline replay](docs/testing.md) and
[regenerating Codama bindings](docs/testing.md#regenerate-the-bindings).
