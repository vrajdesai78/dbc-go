// Package helpers derives DBC and DAMM addresses and decodes DBC accounts.
// Derive functions panic if no address exists. The Find variants return an error.
package helpers

import (
	"bytes"
	"fmt"

	"github.com/MeteoraAg/dbc-go/common"
	"github.com/gagliardetto/solana-go"
)

// DeriveDbcPoolPDA returns the DBC pool address for this mint pair and config.
func DeriveDbcPoolPDA(quoteMint, baseMint, config solana.PublicKey) solana.PublicKey {
	pool, err := FindDbcPoolPDA(quoteMint, baseMint, config)
	if err != nil {
		panic(err)
	}
	return pool
}

// FindDbcPoolPDA derives the pool using the Rust program's max_key/min_key
// seed order. The IDL does not encode these computed seeds.
func FindDbcPoolPDA(quoteMint, baseMint, config solana.PublicKey) (solana.PublicKey, error) {
	var mintA, mintB solana.PublicKey
	if bytes.Compare(quoteMint.Bytes(), baseMint.Bytes()) > 0 {
		mintA = quoteMint
		mintB = baseMint
	} else {
		mintA = baseMint
		mintB = quoteMint
	}
	seeds := [][]byte{
		[]byte("pool"),
		config.Bytes(),
		mintA.Bytes(),
		mintB.Bytes(),
	}
	pda, _, err := solana.FindProgramAddress(seeds, solana.MustPublicKeyFromBase58(common.DbcProgramID))
	return pda, err
}

// DeriveDammV1PoolPDA derives the DAMM v1 pool for a fee config and mint pair.
func DeriveDammV1PoolPDA(config, tokenAMint, tokenBMint solana.PublicKey) solana.PublicKey {
	// Get the first and second keys based on byte comparison
	var firstKey, secondKey solana.PublicKey
	if bytes.Compare(tokenAMint.Bytes(), tokenBMint.Bytes()) > 0 {
		firstKey = tokenAMint
		secondKey = tokenBMint
	} else {
		firstKey = tokenBMint
		secondKey = tokenAMint
	}

	seeds := [][]byte{
		firstKey.Bytes(),
		secondKey.Bytes(),
		config.Bytes(),
	}
	pda, _, err := solana.FindProgramAddress(seeds, solana.MustPublicKeyFromBase58(common.DammV1ProgramID))
	if err != nil {
		panic(fmt.Errorf("find DAMM V1 pool PDA: %w", err))
	}
	return pda
}

// DeriveDammV2PoolPDA derives the DAMM v2 pool for a fee config and mint pair.
// Use FindDammV2PoolPDA to handle derivation errors without a panic.
func DeriveDammV2PoolPDA(config, tokenAMint, tokenBMint solana.PublicKey) solana.PublicKey {
	pda, err := FindDammV2PoolPDA(config, tokenAMint, tokenBMint)
	if err != nil {
		panic(err)
	}
	return pda
}

// FindDammV2PoolPDA derives the destination pool for a migration.
func FindDammV2PoolPDA(config, tokenAMint, tokenBMint solana.PublicKey) (solana.PublicKey, error) {
	// Get the first and second keys based on byte comparison
	var firstKey, secondKey solana.PublicKey
	if bytes.Compare(tokenAMint.Bytes(), tokenBMint.Bytes()) > 0 {
		firstKey = tokenAMint
		secondKey = tokenBMint
	} else {
		firstKey = tokenBMint
		secondKey = tokenAMint
	}

	seeds := [][]byte{
		[]byte("pool"),
		config.Bytes(),
		firstKey.Bytes(),
		secondKey.Bytes(),
	}
	pda, _, err := solana.FindProgramAddress(seeds, solana.MustPublicKeyFromBase58(common.DammV2ProgramID))
	return pda, err
}

// DeriveTokenVaultPDA returns the DBC vault for a pool and one of its mints.
func DeriveTokenVaultPDA(pool, mint solana.PublicKey) solana.PublicKey {
	seed := [][]byte{
		[]byte("token_vault"),
		mint.Bytes(),
		pool.Bytes(),
	}
	pda, _, err := solana.FindProgramAddress(seed, solana.MustPublicKeyFromBase58(common.DbcProgramID))
	if err != nil {
		panic(fmt.Errorf("find vault PDA: %w", err))
	}
	return pda
}

// DeriveEventAuthorityPDA returns the authority DBC uses to emit events through CPI.
func DeriveEventAuthorityPDA() solana.PublicKey {
	seeds := [][]byte{[]byte("__event_authority")}
	address, _, err := solana.FindProgramAddress(seeds, solana.MustPublicKeyFromBase58(common.DbcProgramID))
	if err != nil {
		panic(err)
	}
	return address
}

// DerivePoolAuthorityPDA returns the shared authority for DBC pool vaults.
func DerivePoolAuthorityPDA() solana.PublicKey {
	seeds := [][]byte{[]byte("pool_authority")}
	address, _, err := solana.FindProgramAddress(seeds, solana.MustPublicKeyFromBase58(common.DbcProgramID))
	if err != nil {
		panic(err)
	}
	return address
}

// DeriveMintMetadataPDA returns the Metaplex metadata account for mint.
func DeriveMintMetadataPDA(mint solana.PublicKey) solana.PublicKey {
	seeds := [][]byte{
		[]byte("metadata"),
		solana.MustPublicKeyFromBase58(common.MetadataProgram).Bytes(),
		mint.Bytes(),
	}
	pda, _, err := solana.FindProgramAddress(seeds, solana.MustPublicKeyFromBase58(common.MetadataProgram))
	if err != nil {
		panic(fmt.Errorf("find mint metadata PDA: %w", err))
	}
	return pda
}

// DeriveDammV1MigrationMetadataPda returns the DAMM v1 migration record for a DBC pool.
func DeriveDammV1MigrationMetadataPda(pool solana.PublicKey) solana.PublicKey {
	seeds := [][]byte{
		[]byte("meteora"),
		pool.Bytes(),
	}
	pda, _, err := solana.FindProgramAddress(seeds, solana.MustPublicKeyFromBase58(common.DbcProgramID))
	if err != nil {
		panic(fmt.Errorf("find DAMM V1 migration metadata PDA: %w", err))
	}
	return pda
}
