# Wallet review for launchpads

## Before approval

Show the cluster, pool, both mints, trader, fee payer, recipients and all
required signers. Display human amounts alongside token decimals. For a buy,
a review might read “Spend 0.01 Devnet SOL. Expected receipt 0.009897060
DEMO. Minimum receipt 0.009798089 DEMO.” This uses the README snapshot
and nine DEMO decimals. Refresh the values for every new approval.

- For exact output, show the desired receipt and maximum spend. For a partial fill, show the budget and estimated spend separately.
- Show trading, protocol, referral and token transfer fees with their mints. The referral share already comes out of the protocol share.
- List network fees, rent deposits and possible refunds separately. Explain whether SOL will be wrapped temporarily or paid from existing WSOL.
- Show the observation slot, when the app fetched it and whether a fee boundary is near. A quote does not reserve a price. Explain which limits the wallet will sign.

## Migration labels

| Label | Evidence |
| --- | --- |
| Active | The pool has activated and the curve can trade. |
| Threshold reached | DBC trading has stopped. Progress alone says nothing about a destination. |
| Awaiting migration | No successful destination transaction has been confirmed yet. |
| Migrated | A confirmed migration created the expected destination pool. |
| Locks verified | The application independently inspected the actual positions, owners and lock conditions. |

## Describe what can change

Show the publisher of a third-party pool and distinguish their claims from
account observations. Identify any mint, freeze and metadata update authorities.
Explain who receives leftover tokens and who can claim fees after a creator
transfer. Disclose transfer fees and hook programs. Label estimated analytics
and stale or missing data. For an uncertain submission show “Confirmation
pending” with the signature and a [status check](troubleshooting.md).
