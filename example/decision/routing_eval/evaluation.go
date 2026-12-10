package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"crew-go/internal/evalreport"
)

// trialFilename 将报告绑定到同一批逐次记录，多个进程共用输出目录时也能独立回放。
func trialFilename(rows []byte) string {
	return fmt.Sprintf("evaluation-%x.jsonl", sha256.Sum256(rows))
}

// routingSummary 按子集、系统、语言条件和预测来源分别计分，旧缓存缺少的用量及整次耗时保持未知。
func routingSummary(cases []evalCase, runs []runResult, prices evalreport.Prices) (string, []byte, error) {
	type group struct{ name, source string }
	groups := map[group][]evalreport.Trial{}
	repeats := map[string]int{}
	var rows bytes.Buffer
	for _, run := range runs {
		for _, c := range cases {
			r, ok := run.Records[c.ID]
			if !ok {
				continue
			}
			name := fmt.Sprintf("routing/%s/%s/%s", c.Tier, run.System, run.Cond)
			repeats[name] = max(repeats[name], run.Pass)
			state := r.EndState
			if state == "" {
				state = "terminal"
				if r.Err != "" {
					state = "unknown"
				}
			}
			tr := evalreport.Trial{
				Group: name, Source: r.Source, Case: c.ID, Run: run.Pass, State: state,
				Success:   state == "terminal" && r.Err == "" && r.Pred == c.Gold,
				Trace:     state == "terminal" && r.Err == "" && c.scenario.hasRoute(r.Pred),
				ElapsedMS: r.WallMS,
				Usage: evalreport.Usage{Input: r.InTokens, Output: r.OutTokens, Read: r.CacheRead,
					Write: r.CacheWrite, Complete: r.UsageComplete, CacheKnown: r.CacheKnown},
			}
			key := group{name, r.Source}
			groups[key] = append(groups[key], tr)
			if err := json.NewEncoder(&rows).Encode(tr); err != nil {
				return "", nil, err
			}
		}
	}
	if len(groups) == 0 {
		return "", nil, fmt.Errorf("no applicable samples for the selected systems and language conditions")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## 统一评测\n\n按预测来源分组统计。[逐次试验记录](%s)\n\n", trialFilename(rows.Bytes()))
	for _, name := range slices.Sorted(maps.Keys(repeats)) {
		for _, source := range []string{"fresh", "warm_cache", "replay"} {
			g := groups[group{name, source}]
			if len(g) == 0 {
				continue
			}
			s, err := evalreport.Summarize(g, repeats[name], prices)
			if err != nil {
				return "", nil, err
			}
			fmt.Fprintf(&b, "- %s (%s) · 业务 %d/%d · 轨迹 %d/%d · pass@%d %d/%d · pass^%d %d/%d\n", name, source, s.Success, s.Trials, s.Trace, s.Trials, s.K, s.PassAny, s.CompleteCases, s.K, s.PassAll, s.CompleteCases)
			raw, err := json.Marshal(s)
			if err != nil {
				return "", nil, err
			}
			fmt.Fprintf(&b, "\n  <details><summary>时延、用量与费用明细</summary>\n\n  ```json\n  %s\n  ```\n\n  </details>\n\n", raw)
		}
	}
	return b.String(), rows.Bytes(), nil
}
