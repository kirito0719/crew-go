//go:build integration

package tutorial_test

import "testing"

func TestAdv_01_BasicAgent(t *testing.T) {
	if err := runRefund(ctx60s(t), t, newLLM(requireAPIKey(t))); err != nil {
		t.Fatal(err)
	}
}
