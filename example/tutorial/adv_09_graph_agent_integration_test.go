//go:build integration

package tutorial_test

import "testing"

func TestAdv_09_GraphAgent(t *testing.T) {
	if err := runGraphQuestion(t, newLLM(requireAPIKey(t))); err != nil {
		t.Fatal(err)
	}
}
