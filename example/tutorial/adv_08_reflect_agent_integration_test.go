//go:build integration

package tutorial_test

import "testing"

func TestAdv_08_ReflectAgent(t *testing.T) {
	provider := requireAPIKey(t)
	if err := runProposal(ctx300s(t), newLLM(provider), newLLM(provider), newLLM(provider)); err != nil {
		t.Fatal(err)
	}
}
