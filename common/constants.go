package common

const (
	// DbcProgramID is the Dynamic Bonding Curve program address.
	DbcProgramID = "dbcij3LWUppWqq96dh6gJWwBifmcGfLSB5D4DuSMaqN"
	// DammV1ProgramID is the DAMM v1 program address.
	DammV1ProgramID = "Eo7WjKq67rjJQSZxS6z3YkapzY3eMj6Xy8X5EQVn5UaB"
	// DammV2ProgramID is the DAMM v2 program address.
	DammV2ProgramID = "cpamdpZCGKUy5JxQXB4dcpGPiikHawvSWAd6mEn1sGG"

	// MetadataProgram is the Metaplex Token Metadata program address.
	MetadataProgram = "metaqbxxUerdq28cj1RbAWkYQm3ybzjb6a8bt518x1s"
	// TokenProgram is the classic SPL Token program address.
	TokenProgram = "TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA"
	// Token2022Program is the Token-2022 program address.
	Token2022Program = "TokenzQdBNbLqP5VEhdkAS6EPFLC1PHnBqCXEpPxuEb"

	// NativeMint is the wrapped SOL mint.
	NativeMint = "So11111111111111111111111111111111111111112"

	// Resolution is the number of fractional bits in a Q64.64 price.
	Resolution = 64

	// MaxCurvePoint limits new configs. Stored curves retain 20 slots for legacy pools.
	MaxCurvePoint = 16

	// FeeDenominator is the scale for DBC swap fee numerators.
	FeeDenominator = 1_000_000_000
	// MaxFeeNumerator caps the combined base and dynamic fee at 99%.
	MaxFeeNumerator = 990_000_000
	// ProtocolFeePercent is the protocol share of the total swap fee.
	ProtocolFeePercent = 20
	// HostFeePercent is the referral share of the protocol fee.
	HostFeePercent = 20
)
