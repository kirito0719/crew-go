// eval_summary 从单次实验的逐条 JSONL 离线重算指标，保留采集时的预测来源。
package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"slices"
	"strings"

	"crew-go/internal/evalreport"
)

// archivedRow 从实验原始记录导入可核实的用量和账单，旧记录可能缺少缓存拆分。
type archivedRow struct {
	Stages       json.RawMessage `json:"stages"`
	Reads        *int            `json:"read_requests"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	Case         string          `json:"case"`
	Mode         string          `json:"mode"`
	Outcome      string          `json:"outcome"`
	Input        *int            `json:"input_tokens"`
	Output       *int            `json:"output_tokens"`
	Unknown      *int            `json:"calls_without_usage"`
	Elapsed      *float64        `json:"elapsed_ms"`
	Billed       *float64        `json:"billed_cost"`
	CacheRead    *int            `json:"cache_read_tokens"`
	CacheWrite   *int            `json:"cache_write_tokens"`
	MissingSplit bool            `json:"missing_cache_split"`
}

func decode(row json.RawMessage, format string, counts map[[2]string]int) (evalreport.Trial, error) {
	var r evalreport.Trial
	if format == "trial" {
		var env struct {
			Evaluation json.RawMessage `json:"evaluation"`
		}
		if err := json.Unmarshal(row, &env); err != nil {
			return r, err
		}
		if env.Evaluation != nil {
			row = env.Evaluation
		}
		// 零值的状态、来源、轮次都在汇总时拒绝。必需的布尔、计数字段漏写不能当成失败或零。
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(row, &fields); err != nil {
			return r, err
		}
		if err := requiredFields(fields, "group", "source", "case", "run", "state", "business_success", "trace_passed", "human_questions", "pending_questions", "usage"); err != nil {
			return r, err
		}
		var usage map[string]json.RawMessage
		if err := json.Unmarshal(fields["usage"], &usage); err != nil {
			return r, err
		}
		if err := requiredFields(usage, "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "complete", "cache_known"); err != nil {
			return r, err
		}
		if err := json.Unmarshal(row, &r); err != nil {
			return r, err
		}
		return r, nil
	}
	if format != "memory" && format != "retrieval" {
		return r, fmt.Errorf("unknown archive format %q", format)
	}
	var a archivedRow
	if err := json.Unmarshal(row, &a); err != nil {
		return r, err
	}
	if format == "memory" && len(a.Stages) == 0 || format == "retrieval" && a.Reads == nil {
		return r, errors.New("record does not match archive format")
	}
	if a.Mode == "" || a.Case == "" || a.Model == "" || a.Provider == "" || a.Input == nil || a.Output == nil || a.Unknown == nil || *a.Unknown < 0 {
		return r, errors.New("incomplete archived experiment row")
	}
	r.Group = fmt.Sprintf("%s/%s/%s/%s", format, a.Provider, a.Model, a.Mode)
	r.Source = "archived"
	r.Case = a.Case
	key := [2]string{r.Group, r.Case}
	counts[key]++
	r.Run = counts[key]
	r.ElapsedMS = a.Elapsed
	r.Billed = a.Billed
	r.State = "terminal"
	switch a.Outcome {
	case "passed":
		r.Success = true
		r.Trace = true
	case "failed", "provider_error":
	case "timeout", "cancelled":
		r.State = "censored"
	default:
		return r, fmt.Errorf("unknown outcome %q", a.Outcome)
	}
	r.Usage = evalreport.Usage{Input: *a.Input, Output: *a.Output, Complete: *a.Unknown == 0}
	if a.CacheRead != nil {
		r.Usage.Read = *a.CacheRead
	}
	if a.CacheWrite != nil {
		r.Usage.Write = *a.CacheWrite
	}
	r.Usage.CacheKnown = r.Usage.Complete && !a.MissingSplit && a.CacheRead != nil && a.CacheWrite != nil &&
		evalreport.HasCacheSplit(r.Usage.Input, r.Usage.Read, r.Usage.Write)
	return r, nil
}

func requiredFields(fields map[string]json.RawMessage, keys ...string) error {
	for _, key := range keys {
		if v := fields[key]; len(v) == 0 || string(v) == "null" {
			return fmt.Errorf("missing trial field %q", key)
		}
	}
	return nil
}

// report 先校验全部组才输出，重复采集导致的轮次冲突不能产生部分报告。
func report(input io.Reader, output io.Writer, format string, k int, prices evalreport.Prices) error {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 65536), 64<<20)
	type group struct{ name, source string }
	groups := map[group][]evalreport.Trial{}
	counts := map[[2]string]int{}
	for line := 1; scanner.Scan(); line++ {
		r, err := decode(scanner.Bytes(), format, counts)
		if err != nil {
			return fmt.Errorf("line %d: %w", line, err)
		}
		key := group{r.Group, r.Source}
		groups[key] = append(groups[key], r)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if len(groups) == 0 {
		return errors.New("empty input")
	}
	keys := slices.Collect(maps.Keys(groups))
	slices.SortFunc(keys, func(a, b group) int {
		return cmp.Or(strings.Compare(a.name, b.name), strings.Compare(a.source, b.source))
	})
	var summaries []evalreport.Summary
	for _, key := range keys {
		s, err := evalreport.Summarize(groups[key], k, prices)
		if err != nil {
			return err
		}
		summaries = append(summaries, s)
	}
	return json.NewEncoder(output).Encode(struct {
		Mode   string               `json:"report_mode"`
		Groups []evalreport.Summary `json:"groups"`
	}{"offline_replay", summaries})
}

func main() {
	input := flag.String("input", "", "单场实验的逐次 JSONL，默认读取标准输入")
	format := flag.String("format", "trial", "trial、retrieval 或 memory（后两种按原文件行序导入旧数据）")
	k := flag.Int("k", 1, "每条样本计划运行的次数")
	prices := evalreport.PriceFlags(flag.CommandLine)
	flag.Parse()
	if err := prices.Validate(); err != nil {
		log.Fatal(err)
	}
	r := os.Stdin
	if *input != "" {
		f, err := os.Open(*input)
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		r = f
	}
	if err := report(r, os.Stdout, *format, *k, *prices); err != nil {
		log.Fatal(err)
	}
}
