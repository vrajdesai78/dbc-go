package instructions_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/MeteoraAg/dbc-go/common"
	dbc "github.com/MeteoraAg/dbc-go/generated"
	bin "github.com/gagliardetto/binary"
	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
)

func seededValidator(t *testing.T, program, accounts string) string {
	t.Helper()
	const endpoint = "http://127.0.0.1:19009"
	// Keep the ledger path short enough for the validator's Unix socket on macOS.
	ledger, err := os.MkdirTemp("", "dbc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(ledger); err != nil {
			t.Error(err)
		}
	})
	cmd := exec.Command("solana-test-validator", "--quiet", "--bind-address", "127.0.0.1",
		"--rpc-port", "19009", "--faucet-port", "19008", "--gossip-port", "19011", "--ledger", ledger, "--dynamic-port-range", "19020-19120",
		"--account-dir", accounts, "--bpf-program", dbc.ProgramID.String(), program)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait() })
	r := rpc.New(endpoint)
	defer r.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		if health, err := r.GetHealth(ctx); err == nil && health == rpc.HealthOk {
			return endpoint
		}
		time.Sleep(150 * time.Millisecond)
	}
	log, _ := os.ReadFile(filepath.Join(ledger, "validator.log"))
	t.Fatalf("seeded validator did not start on port 19009: %s", log[max(len(log)-1600, 0):])
	return ""
}

// Export only the public accounts needed to trade on a fresh validator.
func (f *quoteFixture) exportPool(t *testing.T, dir string, s *common.Pool) {
	t.Helper()
	keys := []solana.PublicKey{s.Config, f.pool, s.BaseMint, s.BaseVault, s.QuoteVault}
	accounts, err := f.r.GetMultipleAccountsWithOpts(f.ctx, keys, &rpc.GetMultipleAccountsOpts{Encoding: solana.EncodingBase64, Commitment: rpc.CommitmentConfirmed})
	if err != nil {
		t.Fatal(err)
	}
	for i, key := range keys {
		a := accounts.Value[i]
		var data []byte
		switch key {
		case s.Config:
			data, err = bin.MarshalBorsh(f.cfg)
		case f.pool:
			data, err = bin.MarshalBorsh(&dbc.VirtualPool{PoolState: *s})
		}
		if err != nil {
			t.Fatal(err)
		}
		if data != nil {
			if len(data) != len(a.Data.GetBinary()) {
				t.Fatal("unexpected account length")
			}
			a.Data = rpc.DataBytesOrJSONFromBytes(data)
		}
		encoded, err := json.Marshal(map[string]any{"pubkey": key, "account": a})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, key.String()+".json"), encoded, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
