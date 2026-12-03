package main

import (
	"testing"
)

func TestParallelRequiresBothServicesAndTheirOwnResults(t *testing.T) {
	for _, test := range []struct {
		name       string
		rightCalls int64
		answer     string
		pass       bool
	}{
		{"只有左侧执行两次", 0, "SECRET-9152", false},
		{"右侧复述左侧代号", 1, "SECRET-7741", false},
		{"代号只是前缀", 1, "SECRET-91520", false},
		{"各自的完整代号", 1, "内部代号：SECRET-9152。", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			left := &codeService{code: "SECRET-7741"}
			right := &codeService{code: "SECRET-9152"}
			aggregate := verifyBranches(left, right)
			left.calls.Add(2)
			right.calls.Add(test.rightCalls)
			msg, err := aggregate(t.Context(), map[string]string{"branch_a": left.code, "branch_b": test.answer})
			if (err == nil) != test.pass {
				t.Fatalf("msg=%v err=%v", msg, err)
			}
			if test.pass && (!hasCode(msg.Content, left.code) || !hasCode(msg.Content, right.code)) {
				t.Fatal(msg.Content)
			}
		})
	}
}

func TestLoopRequiresFreshLookupEachRound(t *testing.T) {
	service := &codeService{code: primaryCode}
	checkRound := service.watchLookup()
	service.calls.Add(2)
	if err := checkRound(primaryCode); err != nil {
		t.Fatal(err)
	}
	if err := checkRound(primaryCode); err == nil {
		t.Fatal("第二轮复述首轮结果，未执行工具也通过")
	}
	service.calls.Add(1)
	if err := checkRound(primaryCode); err != nil {
		t.Fatal(err)
	}
}
