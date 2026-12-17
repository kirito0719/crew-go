//go:build integration

package tutorial_test

import "testing"

func TestAdv_02_SequentialAgent(t *testing.T) {
	provider := requireAPIKey(t)
	if err := runCodeReview(ctx300s(t), newLLM(provider), newLLM(provider), newLLM(provider)); err != nil {
		t.Fatal(err)
	}
}
