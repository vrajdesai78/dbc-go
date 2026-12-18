package helpers

import (
	"bytes"
	"fmt"

	"github.com/MeteoraAg/dbc-go/common"
	dbc "github.com/MeteoraAg/dbc-go/generated"
	bin "github.com/gagliardetto/binary"
	"github.com/gagliardetto/solana-go"
)

// DeserializePoolConfig extracts the shared configuration from either DBC config variant.
func DeserializePoolConfig(data []byte) (*common.PoolConfig, error) {
	config, _, err := DecodeConfig(data)
	return config, err
}

// DecodeConfig also returns the hook program, or the zero key for an ordinary config.
func DecodeConfig(data []byte) (*common.PoolConfig, solana.PublicKey, error) {
	if bytes.HasPrefix(data, dbc.ConfigWithTransferHookDiscriminator) {
		// Rust embeds the PoolConfig fields without a second discriminator.
		// Supply it for Codama's nested account decoder without modifying the input.
		tag := dbc.ConfigWithTransferHookDiscriminator
		buf := make([]byte, 0, len(data)+len(dbc.PoolConfigDiscriminator))
		buf = append(buf, tag...)
		buf = append(buf, dbc.PoolConfigDiscriminator...)
		buf = append(buf, data[len(tag):]...)
		var hook dbc.ConfigWithTransferHook
		if err := bin.NewBorshDecoder(buf).Decode(&hook); err != nil {
			return nil, solana.PublicKey{}, fmt.Errorf("decode transfer-hook config: %w", err)
		}
		return &hook.Config, hook.TransferHookProgram, nil
	}
	var config dbc.PoolConfig
	if err := bin.NewBorshDecoder(data).Decode(&config); err != nil {
		return nil, solana.PublicKey{}, fmt.Errorf("decode pool config: %w", err)
	}
	return &config, solana.PublicKey{}, nil
}

// DeserializePool validates a standard or transfer-hook pool and returns its state.
func DeserializePool(data []byte) (*common.Pool, error) {
	if bytes.HasPrefix(data, dbc.TransferHookPoolDiscriminator) {
		var hook dbc.TransferHookPool
		if err := bin.NewBorshDecoder(data).Decode(&hook); err != nil {
			return nil, fmt.Errorf("decode transfer-hook pool: %w", err)
		}
		return &hook.PoolState, nil
	}
	var pool dbc.VirtualPool
	if err := bin.NewBorshDecoder(data).Decode(&pool); err != nil {
		return nil, fmt.Errorf("decode virtual pool: %w", err)
	}
	return &pool.PoolState, nil
}
