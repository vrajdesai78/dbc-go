package instructions_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/MeteoraAg/dbc-go/common"
	dbc "github.com/MeteoraAg/dbc-go/generated"
	"github.com/MeteoraAg/dbc-go/helpers"
	"github.com/MeteoraAg/dbc-go/instructions"
	bin "github.com/gagliardetto/binary"
	"github.com/gagliardetto/solana-go"
	ata "github.com/gagliardetto/solana-go/programs/associated-token-account"
	"github.com/gagliardetto/solana-go/programs/system"
	"github.com/gagliardetto/solana-go/programs/token"
	"github.com/gagliardetto/solana-go/rpc"
)

// TestStateLocalnet checks pool discovery, reserves, fee metrics and progress after trading.
func TestStateLocalnet(t *testing.T) {
	ctx, client, r, payer := localnet(t)
	owner := payer.PublicKey()
	cfg := testConfig()
	cfg.EnableFirstSwapWithMinFee = false
	cfg.MigrationQuoteThreshold = 99_000_000
	newConfig := func() solana.PublicKey {
		t.Helper()
		key := solana.NewWallet()
		ix, err := client.CreateConfig(ctx, instructions.CreateConfigParams{
			Config: key.PublicKey(), Payer: owner, FeeClaimer: owner, LeftoverReceiver: owner,
			QuoteMint: solana.WrappedSol, ConfigParameters: cfg,
		})
		if err != nil {
			t.Fatal(err)
		}
		sendLocal(t, ctx, r, []solana.Instruction{ix}, payer, key)
		return key.PublicKey()
	}
	newPool := func(config solana.PublicKey) solana.PublicKey {
		t.Helper()
		mint := solana.NewWallet()
		ixs, err := client.CreatePool(ctx, instructions.CreatePoolParams{
			Config: config, PoolCreator: owner, Payer: owner, BaseMint: mint.PublicKey(),
			Name: "State test", Symbol: "STATE", URI: "https://example.org/state.json",
		})
		if err != nil {
			t.Fatal(err)
		}
		sendLocal(t, ctx, r, ixs, payer, mint)
		return helpers.DeriveDbcPoolPDA(solana.WrappedSol, mint.PublicKey(), config)
	}

	config := newConfig()
	got, err := client.GetPoolConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	checkConfigWire(t, ctx, r, config, got, solana.PublicKey{})
	if got.MigrationQuoteThreshold != cfg.MigrationQuoteThreshold || got.QuoteMint != solana.WrappedSol {
		t.Fatal("wrong config")
	}
	empty, err := client.GetPoolsByConfig(ctx, config)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty config: %v, %v", empty, err)
	}
	first, second := newPool(config), newPool(config)
	newPool(newConfig())
	pools, err := client.GetPoolsByConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	expected := map[solana.PublicKey]bool{first: true, second: true}
	for _, p := range pools {
		if !expected[p.Address] || p.State.Config != config {
			t.Fatalf("unexpected pool %s", p.Address)
		}
		delete(expected, p.Address)
	}
	if len(expected) != 0 {
		t.Fatalf("missing pools %v", expected)
	}
	if _, err := client.GetPool(ctx, config); err == nil {
		t.Fatal("accepted config as pool")
	}
	if _, err := client.GetPoolConfig(ctx, first); err == nil {
		t.Fatal("accepted pool as config")
	}
	if _, err := client.GetPool(ctx, solana.WrappedSol); err == nil {
		t.Fatal("accepted wrong owner")
	}

	state, err := client.GetPool(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if state.Config != config || state.Creator != owner || state.QuoteReserve != 0 {
		t.Fatal("wrong initial pool state")
	}
	check := func(buys uint64) {
		t.Helper()
		progress, err := client.GetBondingCurveProgress(ctx, first)
		if err != nil {
			t.Fatal(err)
		}
		if progress != float64(buys)/2 {
			t.Fatalf("after %d buys: progress %g", buys, progress)
		}
		metrics, err := client.GetPoolFeeMetrics(ctx, first)
		if err != nil {
			t.Fatal(err)
		}
		// 1% of 50M is 500k. Protocol takes 100k, creator takes 25% of the remainder.
		var want common.PoolFeeMetrics
		want.Current.CreatorQuoteFee = 100_000 * buys
		want.Current.PartnerQuoteFee = 300_000 * buys
		want.Total.TotalTradingQuoteFee = 400_000 * buys
		if *metrics != want {
			t.Fatalf("after %d buys: metrics %+v, want %+v", buys, metrics, want)
		}
	}
	check(0)
	input, _, err := solana.FindAssociatedTokenAddress(owner, solana.WrappedSol)
	if err != nil {
		t.Fatal(err)
	}
	output, _, err := solana.FindAssociatedTokenAddress(owner, state.BaseMint)
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, []solana.Instruction{
		ata.NewCreateInstruction(owner, owner, solana.WrappedSol).Build(),
		ata.NewCreateInstruction(owner, owner, state.BaseMint).Build(),
		system.NewTransferInstruction(100_000_000, owner, input).Build(),
		token.NewSyncNativeInstruction(input).Build(),
	}, payer)

	// Single-range reference amounts from the Rust Q64 formulas for this
	// fixture: delta sqrt = floor(49.5M * 2^64 / 100B), output rounded down.
	for i, quote := range []struct {
		out  uint64
		sqrt string
	}{
		{49_475_509, "18455875212026037844"},
		{49_426_577, "18465006350342524072"},
	} {
		predicted, err := client.SwapQuote(instructions.SwapQuoteParams{
			Pool: state, Config: got, CurrentSlot: state.ActivationPoint, Direction: instructions.Buy,
			Mode: instructions.ExactIn, Amount: 50_000_000,
		})
		if err != nil || predicted.AmountIn != 50_000_000 || predicted.AmountOut != quote.out || predicted.NextSqrtPrice.String() != quote.sqrt ||
			predicted.ProtocolFee != 100_000 || predicted.TradingFee != 400_000 || predicted.ReferralFee != 0 {
			t.Fatalf("buy %d: quote %+v, %v", i+1, predicted, err)
		}
		ix := instructions.Swap(config, first, input, output, state.BaseVault, state.QuoteVault, state.BaseMint, solana.WrappedSol, owner, solana.PublicKey{}, 50_000_000, quote.out)
		sendLocal(t, ctx, r, []solana.Instruction{ix}, payer)
		next, err := client.GetPool(ctx, first)
		if err != nil {
			t.Fatal(err)
		}
		if state.BaseReserve-next.BaseReserve != quote.out || next.QuoteReserve-state.QuoteReserve != 49_500_000 ||
			next.ProtocolQuoteFee-state.ProtocolQuoteFee != 100_000 || next.SqrtPrice.String() != quote.sqrt {
			t.Fatalf("buy %d: base out %d, quote delta %d, protocol delta %d, price %s", i+1, state.BaseReserve-next.BaseReserve, next.QuoteReserve-state.QuoteReserve, next.ProtocolQuoteFee-state.ProtocolQuoteFee, next.SqrtPrice.String())
		}
		check(uint64(i + 1))
		state = next
	}
}

// TestStateTransferHookLocalnet checks hook pool discovery and counts hook calls during a swap and both claims.
func TestStateTransferHookLocalnet(t *testing.T) {
	ctx, client, r, payer := localnet(t)
	owner := payer.PublicKey()
	config, mint := solana.NewWallet(), solana.NewWallet()
	hook := solana.MustPublicKeyFromBase58("EBZDYx7599krFc4m2govwBdZcicr4GgepqC78m71nsHS")
	cfg := testConfig()
	cfg.TokenType = 1
	cfg.CollectFeeMode = 1
	ix, err := client.CreateConfig(ctx, instructions.CreateConfigParams{Config: config.PublicKey(), FeeClaimer: owner, LeftoverReceiver: owner, QuoteMint: solana.WrappedSol, Payer: owner, ConfigParameters: cfg, TransferHookProgram: hook})
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, []solana.Instruction{ix}, payer, config)
	got, err := client.GetPoolConfig(ctx, config.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	checkConfigWire(t, ctx, r, config.PublicKey(), got, hook)
	if got.TokenType != 1 || got.MigrationQuoteThreshold != cfg.MigrationQuoteThreshold || got.QuoteMint != solana.WrappedSol {
		t.Fatal("wrong hook config")
	}
	pool := helpers.DeriveDbcPoolPDA(solana.WrappedSol, mint.PublicKey(), config.PublicKey())
	create, err := client.CreatePool(ctx, instructions.CreatePoolParams{Config: config.PublicKey(), BaseMint: mint.PublicKey(), Payer: owner, PoolCreator: owner, Name: "Hook test", Symbol: "HOOK"})
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, create, payer, mint)
	pools, err := client.GetPoolsByConfig(ctx, config.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if len(pools) != 1 || pools[0].Address != pool || pools[0].State.BaseMint != mint.PublicKey() {
		t.Fatalf("wrong hook pool list: %+v", pools)
	}
	if _, err := client.Swap(ctx, instructions.SwapParams{Pool: pool, Payer: owner, AmountIn: 1}); err == nil {
		t.Fatal("accepted hook pool for swap2")
	}
	claim := instructions.ClaimTradingFeeParams{Pool: pool, Claimer: owner, MaxQuoteAmount: 1}
	if _, err := client.ClaimCreatorTradingFee(ctx, claim); err == nil {
		t.Fatal("accepted hook pool without hook accounts")
	}
	if _, err := client.ClaimPartnerTradingFee(ctx, claim); err == nil {
		t.Fatal("accepted hook pool without hook accounts")
	}
	if progress, err := client.GetBondingCurveProgress(ctx, pool); err != nil || progress != 0 {
		t.Fatalf("hook pool progress: %g, %v", progress, err)
	}
	base := mint.PublicKey()
	list, _, err := solana.FindProgramAddress([][]byte{[]byte("extra-account-metas"), base[:]}, hook)
	if err != nil {
		t.Fatal(err)
	}
	counter, _, err := solana.FindProgramAddress([][]byte{[]byte("counter"), base[:]}, hook)
	if err != nil {
		t.Fatal(err)
	}
	// initialize_extra_account_meta_list from the counter fixture IDL.
	setup := solana.NewInstruction(hook, solana.AccountMetaSlice{
		solana.Meta(owner).WRITE().SIGNER(), solana.Meta(list).WRITE(),
		solana.Meta(base), solana.Meta(counter).WRITE(),
		solana.Meta(solana.Token2022ProgramID), solana.Meta(solana.SPLAssociatedTokenAccountProgramID),
		solana.Meta(solana.SystemProgramID),
	}, []byte{92, 197, 174, 197, 41, 124, 19, 3})
	sendLocal(t, ctx, r, []solana.Instruction{setup}, payer)
	metas := solana.AccountMetaSlice{solana.Meta(list), solana.Meta(counter).WRITE(), solana.Meta(hook)}
	f := quoteFixture{ctx: ctx, r: r, client: client, payer: payer, pool: pool, cfg: got}
	buy := f.snapshot(t)
	buy.Amount = 10_000_000
	quote, err := client.SwapQuote(buy)
	if err != nil {
		t.Fatal(err)
	}
	trade, err := client.Swap(ctx, instructions.SwapParams{
		Pool: pool, Payer: owner, AmountIn: buy.Amount, MinOut: quote.MinimumAmountOut, BaseHookAccounts: metas,
	})
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, trade, payer)
	dest, _, err := solana.FindAssociatedTokenAddressWithProgram(owner, base, solana.Token2022ProgramID)
	if err != nil {
		t.Fatal(err)
	}
	after := f.snapshot(t).Pool
	if f.balance(t, dest) != quote.AmountOut || after.SqrtPrice != quote.NextSqrtPrice || after.Metrics.TotalTradingBaseFee != quote.TradingFee || after.Metrics.TotalProtocolBaseFee != quote.ProtocolFee {
		t.Fatal("hook trade differs from quote")
	}
	claim.MaxBaseAmount = ^uint64(0)
	claim.MaxQuoteAmount = 0
	claim.BaseHookAccounts = metas
	creator, err := client.ClaimCreatorTradingFee(ctx, claim)
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, creator, payer)
	partner, err := client.ClaimPartnerTradingFee(ctx, claim)
	if err != nil {
		t.Fatal(err)
	}
	sendLocal(t, ctx, r, partner, payer)
	info, err := r.GetAccountInfoWithOpts(ctx, counter, &rpc.GetAccountInfoOpts{Commitment: rpc.CommitmentConfirmed})
	if err != nil {
		t.Fatal(err)
	}
	if info.Value.Data.GetBinary()[8] != 3 {
		t.Fatal("expected three hook invocations")
	}
}

func checkConfigWire(t *testing.T, ctx context.Context, r *rpc.Client, key solana.PublicKey, want *common.PoolConfig, hook solana.PublicKey) {
	t.Helper()
	info, err := r.GetAccountInfoWithOpts(ctx, key, &rpc.GetAccountInfoOpts{Commitment: rpc.CommitmentConfirmed})
	if err != nil {
		t.Fatal(err)
	}
	data := info.Value.Data.GetBinary()
	var standard dbc.PoolConfig
	var extended dbc.ConfigWithTransferHook
	var account any = &standard
	if !hook.IsZero() {
		account = &extended
	}
	if err := bin.NewBorshDecoder(data).Decode(account); err != nil {
		t.Fatal(err)
	}
	encoded, err := bin.MarshalBorsh(account)
	if err != nil || !bytes.Equal(encoded, data) {
		t.Fatalf("config %s round trip: got %d bytes, want %d: %v", key, len(encoded), len(data), err)
	}
	if !hook.IsZero() {
		standard = extended.Config
		copy(standard.Discriminator[:], dbc.PoolConfigDiscriminator)
	}
	if standard != *want || extended.TransferHookProgram != hook {
		t.Fatal("generated config differs from client read")
	}
	if bin.NewBorshDecoder(data[:len(data)-1]).Decode(account) == nil {
		t.Fatal("accepted truncated config")
	}
}
