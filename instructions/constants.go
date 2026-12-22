package instructions

// Values the DBC program stores in its config accounts. The IDL types them as plain integers.
const (
	tokenProgram2022 = 1 // token_type and quote_token_flag, zero for SPL Token

	activationByTimestamp = 1 // activation_type, zero for slots

	feeSchedulerLinear      = 0 // base_fee_mode
	feeSchedulerExponential = 1
	feeRateLimiter          = 2

	collectQuoteToken  = 0 // collect_fee_mode
	collectOutputToken = 1
	collectCompounding = 2 // migrated pools only

	migrateToDammV1 = 0 // migration_option
	migrateToDammV2 = 1
)
