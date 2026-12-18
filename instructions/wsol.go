package instructions

import (
	"context"
	"fmt"
	"math"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/programs/system"
	"github.com/gagliardetto/solana-go/programs/token"
)

// Use a separate account so closing it never unwraps the user's existing WSOL.
// Funding before InitializeAccount3 makes the initial WSOL balance available
// without SyncNative. Allocate separately to tolerate a prefunded address.
func (c *DbcClient) temporaryWSOL(ctx context.Context, owner, payer solana.PublicKey, seed string, amount uint64) (solana.PublicKey, []solana.Instruction, error) {
	const space = 165
	account, err := solana.CreateWithSeed(owner, seed, solana.TokenProgramID)
	if err != nil {
		return solana.PublicKey{}, nil, fmt.Errorf("derive temporary WSOL account: %w", err)
	}
	rent, err := c.rpc.GetMinimumBalanceForRentExemption(ctx, space, c.rpc.DefaultCommitment())
	if err != nil {
		return solana.PublicKey{}, nil, fmt.Errorf("get WSOL rent: %w", err)
	}
	if amount > math.MaxUint64-rent {
		return solana.PublicKey{}, nil, fmt.Errorf("WSOL funding exceeds uint64")
	}
	return account, []solana.Instruction{
		system.NewTransferInstruction(rent+amount, payer, account).Build(),
		system.NewAllocateWithSeedInstruction(owner, seed, space, solana.TokenProgramID, account, owner).Build(),
		token.NewInitializeAccount3Instruction(owner, account, solana.WrappedSol).Build(),
	}, nil
}
