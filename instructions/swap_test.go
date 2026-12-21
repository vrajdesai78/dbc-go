package instructions_test

import (
	"encoding/binary"
	"os"
	"testing"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/instructions"
	"github.com/gagliardetto/solana-go"
)

// TestSwapBuilderLocalnet checks mint owner resolution and optional referral account encoding.
// Use real mints from this validator unless both addresses were supplied.
func TestSwapBuilderLocalnet(t *testing.T) {
	f := newQuoteFixture(t)
	ctx, client := f.ctx, f.r
	spl, extended := solana.WrappedSol, solana.PublicKey{}
	if os.Getenv("DBC_SPL_MINT") != "" || os.Getenv("DBC_2022_MINT") != "" {
		if os.Getenv("DBC_SPL_MINT") == "" || os.Getenv("DBC_2022_MINT") == "" {
			t.Fatal("supply both mint addresses or neither")
		}
		spl = solana.MustPublicKeyFromBase58(os.Getenv("DBC_SPL_MINT"))
		extended = solana.MustPublicKeyFromBase58(os.Getenv("DBC_2022_MINT"))
	} else {
		extended = f.createToken2022Pool(t)
	}
	program, err := client.GetAccountInfo(ctx, dbc.ProgramID)
	if err != nil || program.Value == nil || !program.Value.Executable {
		t.Fatalf("local DBC program unavailable: %v", err)
	}
	p := instructions.SwapParams{
		Config: solana.PublicKey{1}, Pool: solana.PublicKey{2},
		InputTokenAccount: solana.PublicKey{3}, OutputTokenAccount: solana.PublicKey{4},
		BaseVault: solana.PublicKey{5}, QuoteVault: solana.PublicKey{6},
		Payer: solana.PublicKey{7}, AmountIn: 123456, MinOut: 789,
	}
	for _, tc := range []struct {
		name                                   string
		base, quote, baseProgram, quoteProgram solana.PublicKey
	}{
		{"2022 base", extended, spl, solana.Token2022ProgramID, solana.TokenProgramID},
		{"2022 quote", spl, extended, solana.TokenProgramID, solana.Token2022ProgramID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := p
			p.BaseMint, p.QuoteMint = tc.base, tc.quote
			for _, ref := range []solana.PublicKey{{}, dbc.ProgramID, {8}} {
				p.ReferralTokenAccount = ref
				ix, err := instructions.SwapWithRPC(ctx, client, p)
				if err != nil {
					t.Fatal(err)
				}
				checkSwap(t, ix, p, tc.baseProgram, tc.quoteProgram)
			}
		})
	}
	p.BaseMint, p.QuoteMint = spl, solana.WrappedSol
	for _, ref := range []solana.PublicKey{{}, {8}} {
		p.ReferralTokenAccount = ref
		ix := instructions.Swap(p.Config, p.Pool, p.InputTokenAccount, p.OutputTokenAccount,
			p.BaseVault, p.QuoteVault, p.BaseMint, p.QuoteMint, p.Payer, ref, p.AmountIn, p.MinOut)
		checkSwap(t, ix, p, solana.TokenProgramID, solana.TokenProgramID)
		if !ix.Accounts()[9].IsWritable {
			t.Fatal("legacy payer must remain writable")
		}
	}
	for _, bad := range []solana.PublicKey{dbc.ProgramID, solana.NewWallet().PublicKey()} {
		p.QuoteMint = bad
		if _, err := instructions.SwapWithRPC(ctx, client, p); err == nil {
			t.Fatalf("accepted invalid quote mint %s", bad)
		}
	}
}

func checkSwap(t *testing.T, ix solana.Instruction, p instructions.SwapParams, base, quote solana.PublicKey) {
	t.Helper()
	data, err := ix.Data()
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 24 || [8]byte(data[:8]) != [8]byte{248, 198, 158, 145, 225, 117, 135, 200} ||
		binary.LittleEndian.Uint64(data[8:]) != p.AmountIn || binary.LittleEndian.Uint64(data[16:]) != p.MinOut {
		t.Fatalf("unexpected swap data %x", data)
	}
	a := ix.Accounts()
	if ix.ProgramID() != dbc.ProgramID || len(a) != 16 || a[15].PublicKey != solana.SysVarInstructionsPubkey || a[15].IsWritable || a[15].IsSigner || !a[9].IsSigner ||
		a[10].PublicKey != base || a[11].PublicKey != quote || a[14].PublicKey != dbc.ProgramID {
		t.Fatalf("unexpected swap accounts: %v", a)
	}
	ref := p.ReferralTokenAccount
	if ref.IsZero() {
		ref = dbc.ProgramID
	}
	if a[12].PublicKey != ref || a[12].IsWritable != (ref != dbc.ProgramID) || a[12].IsSigner {
		t.Fatalf("unexpected referral meta: %+v", a[12])
	}
}
