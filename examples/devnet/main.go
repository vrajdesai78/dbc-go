// Command devnet creates a DBC pool and buys its token with native SOL.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/MeteoraAg/dbc-go/instructions"
	bin "github.com/gagliardetto/binary"
	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
	"github.com/gagliardetto/solana-go/sysvar"
)

const devnetGenesis = "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG"

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	endpoint, path := os.Getenv("SOLANA_RPC_URL"), os.Getenv("SOLANA_KEYPAIR_PATH")
	if endpoint == "" || path == "" {
		return errors.New("set SOLANA_RPC_URL and SOLANA_KEYPAIR_PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	client, err := instructions.NewDbcClient(endpoint)
	if err != nil {
		return err
	}
	defer client.Close()
	r := rpc.NewWithCommitment(endpoint, rpc.CommitmentConfirmed)
	defer r.Close()
	genesis, err := r.GetGenesisHash(ctx)
	if err != nil {
		return fmt.Errorf("check network: %w", err)
	}
	if genesis.String() != devnetGenesis {
		return errors.New("SOLANA_RPC_URL must point to Solana Devnet")
	}
	payer, err := solana.PrivateKeyFromSolanaKeygenFile(path)
	if err != nil {
		return fmt.Errorf("load payer: %w", err)
	}
	owner := payer.PublicKey()
	fmt.Println("Payer:", owner)

	// 1. Create the config account. Its fresh keypair only signs this transaction.
	config := solana.NewWallet()
	ix, err := client.CreateConfig(ctx, instructions.CreateConfigParams{
		Payer: owner, FeeClaimer: owner, LeftoverReceiver: owner,
		Config: config.PublicKey(), QuoteMint: solana.WrappedSol,
		ConfigParameters: exampleConfig(),
	})
	if err != nil {
		return fmt.Errorf("build config: %w", err)
	}
	fmt.Println("Config:", config.PublicKey())
	if err := send(ctx, r, "CreateConfig", []solana.Instruction{ix}, payer, config.PrivateKey); err != nil {
		return fmt.Errorf("create config: %w", err)
	}

	// 2. The new mint signs. The pool address is derived and has no private key.
	mint := solana.NewWallet()
	pool, err := helpers.FindDbcPoolPDA(solana.WrappedSol, mint.PublicKey(), config.PublicKey())
	if err != nil {
		return fmt.Errorf("derive pool: %w", err)
	}
	initPool, err := client.CreatePool(ctx, instructions.CreatePoolParams{
		Payer: owner, PoolCreator: owner, Config: config.PublicKey(),
		BaseMint: mint.PublicKey(), Name: "DBC Devnet Demo", Symbol: "DEMO",
	})
	if err != nil {
		return fmt.Errorf("build pool: %w", err)
	}
	fmt.Println("Mint:", mint.PublicKey())
	fmt.Println("Pool:", pool)
	if err := send(ctx, r, "CreatePool", initPool, payer, mint.PrivateKey); err != nil {
		return fmt.Errorf("create pool: %w", err)
	}

	// 3. Read confirmed state, then compute the quote entirely in memory.
	state, err := client.GetPool(ctx, pool)
	if err != nil {
		return fmt.Errorf("read pool: %w", err)
	}
	cfg, err := client.GetPoolConfig(ctx, config.PublicKey())
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	// A finalized clock can lag behind the newly confirmed pool's activation slot.
	info, err := r.GetAccountInfoWithOpts(ctx, solana.SysVarClockPubkey, &rpc.GetAccountInfoOpts{
		Commitment: rpc.CommitmentConfirmed,
	})
	if err != nil {
		return fmt.Errorf("read clock: %w", err)
	}
	clock, err := sysvar.DecodeClock(info.Value.Data.GetBinary())
	if err != nil {
		return fmt.Errorf("decode clock: %w", err)
	}
	quote, err := client.SwapQuote(instructions.SwapQuoteParams{
		Pool: state, Config: cfg, CurrentSlot: clock.Slot, CurrentTimestamp: uint64(clock.UnixTimestamp),
		Direction: instructions.Buy, Mode: instructions.ExactIn,
		Amount: 10_000_000, SlippageBps: 100, // 0.01 SOL, 1% slippage
	})
	if err != nil {
		return fmt.Errorf("quote: %w", err)
	}
	fmt.Printf("Quote: %d lamports -> %d DEMO base units (minimum %d)\n",
		quote.AmountIn, quote.AmountOut, quote.MinimumAmountOut)

	// 4. Enforce the quoted minimum on chain. Swap handles wrapping SOL.
	swap, err := client.Swap(ctx, instructions.SwapParams{
		Payer: owner, Pool: pool, Direction: instructions.Buy, Mode: instructions.ExactIn,
		AmountIn: quote.AmountIn, MinOut: quote.MinimumAmountOut,
	})
	if err != nil {
		return fmt.Errorf("build swap: %w", err)
	}
	return send(ctx, r, "Swap", swap, payer)
}

func exampleConfig() dbc.ConfigParameters {
	return dbc.ConfigParameters{
		PoolFees:        dbc.PoolFeeParameters{BaseFee: dbc.BaseFeeParameters{CliffFeeNumerator: 10_000_000}}, // 1%
		MigrationOption: 1,                                                                                    // DAMM v2
		TokenDecimal:    9,
		CreatorPermanentLockedLiquidityPercentage: 100,
		MigrationQuoteThreshold:                   10_000_000_000, // 10 SOL
		// Q64.64 stores whole numbers in the high 64 bits.
		SqrtStartPrice: bin.Uint128{Hi: 1},
		Curve: []dbc.LiquidityDistributionParameters{
			{SqrtPrice: bin.Uint128{Hi: 2}, Liquidity: bin.Uint128{Hi: 100_000_000_000}},
		},
	}
}

// Print the signature on submission so it remains available if confirmation times out.
func send(ctx context.Context, r *rpc.Client, label string, ixs []solana.Instruction, payer solana.PrivateKey, extra ...solana.PrivateKey) error {
	hash, err := r.GetLatestBlockhash(ctx, rpc.CommitmentConfirmed)
	if err != nil {
		return err
	}
	tx, err := solana.NewTransaction(ixs, hash.Value.Blockhash, solana.TransactionPayer(payer.PublicKey()))
	if err != nil {
		return err
	}
	_, err = tx.Sign(func(key solana.PublicKey) *solana.PrivateKey {
		if key == payer.PublicKey() {
			return &payer
		}
		for _, signer := range extra {
			if key == signer.PublicKey() {
				return &signer
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	sig, err := r.SendTransactionWithOpts(ctx, tx, rpc.TransactionOpts{PreflightCommitment: rpc.CommitmentConfirmed})
	if err != nil {
		return err
	}
	fmt.Printf("%s signature: %s\n", label, sig)
	for {
		result, err := r.GetSignatureStatuses(ctx, false, sig)
		if err != nil {
			return err
		}
		if status := result.Value[0]; status != nil {
			if status.Err != nil {
				return fmt.Errorf("%s failed: %v", label, status.Err)
			}
			switch status.ConfirmationStatus {
			case rpc.ConfirmationStatusConfirmed, rpc.ConfirmationStatusFinalized:
				fmt.Println(label, "confirmed")
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
