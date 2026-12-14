// routing_eval 用中文路由场景实测决策模型当 RoutingAgent 路由器的准确率、置信度与延迟，
// 以框架自带的 qwen classifier 路径为基线。决策模型有两家：TypeSafe 的 Jev 与阿里云百炼的
// decision-model-preview。
//
// 被测路径都跑真实的 RoutingAgent，分支是不调模型的桩：
//
//   - 决策模型（jev、bailian）：decision.NewRouteDecider 经 WithRouteDecider 挂上去，门槛 0 即
//     不因置信度升级，测的是决策模型自己的判断；置信度与概率从路由决策事件里取。
//   - qwen：WithRoutingClassifier + WithRouteTool + WithRoutingDescriptions，即业务
//     今天的默认做法。模型固定一个快照、温度 0，不走 fallback 链。
//
// 样本分三个子集，报告分别出：
//
//   - 标准集 cases.jsonl：单条消息，3 套场景各 7 个粗粒度分支，189 条，中英对照。
//   - 困难集 cases_hard.jsonl：单条消息，电商 20 个、运维 16 个细粒度意图（另各有一个
//     「其他」），叠加方言、黑话、双重否定等，180 条，中英对照。
//   - 真实会话集 cases_real.jsonl：用困难集的两套意图，输入按生产常见模板拼成
//     「会话信息 + 历史对话 + 用户最新消息」，含话题切换、语音转写、提示词注入与超
//     范围请求，89 条，只有中文。
//
// 语言条件：zh（中文原文 + 中文指令与描述）、zh-en（中文原文 + 英文指令与描述，
// 只对决策模型跑）、en（英文译文 + 英文指令与描述，真实会话集没有英文，自动跳过）、
// zh-default（中文原文 + 中文描述 + decision 包默认的英文问题描述，只对决策模型跑）。
//
// 跑（jev 需要 TYPESAFE_API_KEY；bailian 需要百炼的 API key——DASHSCOPE_API_KEY，没有就取
// QWEN_API_KEY——与 -bailian-workspace；qwen 需要 QWEN_API_KEY；全量十分钟左右）：
//
//	go run ./example/decision/routing_eval -repeat -review -qwen-ref qwen3.8-max-0902
//	go run ./example/decision/routing_eval -systems bailian,qwen,cascade-bailian -repeat -bailian-workspace llm-xxxx
//
// 通过 OnePaaS 评测百炼和 Qwen 时选择 -onepaas，设置 PAAS_API_KEY 和 PAAS_BASE_URL。
// 直连系统缺 key 时跳过。-replay 只使用匹配输入指纹的缓存。
//
// 每条预测按系统、条件、轮次、样本 ID 和输入指纹缓存在 -out 目录；报告打印到
// 标准输出，同时写入 -out 目录下的 report.md。
package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"crew-go/decision/bailian"
	"crew-go/decision/jev"
	"crew-go/example/envloader"
	"crew-go/example/internal/testllm"
	"crew-go/internal/evalreport"
	"crew-go/model/qwen"
)

// job 是一个「系统 × 条件 × 轮次」的执行单元。
type job struct {
	sys  system
	cond condition
	pass int
}

// systemName 在报告中标出级联的首档模型；既有输入指纹继续沿用原系统标识。
func (jb job) systemName() string {
	if cascade, ok := jb.sys.(*cascadeSystem); ok {
		return fmt.Sprintf("%s (首档 %s)", cascade.key(), cascade.decider.model)
	}
	return jb.sys.key()
}

func main() {
	envloader.Load()
	var (
		systemsFlag  = flag.String("systems", "jev,qwen", "要跑的系统，逗号分隔：jev、bailian、qwen、cascade（Jev 拿不准交给 qwen 的升级链）、cascade-bailian（百炼拿不准交给 qwen）")
		cascadeMin   = flag.Float64("cascade-threshold", 0.85, "升级链里决策模型那一档的门槛")
		thresholds   = flag.String("thresholds", "", "混合方案模拟的阈值，逗号分隔，留空取默认扫描点")
		replay       = flag.Bool("replay", false, "离线回放匹配输入指纹的完整预测缓存")
		condsFlag    = flag.String("conds", "zh,zh-en,en,zh-default", "要跑的语言条件，逗号分隔；qwen 不跑 zh-en 与 zh-default")
		setsFlag     = flag.String("set", "", "内嵌样本子集，逗号分隔：standard、hard、real（默认全选）")
		casePath     = flag.String("cases", "", "业务标注 JSONL 文件，配置后只评测该文件")
		scenarioPath = flag.String("scenarios", "", "外部样本的分支定义 JSON 文件，留空沿用内嵌定义")
		onepaas      = flag.Bool("onepaas", os.Getenv("CREW_TEST_PROVIDER") == "onepaas", "通过 OnePaaS 原网关评测百炼决策模型与 Qwen 分类器")
		qwenModel    = flag.String("qwen-model", "", "Qwen 基线模型，直连默认仓内首个快照，网关默认取 PAAS_MODEL")
		cascadeQwen  = flag.String("cascade-qwen-model", "", "升级链里 classifier 用的 qwen 模型，留空同 -qwen-model；基线快照额度用完时换一个，基线仍可用缓存")
		qwenRef      = flag.String("qwen-ref", "", "可选的 qwen 参考模型，只跑 zh，用作上限参照与标注复核")
		jevModel     = flag.String("jev-model", jev.Model, "Jev 模型名")
		jevBaseURL   = flag.String("jev-base-url", jev.BaseURL, "TypeSafe API 地址")
		blWorkspace  = flag.String("bailian-workspace", os.Getenv("BAILIAN_WORKSPACE_ID"), "百炼业务空间 ID，形如 llm-xxxx")
		blRegion     = flag.String("bailian-region", string(bailian.Beijing), "百炼地域：cn-beijing 或 ap-southeast-1")
		blModel      = flag.String("bailian-model", bailian.Model, "百炼决策模型名")
		concurrency  = flag.Int("concurrency", 4, "每个「系统 × 条件」的并发请求数")
		limit        = flag.Int("limit", 0, "只跑均匀抽取的 N 条样本，0 表示全部")
		runs         = flag.Int("runs", 0, "每个适用条件的独立轮数，正数时联机强制重新预测")
		prices       = evalreport.PriceFlags(flag.CommandLine)
		repeat       = flag.Bool("repeat", false, "zh 条件额外再跑一轮，测同一输入的判定一致性")
		rerun        = flag.Bool("rerun", false, "忽略缓存全部重跑")
		outDir       = flag.String("out", defaultOutDir(), "结果缓存与报告目录")
		review       = flag.Bool("review", false, "报告附上参考模型与标注不一致的样本，用于复核标注")
	)
	flag.Parse()

	if err := run(options{
		systems: splitList(*systemsFlag), conds: splitList(*condsFlag), sets: splitList(*setsFlag),
		casePath: *casePath, scenarioPath: *scenarioPath,
		onepaas: *onepaas, gatewayURL: os.Getenv("PAAS_BASE_URL"), qwenModel: *qwenModel, qwenRef: *qwenRef, jevModel: *jevModel, jevBaseURL: *jevBaseURL,
		bailianWorkspace: *blWorkspace, bailianRegion: *blRegion, bailianModel: *blModel,
		runs: *runs, prices: *prices, concurrency: *concurrency, limit: *limit, repeat: *repeat, rerun: *rerun, cascadeMin: *cascadeMin,
		cascadeQwenModel: *cascadeQwen,
		outDir:           *outDir, review: *review, replay: *replay, thresholds: *thresholds,
	}); err != nil {
		fmt.Fprintln(os.Stderr, "routing_eval:", err)
		os.Exit(1)
	}
}

type options struct {
	onepaas                                  bool
	gatewayURL                               string
	systems, conds, sets                     []string
	casePath, scenarioPath                   string
	qwenModel, qwenRef, jevModel, jevBaseURL string
	bailianWorkspace, bailianRegion          string
	bailianModel                             string
	runs, concurrency, limit                 int
	prices                                   evalreport.Prices
	cascadeMin                               float64
	cascadeQwenModel                         string
	repeat, rerun, review, replay            bool
	thresholds                               string
	outDir                                   string
}

func run(opt options) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	usesBailian := slices.ContainsFunc(opt.systems, func(name string) bool {
		return name == "qwen" || name == "bailian" || name == "cascade" || name == "cascade-bailian"
	})
	if opt.onepaas && usesBailian {
		opt.gatewayURL = strings.TrimRight(strings.TrimSpace(opt.gatewayURL), "/")
		u, err := url.Parse(opt.gatewayURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(opt.gatewayURL, "?#") || !strings.HasSuffix(u.EscapedPath(), "/v1") {
			return fmt.Errorf("OnePaaS requires an HTTPS PAAS_BASE_URL ending in /v1")
		}
		key := os.Getenv("PAAS_API_KEY")
		if !opt.replay && (strings.TrimSpace(key) == "" || strings.ContainsFunc(key, func(r rune) bool { return r < 0x20 || r == 0x7f })) {
			return fmt.Errorf("OnePaaS requires PAAS_API_KEY for live evaluation")
		}
		if opt.qwenModel == "" {
			opt.qwenModel = strings.TrimSpace(os.Getenv("PAAS_MODEL"))
			if opt.qwenModel == "" {
				opt.qwenModel = testllm.DefaultOnePaaSModel
			}
		}
	}
	if opt.qwenModel == "" {
		opt.qwenModel = qwen.TestModelCandidates[0]
	}
	if opt.runs < 0 || opt.runs > 0 && opt.repeat {
		return fmt.Errorf("-runs must be nonnegative and cannot be combined with -repeat")
	}
	if err := opt.prices.Validate(); err != nil {
		return err
	}
	if opt.replay && opt.rerun {
		return fmt.Errorf("-replay and -rerun are mutually exclusive")
	}
	if math.IsNaN(opt.cascadeMin) || opt.cascadeMin < 0 || opt.cascadeMin > 1 {
		return fmt.Errorf("-cascade-threshold must be a number in [0, 1]")
	}
	thresholds, err := scanThresholds(opt.thresholds)
	if err != nil {
		return err
	}
	if opt.casePath != "" && len(opt.sets) > 0 {
		return fmt.Errorf("-cases and -set are mutually exclusive")
	}
	cases, err := loadCases(opt.casePath, opt.scenarioPath)
	if err != nil {
		return err
	}
	if len(opt.sets) > 0 {
		cases, err = selectTiers(cases, opt.sets)
		if err != nil {
			return err
		}
	}
	cases = sample(cases, opt.limit)

	conds := make([]condition, 0, len(opt.conds))
	for _, name := range opt.conds {
		c, ok := conditionByName(name)
		if !ok {
			return fmt.Errorf("unknown condition %q", name)
		}
		conds = append(conds, c)
	}

	jobs, rl, err := planJobs(opt, conds)
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		return fmt.Errorf("nothing to run: check -systems and the API keys")
	}
	if err := os.MkdirAll(opt.outDir, 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}

	// 先查固定文件名，避免评测完成后才发现报告无法发布。
	path := filepath.Join(opt.outDir, "report.md")
	if _, err := artifactMode(path, opt.casePath, opt.scenarioPath); err != nil {
		return err
	}
	runs := make([]runResult, 0, len(jobs))
	for _, jb := range jobs {
		res, err := runJob(ctx, jb, cases, opt)
		if err != nil {
			return err
		}
		runs = append(runs, res)
	}

	common, rows, err := routingSummary(cases, runs, opt.prices)
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(opt.outDir, trialFilename(rows)), rows, opt.casePath, opt.scenarioPath); err != nil {
		return err
	}
	report := common + renderReport(cases, runs, rl, opt.review, reportPreface(jobs, opt), thresholds)
	fmt.Println(report)
	if err := writeAtomic(path, []byte(report), opt.casePath, opt.scenarioPath); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	fmt.Fprintln(os.Stderr, "report written to", path)
	return nil
}

// planJobs 按参数排出「系统 × 条件 × 轮次」。联机模式跳过缺 key 的系统。
func planJobs(opt options, conds []condition) ([]job, roles, error) {
	var jobs []job
	var rl roles
	// 参考模型只跑 zh；固定轮数也覆盖参考模型。
	add := func(s system, cond condition, reference bool) {
		if (cond.Name == "zh-en" || cond.DefaultInstructions) && !isDecider(s) {
			return
		}
		if reference && cond.Name != "zh" {
			return
		}
		count := max(1, opt.runs)
		if opt.repeat && !reference && cond.Name == "zh" {
			count = 2
		}
		for i := 1; i <= count; i++ {
			jobs = append(jobs, job{sys: s, cond: cond, pass: i})
		}
	}
	for _, name := range opt.systems {
		if opt.replay && !opt.onepaas && (name == "bailian" || name == "cascade-bailian") && opt.bailianWorkspace == "" {
			return nil, roles{}, fmt.Errorf("replay %s requires the original -bailian-workspace", name)
		}
		switch name {
		case "jev":
			s, ok := jevDecider(opt)
			if !ok {
				continue
			}
			rl.jev = s.key()
			for _, c := range conds {
				add(s, c, false)
			}
		case "bailian":
			s, ok := bailianDecider(opt)
			if !ok {
				continue
			}
			rl.bailian = s.key()
			for _, c := range conds {
				add(s, c, false)
			}
		case "qwen":
			if !opt.onepaas && !opt.replay && os.Getenv("QWEN_API_KEY") == "" {
				fmt.Fprintln(os.Stderr, "skip qwen: QWEN_API_KEY is not set")
				continue
			}
			base := opt.classifier(opt.qwenModel)
			rl.qwen = base.key()
			for _, c := range conds {
				add(base, c, false)
			}
			if opt.qwenRef != "" {
				ref := opt.classifier(opt.qwenRef)
				rl.ref = ref.key()
				for _, c := range conds {
					add(ref, c, true)
				}
			}
		case "cascade", "cascade-bailian":
			if !opt.onepaas && !opt.replay && os.Getenv("QWEN_API_KEY") == "" {
				fmt.Fprintf(os.Stderr, "skip %s: QWEN_API_KEY is not set\n", name)
				continue
			}
			pick := jevDecider
			if name == "cascade-bailian" {
				pick = bailianDecider
			}
			d, ok := pick(opt)
			if !ok {
				continue
			}
			classifierModel := opt.qwenModel
			if opt.cascadeQwenModel != "" {
				classifierModel = opt.cascadeQwenModel
			}
			s := &cascadeSystem{decider: d, qwen: opt.classifier(classifierModel), threshold: opt.cascadeMin}
			for _, c := range conds {
				// 升级链只在中文原文、中文指令下测，这是它面向的部署形态。
				if c.Name == "zh" {
					for pass := 1; pass <= max(1, opt.runs); pass++ {
						jobs = append(jobs, job{sys: s, cond: c, pass: pass})
					}
				}
			}
		default:
			return nil, roles{}, fmt.Errorf("unknown system %q", name)
		}
	}
	// 与试次报告使用同一组身份字段，避免调用完付费模型才发现轮次重复。
	type trialKey struct {
		system, condition string
		pass              int
	}
	seen := make(map[trialKey]bool, len(jobs))
	for _, jb := range jobs {
		key := trialKey{jb.systemName(), jb.cond.Name, jb.pass}
		if seen[key] {
			return nil, roles{}, fmt.Errorf("duplicate evaluation job for %q condition %q run %d", key.system, key.condition, key.pass)
		}
		seen[key] = true
	}
	return jobs, rl, nil
}

// jevDecider 构造 Jev 系统。联机模式缺 key 时跳过。
func jevDecider(opt options) (*deciderSystem, bool) {
	key := os.Getenv("TYPESAFE_API_KEY")
	if !opt.replay && key == "" {
		fmt.Fprintln(os.Stderr, "skip jev: TYPESAFE_API_KEY is not set")
		return nil, false
	}
	return newJevSystem(key, opt.jevBaseURL, opt.jevModel, opt.concurrency), true
}

// bailianDecider 按评测配置选择百炼直连或 OnePaaS 网关。
// 直连按业务空间定位端点，密钥依次取 DASHSCOPE_API_KEY、QWEN_API_KEY。
func bailianDecider(opt options) (*deciderSystem, bool) {
	if opt.onepaas {
		return newGatewayDecider(opt.gatewayURL, os.Getenv("PAAS_API_KEY"), opt.bailianModel, opt.concurrency), true
	}
	key := os.Getenv("DASHSCOPE_API_KEY")
	if key == "" {
		key = os.Getenv("QWEN_API_KEY")
	}
	switch {
	case !opt.replay && key == "":
		fmt.Fprintln(os.Stderr, "skip bailian: neither DASHSCOPE_API_KEY nor QWEN_API_KEY is set")
		return nil, false
	case opt.bailianWorkspace == "":
		fmt.Fprintln(os.Stderr, "skip bailian: -bailian-workspace (or BAILIAN_WORKSPACE_ID) is not set")
		return nil, false
	}
	return newBailianSystem(key, bailian.Region(opt.bailianRegion), opt.bailianWorkspace, opt.bailianModel, opt.concurrency), true
}

// isDecider 报告 s 是不是决策模型系统：zh-en 与 zh-default 两个条件只对它们跑。
func isDecider(s system) bool {
	_, ok := s.(*deciderSystem)
	return ok
}

// runJob 跑一个执行单元。联机模式更新缺失、失效及上次出错的记录，
// 离线回放要求每条输入的预测已按原指纹缓存。
func runJob(ctx context.Context, jb job, cases []evalCase, opt options) (runResult, error) {
	legacy := sync.OnceValues(func() (map[string]record, error) { return loadLegacyCache(opt.outDir, jb) })
	current := make(map[string]record, len(cases))
	todo := make([]evalCase, 0, len(cases))
	for _, c := range cases {
		if !caseApplies(c, jb.cond) {
			continue
		}
		if opt.rerun || opt.runs > 0 && !opt.replay {
			todo = append(todo, c)
			continue
		}
		hash := inputHash(jb.sys, c.scenario, c, jb.cond)
		rec, matches, err := readPrediction(predictionPath(opt.outDir, jb, c.ID, hash), c.ID, hash)
		if err != nil {
			return runResult{}, err
		}
		if !matches {
			cache, err := legacy()
			if err != nil {
				return runResult{}, err
			}
			rec, matches = cache[c.ID]
			matches = matches && rec.InputHash == hash
		}
		if opt.replay {
			if !matches {
				return runResult{}, fmt.Errorf("replay %s/%s: missing or stale cache for %q", jb.systemName(), jb.cond.Name, c.ID)
			}
		} else if !matches || rec.Err != "" {
			todo = append(todo, c)
			continue
		}
		rec.Source = "warm_cache"
		if opt.replay {
			rec.Source = "replay"
		}
		current[c.ID] = rec
	}
	res := runResult{System: jb.systemName(), Cond: jb.cond.Name, Pass: jb.pass, Records: current}
	label := res.label()
	if len(todo) == 0 {
		fmt.Fprintf(os.Stderr, "[%s] all %d cached\n", label, len(current))
		return res, nil
	}
	fmt.Fprintf(os.Stderr, "[%s] running %d of %d (%d cached)\n", label, len(todo), len(todo)+len(current), len(current))

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		done     int
		failures int
	)
	queue := make(chan evalCase)
	workers := max(1, opt.concurrency)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range queue {
				rec := decideWithRetry(ctx, jb, c)
				rec.Source = "fresh"
				// 取消期间未得出预测的样本留待下次执行，保留其他进程已发布的结果。
				if rec.Err != "" && ctx.Err() != nil {
					continue
				}
				mu.Lock()
				res.Records[c.ID] = rec
				done++
				if rec.Err != "" {
					failures++
				}
				if done%20 == 0 || done == len(todo) {
					fmt.Fprintf(os.Stderr, "[%s] %d/%d done, %d errors\n", label, done, len(todo), failures)
				}
				mu.Unlock()
			}
		}()
	}
	for _, c := range todo {
		select {
		case queue <- c:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(queue)
	wg.Wait()

	// 仅发布本次执行的预测。并发回放命中的旧记录无需再次写回。
	for _, c := range todo {
		if rec, ok := current[c.ID]; ok {
			if err := savePrediction(opt.outDir, jb, rec, opt.casePath, opt.scenarioPath); err != nil {
				return runResult{}, err
			}
		}
	}
	if ctx.Err() != nil {
		return runResult{}, fmt.Errorf("interrupted: %w", ctx.Err())
	}
	return res, nil
}

// caseApplies 跳过缺少对应语种原文或分支描述的组合。
func caseApplies(c evalCase, cond condition) bool {
	if strings.TrimSpace(c.text(cond.StateLang)) == "" {
		return false
	}
	if cond.CriteriaLang == langEN {
		for _, r := range c.scenario.Routes {
			if strings.TrimSpace(r.DescEN) == "" {
				return false
			}
		}
	}
	return true
}

// decideWithRetry 对单条样本做判定；基础设施错误（网络、限流、模型调用失败）重试，
// 路由判错不重试。
func decideWithRetry(ctx context.Context, jb job, c evalCase) record {
	started := time.Now()
	ctx, stop := context.WithTimeout(ctx, 276*time.Second) // 三次调用各 90 秒，退避共 6 秒。
	defer stop()
	var rec record
	const maxAttempts = 3
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			if attempt == 1 {
				rec.Err = err.Error()
			}
			break
		}
		ictx, cancel := context.WithTimeout(ctx, 90*time.Second)
		next := jb.sys.decide(ictx, c.scenario, c, jb.cond)
		cutoff := ictx.Err() != nil
		cancel()
		next.InTokens += rec.InTokens
		next.OutTokens += rec.OutTokens
		next.CacheRead += rec.CacheRead
		next.CacheWrite += rec.CacheWrite
		if attempt > 1 {
			next.UsageComplete = next.UsageComplete && rec.UsageComplete
			next.CacheKnown = next.CacheKnown && rec.CacheKnown
		}
		next.EndState = "terminal"
		if cutoff {
			next.EndState = "censored"
		}
		rec = next
		rec.Attempts = attempt
		if rec.Err == "" || ctx.Err() != nil || attempt == maxAttempts {
			break
		}
		select {
		case <-time.After(time.Duration(attempt) * 2 * time.Second):
		case <-ctx.Done():
		}
	}
	if ctx.Err() != nil {
		rec.EndState = "censored"
	}
	if rec.Attempts > 0 {
		elapsed := float64(time.Since(started)) / float64(time.Millisecond)
		rec.WallMS = &elapsed
	}
	rec.ID = c.ID
	rec.InputHash = inputHash(jb.sys, c.scenario, c, jb.cond)
	rec.At = time.Now().Format(time.RFC3339)
	return rec
}

// reportPreface 是报告开头的来历说明：生成时间、被测系统与并发数，让存档的报告
// 离开这次运行也能读懂。
func reportPreface(jobs []job, opt options) string {
	seen := make(map[string]bool, len(jobs))
	keys := make([]string, 0, len(jobs))
	for _, jb := range jobs {
		if k := jb.systemName(); !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	if opt.replay {
		return fmt.Sprintf("> 离线重算于 %s，使用已保存的预测和耗时。被测系统为 %s。\n\n",
			time.Now().Format("2006-01-02 15:04 MST"), strings.Join(keys, "、"))
	}
	return fmt.Sprintf("> 生成于 %s。被测系统：%s。qwen 温度 0。每个「系统 × 条件」并发 %d。延迟含本机到各服务的网络往返。\n\n",
		time.Now().Format("2006-01-02 15:04 MST"), strings.Join(keys, "、"), opt.concurrency)
}

func scanThresholds(raw string) ([]float64, error) {
	if raw == "" {
		return []float64{0.5, 0.6, 0.7, 0.8, 0.85, 0.9, 0.95, 0.99}, nil
	}
	var thresholds []float64
	for field := range strings.SplitSeq(raw, ",") {
		v, err := strconv.ParseFloat(strings.TrimSpace(field), 64)
		if err != nil || math.IsNaN(v) || v < 0 || v > 1 {
			return nil, fmt.Errorf("threshold %q must be a number in [0, 1]", field)
		}
		thresholds = append(thresholds, v)
	}
	slices.Sort(thresholds)
	return slices.Compact(thresholds), nil
}

// selectTiers 按子集名过滤样本，子集名不认识时报错。
func selectTiers(cases []evalCase, sets []string) ([]evalCase, error) {
	want := make(map[string]bool, len(sets))
	for _, id := range sets {
		if _, ok := tierByID(id); !ok {
			return nil, fmt.Errorf("unknown set %q", id)
		}
		want[id] = true
	}
	out := make([]evalCase, 0, len(cases))
	for _, c := range cases {
		if want[c.Tier] {
			out = append(out, c)
		}
	}
	return out, nil
}

// sample 从样本里均匀抽 n 条，n <= 0 或不小于总数时原样返回。
func sample(cases []evalCase, n int) []evalCase {
	if n <= 0 || n >= len(cases) {
		return cases
	}
	out := make([]evalCase, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, cases[i*len(cases)/n])
	}
	return out
}

func splitList(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// defaultOutDir 是本源码目录下的 results 子目录。
func defaultOutDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "routing_eval_results"
	}
	return filepath.Join(filepath.Dir(file), "results")
}
