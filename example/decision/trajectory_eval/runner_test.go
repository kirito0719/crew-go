package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestTrajectoryFixtures(t *testing.T) {
	cases, err := loadFixtures(strings.NewReader(examples))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if _, err := runFixture(ctx, c, mockModel{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTrajectoryChecksObservedArguments(t *testing.T) {
	cases, err := loadFixtures(strings.NewReader(examples))
	if err != nil {
		t.Fatal(err)
	}
	c := cases[0]
	c.Expect.Calls[0].Args["key"] = "wrong"
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got, err := runFixture(ctx, c, mockModel{})
	if err == nil || !strings.Contains(err.Error(), "tool calls") || len(got.Calls) != 1 || got.Calls[0].Args["key"] != "oak" {
		t.Fatalf("a bad expectation must fail against the actual tool body: %+v, %v", got, err)
	}
}

func TestTrajectoryMatchesNoArgumentCalls(t *testing.T) {
	for _, tc := range []struct {
		name               string
		expected, observed map[string]any
		match              bool
	}{
		{"省略预期参数", nil, map[string]any{}, true},
		{"省略实测参数", map[string]any{}, nil, true},
		{"实测带参数", nil, map[string]any{"key": "oak"}, false},
		{"字段缺失", map[string]any{"key": nil}, map[string]any{}, false},
		{"嵌套字段类型不同", map[string]any{"key": nil}, map[string]any{"key": map[string]any{}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := expectations{Calls: []invocation{{Name: "clock", Args: tc.expected}}}
			got := observations{Calls: []invocation{{Name: "clock", Args: tc.observed}}}
			if err := compare(want, got); (err == nil) != tc.match {
				t.Errorf("compare() = %v, want match = %t", err, tc.match)
			}
		})
	}
}
