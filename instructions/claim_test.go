package instructions_test

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/MeteoraAg/dbc-go/instructions"
	"github.com/gagliardetto/solana-go"
	ata "github.com/gagliardetto/solana-go/programs/associated-token-account"
	"github.com/gagliardetto/solana-go/programs/system"
	"github.com/gagliardetto/solana-go/programs/token"
	"github.com/gagliardetto/solana-go/rpc"
)

// TestClaimAndTransferLocalnet checks fee payouts and claim authority after transferring the creator role.
func TestClaimAndTransferLocalnet(t *testing.T) {
	t.Run("quote fees", func(t *testing.T) { checkClaims(t, false) })
	t.Run("base fees", func(t *testing.T) { checkClaims(t, true) })
}

func checkClaims(t *testing.T, baseFees bool) {
	ctx, client, r, payer := localnet(t)
	creator, partner, next := solana.NewWallet(), solana.NewWallet(), solana.NewWallet()
	config, mint := solana.NewWallet(), solana.NewWallet()
	owner := payer.PublicKey()
	cfg := testConfig()
	cfg.EnableFirstSwapWithMinFee = false
	// One 50M-unit buy on testConfig's single range, 1% fee, no referral.
	// Output fees apply to 49,975,012 gross base units, rounded up.
	out, creatorFee, partnerFee := uint64(49_475_509), uint64(100_000), uint64(300_000)
	feeMint := solana.WrappedSol
	if baseFees {
		cfg.CollectFeeMode = 1
		out, creatorFee, partnerFee = 49_475_261, 99_950, 299_851
		feeMint = mint.PublicKey()
	}
	create, err := client.CreateConfig(ctx, instructions.CreateConfigParams{
		Config: config.PublicKey(), Payer: owner, FeeClaimer: partner.PublicKey(), LeftoverReceiver: owner,
		QuoteMint: solana.WrappedSol, ConfigParameters: cfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, []solana.Instruction{create}, payer, config)
	init, err := client.CreatePool(ctx, instructions.CreatePoolParams{
		PoolCreator: creator.PublicKey(), Config: config.PublicKey(), BaseMint: mint.PublicKey(), Payer: owner,
		Name: "Fee test", Symbol: "FEE", URI: "https://example.org/fees.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, init, payer, creator, mint)
	pool := helpers.DeriveDbcPoolPDA(solana.WrappedSol, mint.PublicKey(), config.PublicKey())
	state, err := client.GetPool(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := client.GetPoolConfig(ctx, config.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	q, err := client.SwapQuote(instructions.SwapQuoteParams{
		Pool: state, Config: snapshot, CurrentSlot: state.ActivationPoint, Direction: instructions.Buy,
		Mode: instructions.ExactIn, Amount: 50_000_000,
	})
	if err != nil || q.AmountOut != out || q.TradingFee != creatorFee+partnerFee || q.ReferralFee != 0 {
		t.Fatalf("quote %+v, %v", q, err)
	}
	address := func(wallet, mint solana.PublicKey) solana.PublicKey {
		t.Helper()
		key, _, err := solana.FindAssociatedTokenAddress(wallet, mint)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	balance := func(wallet, mint solana.PublicKey) uint64 {
		t.Helper()
		got, err := r.GetTokenAccountBalance(ctx, address(wallet, mint), rpc.CommitmentConfirmed)
		if err != nil {
			t.Fatal(err)
		}
		amount, err := strconv.ParseUint(got.Value.Amount, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return amount
	}
	input, output := address(owner, solana.WrappedSol), address(owner, mint.PublicKey())
	sendLocal(t, ctx, r, []solana.Instruction{
		ata.NewCreateInstruction(owner, owner, solana.WrappedSol).Build(),
		ata.NewCreateInstruction(owner, owner, mint.PublicKey()).Build(),
		system.NewTransferInstruction(50_000_000, owner, input).Build(),
		token.NewSyncNativeInstruction(input).Build(),
		instructions.Swap(config.PublicKey(), pool, input, output, state.BaseVault, state.QuoteVault,
			mint.PublicKey(), solana.WrappedSol, owner, solana.PublicKey{}, 50_000_000, out),
	}, payer)
	if got := balance(owner, mint.PublicKey()); got != out {
		t.Fatalf("buy output %d, want %d", got, out)
	}
	afterBuy, err := client.GetPool(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if afterBuy.SqrtPrice.BigInt().Cmp(q.NextSqrtPrice.BigInt()) != 0 || afterBuy.ProtocolBaseFee+afterBuy.ProtocolQuoteFee != q.ProtocolFee || balance(owner, solana.WrappedSol) != 50_000_000-q.AmountIn {
		t.Fatal("buy differed from quote")
	}
	check := func(creatorLeft, partnerLeft uint64) {
		t.Helper()
		m, err := client.GetPoolFeeMetrics(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		c, p, total := m.Current.CreatorQuoteFee, m.Current.PartnerQuoteFee, m.Total.TotalTradingQuoteFee
		if baseFees {
			c, p, total = m.Current.CreatorBaseFee, m.Current.PartnerBaseFee, m.Total.TotalTradingBaseFee
		}
		if c != creatorLeft || p != partnerLeft || total != creatorFee+partnerFee {
			t.Fatalf("fee balances %+v, want creator %d partner %d lifetime %d", m, creatorLeft, partnerLeft, creatorFee+partnerFee)
		}
	}
	check(creatorFee, partnerFee)
	const partial = 40_000
	params := instructions.ClaimTradingFeeParams{Pool: pool, Claimer: creator.PublicKey(), Payer: owner,
		MaxBaseAmount: partial, MaxQuoteAmount: partial, KeepWrappedSOL: true}
	if _, err := client.ClaimPartnerTradingFee(ctx, params); err == nil {
		t.Fatal("creator accepted as partner")
	}
	claim, err := client.ClaimCreatorTradingFee(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, claim, payer, creator)
	if got := balance(creator.PublicKey(), feeMint); got != partial {
		t.Fatalf("creator got %d", got)
	}
	check(creatorFee-partial, partnerFee)

	transfer := instructions.TransferPoolCreatorParams{Pool: pool, Creator: creator.PublicKey(), NewCreator: creator.PublicKey()}
	if _, err := client.TransferPoolCreator(ctx, transfer); err == nil {
		t.Fatal("accepted self-transfer")
	}
	transfer.NewCreator = next.PublicKey()
	ix, err := client.TransferPoolCreator(ctx, transfer)
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, []solana.Instruction{ix}, payer, creator)
	updated, err := client.GetPool(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Creator != next.PublicKey() {
		t.Fatal("creator did not change")
	}
	if _, err := client.ClaimCreatorTradingFee(ctx, params); err == nil {
		t.Fatal("accepted former creator")
	}
	if _, err := client.TransferPoolCreator(ctx, transfer); err == nil {
		t.Fatal("former creator can transfer again")
	}
	// Rebuild a signed transaction from the previously valid instructions.
	// Check the program's own authority guard independently of the client.
	stale := signedLocal(t, ctx, r, claim, payer, creator)
	sim, err := r.SimulateTransactionWithOpts(ctx, stale, &rpc.SimulateTransactionOpts{SigVerify: true, Commitment: rpc.CommitmentConfirmed})
	if err != nil {
		t.Fatal(err)
	}
	if sim.Value.Err == nil || !strings.Contains(strings.Join(sim.Value.Logs, " "), "Unauthorized") {
		t.Fatalf("expected DBC Unauthorized, got %v: %v", sim.Value.Err, sim.Value.Logs)
	}

	params.Claimer = next.PublicKey()
	params.MaxBaseAmount, params.MaxQuoteAmount = math.MaxUint64, math.MaxUint64
	remaining, err := client.ClaimCreatorTradingFee(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, remaining, payer, next)
	if got := balance(next.PublicKey(), feeMint); got != creatorFee-partial {
		t.Fatalf("new creator got %d", got)
	}
	check(0, partnerFee)

	params.Claimer = partner.PublicKey()
	params.Receiver = owner
	params.KeepWrappedSOL = false
	// The SOL receiver pays rent and receives it back. A separate transaction
	// payer covers network fees so the net SOL payout can be checked exactly.
	var before uint64
	if !baseFees {
		sendLocal(t, ctx, r, []solana.Instruction{system.NewTransferInstruction(5_000_000, owner, partner.PublicKey()).Build()}, payer)
		b, err := r.GetBalance(ctx, owner, rpc.CommitmentConfirmed)
		if err != nil {
			t.Fatal(err)
		}
		before = b.Value
	} else {
		before = balance(owner, feeMint)
	}
	partnerClaim, err := client.ClaimPartnerTradingFee(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if baseFees {
		sendLocal(t, ctx, r, partnerClaim, payer, partner)
		if got := balance(owner, feeMint) - before; got != partnerFee {
			t.Fatalf("partner base payout %d", got)
		}
	} else {
		sendLocal(t, ctx, r, partnerClaim, partner, payer)
		b, err := r.GetBalance(ctx, owner, rpc.CommitmentConfirmed)
		if err != nil {
			t.Fatal(err)
		}
		if got := b.Value - before; got != partnerFee {
			t.Fatalf("partner SOL payout %d", got)
		}
		if balance(owner, solana.WrappedSol) != 0 {
			t.Fatal("existing WSOL account changed")
		}
	}
	check(0, 0)
}
