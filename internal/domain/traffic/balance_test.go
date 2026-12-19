package traffic

import (
	"math"
	"testing"
)

func TestRemainingInvariants(t *testing.T) {
	for _, c := range []struct{ paid, used, want int64 }{{10, 3, 7}, {10, 10, 0}, {10, 11, 0}, {0, 0, 0}, {math.MaxInt64, 0, math.MaxInt64}, {math.MaxInt64, math.MaxInt64, 0}} {
		got, err := Remaining(c.paid, c.used)
		if err != nil || got != c.want {
			t.Fatal(c, got, err)
		}
	}
	for _, v := range [][2]int64{{-1, 0}, {0, -1}, {math.MinInt64, math.MaxInt64}} {
		if _, err := Remaining(v[0], v[1]); err != ErrInvalidCounter {
			t.Fatal("invalid counter accepted")
		}
	}
}
