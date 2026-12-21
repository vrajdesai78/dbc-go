package instructions_test

import (
	"bytes"
	"crypto/ed25519"
	"reflect"
	"testing"

	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/MeteoraAg/dbc-go/instructions"
	bin "github.com/gagliardetto/binary"
	"github.com/gagliardetto/solana-go"
	ata "github.com/gagliardetto/solana-go/programs/associated-token-account"
	"github.com/gagliardetto/solana-go/programs/system"
	"github.com/gagliardetto/solana-go/programs/token"
	token2022 "github.com/gagliardetto/solana-go/programs/token-2022"
	"github.com/gagliardetto/solana-go/rpc"
)

// TestCreatePoolLocalnet verifies mint, vault and metadata accounts for both quote token programs.
func TestCreatePoolLocalnet(t *testing.T) {
	ctx, client, r, payer := localnet(t)
	quote2022 := solana.NewWallet()
	rent, err := r.GetMinimumBalanceForRentExemption(ctx, token.MINT_SIZE, rpc.CommitmentConfirmed)
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, []solana.Instruction{
		system.NewCreateAccountInstruction(rent, token.MINT_SIZE, solana.Token2022ProgramID, payer.PublicKey(), quote2022.PublicKey()).Build(),
		token.NewInitializeMint2InstructionBuilder().SetDecimals(9).SetMintAuthority(payer.PublicKey()).
			SetMintAccount(quote2022.PublicKey()).Build().SetProgramID(solana.Token2022ProgramID),
	}, payer, quote2022)

	// The validator seeds a DBC TokenBadge for this deterministic local mint.
	// Initialize the mint itself on chain with an immutable, capped fee.
	feeMint := &solana.Wallet{PrivateKey: solana.PrivateKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))}
	size, err := token2022.CalculateMintLen([]token2022.ExtensionType{token2022.ExtensionTransferFeeConfig})
	if err != nil {
		t.Fatal(err)
	}
	rent, err = r.GetMinimumBalanceForRentExemption(ctx, uint64(size), rpc.CommitmentConfirmed)
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, []solana.Instruction{
		system.NewCreateAccountInstruction(rent, uint64(size), solana.Token2022ProgramID, payer.PublicKey(), feeMint.PublicKey()).Build(),
		token2022.NewInitializeTransferFeeConfigInstruction(nil, nil, 200, 123, feeMint.PublicKey()).Build(),
		token.NewInitializeMint2InstructionBuilder().SetDecimals(9).SetMintAuthority(payer.PublicKey()).
			SetMintAccount(feeMint.PublicKey()).Build().SetProgramID(solana.Token2022ProgramID),
	}, payer, feeMint)

	for _, tc := range []struct {
		name          string
		mint, program solana.PublicKey
	}{
		{"wrapped SOL", solana.WrappedSol, solana.TokenProgramID},
		{"Token-2022 quote", quote2022.PublicKey(), solana.Token2022ProgramID},
		{"capped quote fee", feeMint.PublicKey(), solana.Token2022ProgramID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, creator, mint := solana.NewWallet(), solana.NewWallet(), solana.NewWallet()
			cfg := testConfig()
			if tc.mint == feeMint.PublicKey() {
				// DBC requires constant supply and compounding for transfer-fee mints.
				cfg.TokenSupply = &dbc.TokenSupplyParams{PreMigrationTokenSupply: 100_000_000_000, PostMigrationTokenSupply: 100_000_000_000}
				cfg.MigrationFeeOption = 6
				cfg.MigratedPoolFee = dbc.MigratedPoolFee{CollectFeeMode: 2, PoolFeeBps: 100}
				cfg.CompoundingFeeBps = 5000
			}
			ix, err := client.CreateConfig(ctx, instructions.CreateConfigParams{
				Config: config.PublicKey(), Payer: payer.PublicKey(), FeeClaimer: payer.PublicKey(),
				LeftoverReceiver: payer.PublicKey(), QuoteMint: tc.mint, ConfigParameters: cfg,
			})
			if err != nil {
				t.Fatal(err)
			}
			sendLocal(t, ctx, r, []solana.Instruction{ix}, payer, config)

			p := instructions.CreatePoolParams{
				Config: config.PublicKey(), PoolCreator: creator.PublicKey(),
				Payer: payer.PublicKey(), BaseMint: mint.PublicKey(),
				Name: "Local Test", Symbol: "LOCAL", URI: "https://example.org/local.json",
			}
			ixs, err := client.CreatePool(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			if len(ixs) != 1 {
				t.Fatalf("expected one initialization instruction, got %d", len(ixs))
			}
			pool := helpers.DeriveDbcPoolPDA(tc.mint, p.BaseMint, p.Config)
			baseVault := helpers.DeriveTokenVaultPDA(pool, p.BaseMint)
			quoteVault := helpers.DeriveTokenVaultPDA(pool, tc.mint)
			metadata := helpers.DeriveMintMetadataPDA(p.BaseMint)
			if tc.program == solana.TokenProgramID {
				legacy := instructions.InitializeVirtualPoolWithSplToken(p.Config, p.PoolCreator, p.BaseMint, tc.mint, pool, baseVault, quoteVault, metadata, p.Payer, p.Name, p.Symbol, p.URI)
				want, err := legacy.Data()
				if err != nil {
					t.Fatal(err)
				}
				data, err := ixs[0].Data()
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(want, data) || !reflect.DeepEqual(legacy.Accounts(), ixs[0].Accounts()) {
					t.Fatal("legacy and resolved SPL builders disagree")
				}
			}
			sendLocal(t, ctx, r, ixs, payer, creator, mint)
			state, err := instructions.GetPool(ctx, pool, r)
			if err != nil {
				t.Fatal(err)
			}
			if state.Creator != p.PoolCreator || state.Config != p.Config || state.BaseMint != p.BaseMint ||
				state.BaseVault != baseVault || state.QuoteVault != quoteVault || state.QuoteReserve != 0 ||
				state.BaseReserve == 0 || state.SqrtPrice.BigInt().Cmp(cfg.SqrtStartPrice.BigInt()) != 0 {
				t.Fatalf("unexpected pool state: %+v", state)
			}
			accounts, err := r.GetMultipleAccountsWithOpts(ctx, []solana.PublicKey{p.BaseMint, baseVault, quoteVault, metadata}, &rpc.GetMultipleAccountsOpts{Encoding: solana.EncodingBase64, Commitment: rpc.CommitmentConfirmed})
			if err != nil {
				t.Fatal(err)
			}
			if len(accounts.Value) != 4 {
				t.Fatalf("expected four accounts, got %d", len(accounts.Value))
			}
			owners := []solana.PublicKey{solana.TokenProgramID, solana.TokenProgramID, tc.program, solana.TokenMetadataProgramID}
			for i, account := range accounts.Value {
				if account == nil {
					t.Fatalf("missing account %d", i)
				}
				if account.Owner != owners[i] {
					t.Fatalf("wrong program owner for account %d", i)
				}
			}
			var base token.Mint
			if err := bin.NewBinDecoder(accounts.Value[0].Data.GetBinary()).Decode(&base); err != nil {
				t.Fatal(err)
			}
			if base.Decimals != cfg.TokenDecimal || base.Supply != state.BaseReserve || base.MintAuthority != nil {
				t.Fatalf("unexpected mint: %+v", base)
			}
			for i, expected := range []struct {
				mint    solana.PublicKey
				balance uint64
			}{{p.BaseMint, state.BaseReserve}, {tc.mint, 0}} {
				var vault token.Account
				if err := bin.NewBinDecoder(accounts.Value[i+1].Data.GetBinary()).Decode(&vault); err != nil {
					t.Fatal(err)
				}
				if vault.Owner != helpers.DerivePoolAuthorityPDA() || vault.Mint != expected.mint || vault.Amount != expected.balance {
					t.Fatalf("unexpected vault %d: %+v", i, vault)
				}
			}
			meta := accounts.Value[3]
			for _, field := range []string{p.Name, p.Symbol, p.URI} {
				if !bytes.Contains(meta.Data.GetBinary(), []byte(field)) {
					t.Fatalf("missing metadata %q", field)
				}
			}
			if tc.program == solana.Token2022ProgramID {
				f := quoteFixture{ctx: ctx, client: client, r: r, payer: payer, pool: pool}
				owner := payer.PublicKey()
				f.cfg, err = client.GetPoolConfig(ctx, p.Config)
				if err != nil {
					t.Fatal(err)
				}
				f.quote, _, err = solana.FindAssociatedTokenAddressWithProgram(owner, tc.mint, tc.program)
				if err != nil {
					t.Fatal(err)
				}
				f.base, _, err = solana.FindAssociatedTokenAddress(owner, p.BaseMint)
				if err != nil {
					t.Fatal(err)
				}
				sendLocal(t, ctx, r, []solana.Instruction{
					ata.NewCreateInstructionWithTokenProgram(owner, owner, tc.mint, tc.program).Build(),
					ata.NewCreateInstruction(owner, owner, p.BaseMint).Build(),
					token.NewMintToInstruction(50_000_000, tc.mint, f.quote, owner, nil).Build().SetProgramID(tc.program),
				}, payer)
				buy := f.snapshot(t)
				buy.Amount = 10_000_000
				if _, err := client.SwapQuote(buy); err == nil {
					t.Fatal("accepted missing quote fee information")
				}
				fee := &instructions.TransferFee{}
				if tc.mint == feeMint.PublicKey() {
					fee = &instructions.TransferFee{BasisPoints: 200, MaximumFee: 123}
				}
				buy.QuoteTransferFee = fee
				snapshot, err := client.GetSwapSnapshot(ctx, pool)
				if err != nil {
					t.Fatal(err)
				}
				q, err := snapshot.Quote(instructions.QuoteRequest{Amount: buy.Amount, SlippageBps: buy.SlippageBps})
				if err != nil {
					t.Fatal(err)
				}
				want, err := client.SwapQuote(buy)
				if err != nil || q != want {
					t.Fatalf("snapshot quote %+v, expected %+v: %v", q, want, err)
				}
				if got := f.trade(t, buy, true).QuoteTransferFee; got != fee.MaximumFee {
					t.Fatalf("buy quote transfer fee = %d, want %d", got, fee.MaximumFee)
				}
				sell := f.snapshot(t)
				sell.Mode, sell.Direction, sell.Amount = instructions.ExactOut, instructions.Sell, 1_000_000
				sell.QuoteTransferFee = fee
				if got := f.trade(t, sell, true).QuoteTransferFee; got != fee.MaximumFee {
					t.Fatalf("sell quote transfer fee = %d, want %d", got, fee.MaximumFee)
				}
			}
		})
	}
}
