//go:build integration

package tutorial_test

import "testing"

func TestAdv_10_Hooks(t *testing.T) {
	if err := runDiagnostics(ctx300s(t), t, newLLM(requireAPIKey(t))); err != nil {
		t.Fatal(err)
	}
}
