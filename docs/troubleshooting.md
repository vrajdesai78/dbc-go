# Troubleshooting

## Unknown transaction outcome

Save the signature, cluster, blockhash and last valid block height when sending.
If confirmation times out, query the signature on the same cluster. For Devnet
you can use the Solana CLI with the public signature printed by the example.

```bash
solana confirm --url devnet "$SIGNATURE"
```

Replace `$SIGNATURE` with the printed signature or set it in your shell first.
A missing status can mean the RPC is lagging. Check transaction history and
the expected account changes. If the signature succeeded, continue from the
confirmed state. If it failed, inspect the program logs. If the blockhash
expired, rule out a landed transaction before rebuilding with fresh state,
limits and signatures. A second run of the launch example creates another pool.

## Common failures

For Go errors use `errors.Is(err, instructions.ErrPoolNotActive)` and the
other exported errors below. For a failed on-chain transaction, inspect the
program logs as well.

| Symptom | Likely cause | Next action |
| --- | --- | --- |
| HTTP 429 or read timeout | Endpoint quota or slow RPC | Back off and retry the read. For writes, check the signature first. |
| New pool or mint missing | Cluster mismatch or confirmation lag | Confirm creation on the same endpoint and commitment before reading. |
| Wrong owner, discriminator or truncated account | Wrong address or stale layout | Check the program ID and use the pool address. Verify the IDL revision before decoding. |
| `ErrPoolConfigMismatch` | Addresses or mint settings conflict | Fetch a fresh snapshot for this pool and remove stale overrides. |
| `ErrPoolNotActive` | Chain slot or time precedes activation | Wait for the configured clock to reach activation and quote again. |
| `ErrPoolCompleted` | Threshold reached or pool migrated | Stop DBC quoting. Confirm the destination before offering another venue. |
| `ErrInsufficientLiquidity` or `ErrExceededInputAmount` | Amount exceeds available range or input budget | Reduce the amount or request a partial fill when the user allows it. |
| Slippage rejection | Price, fee period or transfer-fee epoch changed | Refresh pool, config, clock and fees together. Ask the user to review changed limits. |
| `InvalidCurve` or `InvalidTokenSupply` | Invalid points, supply or migration rules | Check ascending prices, 1–16 points, allocation and transfer-fee restrictions. |
| `ErrUnsupported` or hook account error | Incompatible extension or missing account group | Inspect the mint program and extensions. Supply supported hook accounts in order. Stop if unsupported. |
| `ErrInvalidParams` or `ErrMathOverflow` | Wrong fields, units or bounds | Check the mode, raw amounts, fee cap and basis points. Never substitute a floating-point estimate. |
| Insufficient SOL or WSOL | Rent, fees or maximum input missing | Include rent and network fees in the SOL budget. For existing WSOL verify its token balance. |
| No pools listed | Wrong config or RPC restrictions | Check the config address and whether the RPC supports getProgramAccounts. Distinguish an RPC error from an empty list. |
| Validator suite skipped | Plain go test without fixtures | Run the [localnet script](testing.md) and check the required ports. |
