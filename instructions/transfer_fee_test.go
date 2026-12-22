package instructions

import (
	"errors"
	"testing"
)

// TestTransferFeeRounding checks minimum gross amounts, fee caps and overflow.
func TestTransferFeeRounding(t *testing.T) {
	for _, fee := range []TransferFee{{137, 123}, {10_000, 100}, {100, 0}, {1, ^uint64(0)}} {
		for _, want := range []uint64{1, 2, 99, 100, 101, 10001, 1_000_000} {
			gross, err := fee.gross(want)
			if err != nil || fee.net(gross) != want || fee.net(gross-1) >= want {
				t.Fatalf("fee %+v: gross %d for %d, %v", fee, gross, want, err)
			}
		}
	}
	fee := TransferFee{BasisPoints: 1, MaximumFee: 1}
	if _, err := fee.gross(^uint64(0)); !errors.Is(err, ErrMathOverflow) {
		t.Fatal("accepted overflowing gross transfer")
	}
}
