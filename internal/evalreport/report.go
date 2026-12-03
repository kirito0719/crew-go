// Package evalreport 按样本和轮次汇总同一实验组的业务终态、时延和成本。
package evalreport

import (
	"fmt"
	"math"
	"slices"
)

// Trial 是一次独立试验。来源、模型、数据快照和配置不同的试验分别汇总。
type Trial struct {
	Group         string   `json:"group"`
	Source        string   `json:"source"`
	Case          string   `json:"case"`
	Run           int      `json:"run"`
	State         string   `json:"state"` // terminal、pending、censored；旧记录无法判断时用 unknown。
	Success       bool     `json:"business_success"`
	Trace         bool     `json:"trace_passed"`
	ExpectPending bool     `json:"expect_pending,omitempty"`
	Questions     int      `json:"human_questions"`
	Pending       int      `json:"pending_questions"`
	WaitMS        *float64 `json:"human_wait_ms,omitempty"` // 单次试验内各批次等待之和，含截至观测结束的等待。
	ElapsedMS     *float64 `json:"elapsed_ms,omitempty"`
	Usage         Usage    `json:"usage"`
	Billed        *float64 `json:"billed_cost,omitempty"` // 可归属本次试验的实际账单，与组内报价使用同一币种。
}

// Usage 保留已报告的用量。Complete 表示包含所有调用，CacheKnown 表示可按提示缓存分档计价。
type Usage struct {
	Input      int  `json:"input_tokens"`
	Output     int  `json:"output_tokens"`
	Read       int  `json:"cache_read_tokens"`
	Write      int  `json:"cache_write_tokens"`
	Complete   bool `json:"complete"`
	CacheKnown bool `json:"cache_known"`
}

// HasCacheSplit 判断归一化回执是否足以给正输入量按缓存档计价。
// 适配器把缺少明细和显式零命中都映射到零；这种回执只有在输入各档同价时才可完整估算。
func HasCacheSplit(input, read, write int) bool { return input == 0 || read > 0 || write > 0 }

// Prices 是同一币种每百万 token 报价。负值表示该档报价未知，显式零价允许免费档。
type Prices struct {
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
	Read   float64 `json:"cache_read"`
	Write  float64 `json:"cache_write"`
}

// Unpriced 用于未提供报价的试验。
func Unpriced() Prices { return Prices{-1, -1, -1, -1} }

// Estimate 仅对完整用量和适用的报价给出本地估算。
func (p Prices) Estimate(u Usage) *float64 {
	total, ok := p.subtotal(u)
	if !ok {
		return nil
	}
	return &total
}

// subtotal 同时保留部分回执中可按价目换算的金额和整条试验的计价覆盖情况。
func (p Prices) subtotal(u Usage) (float64, bool) {
	complete := u.Complete
	ordinary := u.Input - u.Read - u.Write
	if ordinary > 0 && !u.CacheKnown && !(p.Input == p.Read && p.Read == p.Write) {
		ordinary = 0
		complete = false
	}
	var total float64
	for _, tier := range []struct {
		n     int
		price float64
	}{{ordinary, p.Input}, {u.Output, p.Output}, {u.Read, p.Read}, {u.Write, p.Write}} {
		if tier.n == 0 {
			continue
		}
		if tier.price < 0 {
			complete = false
			continue
		}
		total += float64(tier.n) * tier.price / 1e6
	}
	return total, complete
}

// Distribution 使用最近秩 P95，同时报告实际有测量的试验数。
type Distribution struct {
	N   int      `json:"n"`
	P95 *float64 `json:"p95_ms"`
}

func distribution(values []float64) Distribution {
	if len(values) == 0 {
		return Distribution{}
	}
	slices.Sort(values)
	return Distribution{len(values), &values[len(values)-len(values)/20-1]}
}

// Cost 仅在组内所有试验费用已知且有业务成功时给出每成功一次的成本。
type Cost struct {
	KnownTrials   int      `json:"known_trials"`
	KnownSubtotal float64  `json:"known_subtotal"`
	PerSuccess    *float64 `json:"per_business_success"`
}

func (c *Cost) add(v *float64) {
	if v != nil {
		c.KnownTrials++
		c.KnownSubtotal += *v
	}
}

func (c *Cost) finish(n, success int) {
	if c.KnownTrials == n && success > 0 {
		v := c.KnownSubtotal / float64(success)
		c.PerSuccess = &v
	}
}

// Summary 所有试验级比率的分母为 Trials。两种 pass 指标的分母为 CompleteCases。
type Summary struct {
	Prices          Prices       `json:"prices_per_million"`
	PendingTrials   int          `json:"pending_trials"`
	CensoredTrials  int          `json:"censored_trials"`
	UnknownState    int          `json:"unknown_end_state_trials"`
	Group           string       `json:"group"`
	Source          string       `json:"source"`
	K               int          `json:"k"`
	Trials          int          `json:"trials"`
	Success         int          `json:"business_success"`
	Trace           int          `json:"trace_passed"`
	ExpectedPending int          `json:"expected_pending_passed"`
	CompleteCases   int          `json:"complete_cases"`
	IncompleteCases int          `json:"incomplete_cases"`
	PassAny         int          `json:"pass_at_k"`
	PassAll         int          `json:"pass_power_k"`
	Human           int          `json:"human_intervention_trials"`
	Terminal        int          `json:"terminal_by_cutoff"`
	Pending         int          `json:"pending_questions"`
	Observed        Distribution `json:"observed_ms"`
	Terminated      Distribution `json:"terminal_ms"`
	Censored        Distribution `json:"nonterminal_ms"`
	Wait            Distribution `json:"human_wait_ms"`
	Input           int          `json:"known_input_tokens"`
	Output          int          `json:"known_output_tokens"`
	Read            int          `json:"reported_cache_read_tokens"`
	Write           int          `json:"reported_cache_write_tokens"`
	UnknownUsage    int          `json:"incomplete_usage_trials"`
	UnknownCache    int          `json:"unknown_cache_split_trials"`
	Estimate        Cost         `json:"local_estimate"`
	TraceRate       float64      `json:"trace_pass_rate"`
	BusinessRate    float64      `json:"business_success_rate"`
	HumanRate       float64      `json:"human_intervention_rate"`
	TerminalRate    float64      `json:"terminal_rate"`
	AtKRate         *float64     `json:"pass_at_k_rate"`
	PowerKRate      *float64     `json:"pass_power_k_rate"`
	Bill            Cost         `json:"actual_bill"`
}

// Summarize 对齐同一样本的固定 k 次独立试验。缺轮保留在试验统计中，重复轮次直接报错。
func Summarize(rows []Trial, k int, prices Prices) (Summary, error) {
	if len(rows) == 0 || k < 1 {
		return Summary{}, fmt.Errorf("need trials and positive k")
	}
	if err := prices.Validate(); err != nil {
		return Summary{}, err
	}
	s := Summary{Prices: prices, Group: rows[0].Group, Source: rows[0].Source, K: k, Trials: len(rows)}
	type cohort struct {
		seen map[int]bool
		wins int
	}
	cases := map[string]*cohort{}
	var elapsed, terminal, censored, waits []float64
	for _, r := range rows {
		if r.Group == "" || r.Group != s.Group || r.Source == "" || r.Source != s.Source || r.Case == "" || r.Run < 1 || r.Run > k {
			return Summary{}, fmt.Errorf("invalid group, source, case or run for %q run %d", r.Case, r.Run)
		}
		if err := r.validate(); err != nil {
			return Summary{}, err
		}
		c := cases[r.Case]
		if c == nil {
			c = &cohort{seen: map[int]bool{}}
			cases[r.Case] = c
		}
		if c.seen[r.Run] {
			return Summary{}, fmt.Errorf("duplicate %q run %d", r.Case, r.Run)
		}
		c.seen[r.Run] = true
		if r.Success {
			c.wins++
			s.Success++
		}
		if r.Trace {
			s.Trace++
		}
		if r.ExpectPending && r.Trace && r.State == "pending" {
			s.ExpectedPending++
		}
		if r.State == "pending" {
			s.PendingTrials++
		}
		if r.State == "censored" {
			s.CensoredTrials++
		}
		if r.State == "unknown" {
			s.UnknownState++
		}
		if r.State == "terminal" {
			s.Terminal++
		}
		if r.Questions > 0 {
			s.Human++
			if r.WaitMS != nil {
				waits = append(waits, *r.WaitMS)
			}
		}
		s.Pending += r.Pending
		if r.ElapsedMS != nil {
			elapsed = append(elapsed, *r.ElapsedMS)
			if r.State == "terminal" {
				terminal = append(terminal, *r.ElapsedMS)
			} else if r.State != "unknown" {
				censored = append(censored, *r.ElapsedMS)
			}
		}
		s.Input += r.Usage.Input
		s.Output += r.Usage.Output
		s.Read += r.Usage.Read
		s.Write += r.Usage.Write
		if !r.Usage.Complete {
			s.UnknownUsage++
		}
		if !r.Usage.CacheKnown {
			s.UnknownCache++
		}
		total, complete := prices.subtotal(r.Usage)
		s.Estimate.KnownSubtotal += total
		if complete {
			s.Estimate.KnownTrials++
		}
		s.Bill.add(r.Billed)
	}
	for _, c := range cases {
		if len(c.seen) != k {
			s.IncompleteCases++
			continue
		}
		s.CompleteCases++
		if c.wins > 0 {
			s.PassAny++
		}
		if c.wins == k {
			s.PassAll++
		}
	}
	n := float64(s.Trials)
	s.TraceRate = float64(s.Trace) / n
	s.BusinessRate = float64(s.Success) / n
	s.HumanRate = float64(s.Human) / n
	s.TerminalRate = float64(s.Terminal) / n
	if s.CompleteCases > 0 {
		anyRate := float64(s.PassAny) / float64(s.CompleteCases)
		allRate := float64(s.PassAll) / float64(s.CompleteCases)
		s.AtKRate = &anyRate
		s.PowerKRate = &allRate
	}
	s.Observed = distribution(elapsed)
	s.Terminated = distribution(terminal)
	s.Censored = distribution(censored)
	s.Wait = distribution(waits)
	s.Estimate.finish(s.Trials, s.Success)
	s.Bill.finish(s.Trials, s.Success)
	return s, nil
}

func (r Trial) validate() error {
	switch r.State {
	case "terminal", "pending", "censored", "unknown":
	default:
		return fmt.Errorf("unknown state %q", r.State)
	}
	if r.Success && (r.State != "terminal" || r.ExpectPending) {
		return fmt.Errorf("invalid business success for %q", r.Case)
	}
	if r.Pending < 0 || r.Questions < r.Pending || (r.State == "pending") != (r.Pending > 0) {
		return fmt.Errorf("inconsistent outcome for %q run %d", r.Case, r.Run)
	}
	for _, v := range []*float64{r.ElapsedMS, r.WaitMS, r.Billed} {
		if v != nil && (*v < 0 || math.IsNaN(*v) || math.IsInf(*v, 0)) {
			return fmt.Errorf("invalid measurement for %q", r.Case)
		}
	}
	u := r.Usage
	if u.Input < 0 || u.Output < 0 || u.Read < 0 || u.Write < 0 || u.Read > u.Input || u.Write > u.Input-u.Read {
		return fmt.Errorf("invalid token breakdown for %q", r.Case)
	}
	return nil
}
