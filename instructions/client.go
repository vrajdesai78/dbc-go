package instructions

import (
	"fmt"
	"net/url"

	"github.com/gagliardetto/solana-go/rpc"
)

// DbcClient resolves DBC accounts and builds unsigned instructions.
type DbcClient struct {
	rpc *rpc.Client
}

// NewDbcClient creates a reusable client for an HTTP or HTTPS Solana RPC endpoint.
func NewDbcClient(rpcURL string) (*DbcClient, error) {
	u, err := url.Parse(rpcURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("expected an HTTP or HTTPS Solana RPC URL")
	}
	return &DbcClient{rpc: rpc.NewWithCommitment(rpcURL, rpc.CommitmentConfirmed)}, nil
}

// Close releases the client's RPC transport resources.
func (c *DbcClient) Close() error { return c.rpc.Close() }
