package jsonnum_test

import (
	"crew-go/internal/jsonnum"
	"encoding/json"
	"strconv"
	"testing"
)

func TestInteger(t *testing.T) {
	for _, c := range []struct {
		raw            string
		integral, fits bool
		want           int64
	}{
		{"-0.0e-9999999999999999999999", true, true, 0},
		{"12.00", true, true, 12},
		{"1.25e2", true, true, 125},
		{"-300E-2", true, true, -3},
		{"0.000125e6", true, true, 125},
		{"9007199254740993", true, strconv.IntSize == 64, 9007199254740993},
		{"9007199254740992.01", false, false, 0},
		{"-9223372036854775808.0", true, strconv.IntSize == 64, -9223372036854775808},
		{"9223372036854775808", true, false, 0},
		{"1e9999999999999999999999", true, false, 0},
		{"1e-9999999999999999999999", false, false, 0},
	} {
		n := json.Number(c.raw)
		v, ok := jsonnum.Int(n)
		if jsonnum.IsInteger(n) != c.integral || ok != c.fits || ok && int64(v) != c.want {
			t.Errorf("%s: integral=%t int=%d ok=%v", c.raw, jsonnum.IsInteger(n), v, ok)
		}
	}
}
