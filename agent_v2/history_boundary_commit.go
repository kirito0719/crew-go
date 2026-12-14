package agent_v2

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"crew-go/schema"
)

// 已作废的尝试与尚待提交的尝试都没有提交证明。摘要只覆盖当时已提交的投影，
// 保留被跳过的尝试身份；其中任一后来提交，就必须越过该摘要重读原始记录。
// 不从任务是否活跃、本机时间或是否还能找到存档推断提交状态。
const historyExcludedAttempts = "crew_history_excluded_attempts"

// 最多一页提交 ID。排除项过多时退化到检查边界之后的提交标记，
// 此时无关提交也会使摘要失效，但不会漏掉迟交的历史。
const anyHistoryCommit = "*"

type excludedAttempts []string

func (e *excludedAttempts) add(attempt string) {
	if (len(*e) > 0 && (*e)[0] == anyHistoryCommit) || slices.Contains(*e, attempt) {
		return
	}
	if len(*e) >= historyPageMin || attempt == anyHistoryCommit {
		*e = excludedAttempts{anyHistoryCommit}
		return
	}
	*e = append(*e, attempt)
}

func (e excludedAttempts) stamp(boundary *schema.Message) {
	if len(e) > 0 {
		// 身份是 historyScopeAnnotation 中按 / 分隔的完整一段。
		boundary.Annotations[historyExcludedAttempts] = strings.Join(e, "/")
	}
}

// boundaryCurrent 只在有后端位置证明的摘要上调用。条件追加已保证摘要之前没有
// 插入漏读的提交。此处只需查该位置之后的回执，不能沿用模型视图的 agent 过滤条件。
func (v *historyCommitView) boundaryCurrent(ctx context.Context, m *schema.Message, cursor HistoryCursor) bool {
	raw, ok := m.Annotations[historyExcludedAttempts]
	if !ok {
		return true
	}
	value, ok := raw.(string)
	if !ok || value == "" {
		return false
	}
	attempts := strings.SplitN(value, "/", historyPageMin+1)
	if len(attempts) > historyPageMin {
		return false
	}
	q := HistoryQuery{After: cursor}
	if value != anyHistoryCommit {
		currentTask := historyAttemptPrefix(v.source.task)
		q.ids = &historyIDBatch{set: make(map[string]bool, len(attempts))}
		for _, attempt := range attempts {
			// 恢复中的本任务可能已经局部接纳先前的尝试，不能只查根提交标记。
			if !strings.HasPrefix(attempt, "!") || strings.HasPrefix(attempt, currentTask) {
				return false
			}
			id := historyCommitID(attempt)
			q.ids.values = append(q.ids.values, id)
			q.ids.set[id] = true
		}
	} else if historyScopeTrail(ctx) != "" {
		// includes 能用同任务内的局部提交信号。兄弟调用的尝试不一定在本调用的范围链上，
		// 溢出后又失去了被排除的任务身份，嵌套调用只能回读原始记录。
		return false
	}
	changed := false
	err := v.source.scanBackward(ctx, q, historyPageMin, true, func(proof *schema.Message, _ HistoryCursor) bool {
		attempt, _ := historyCommitIdentity(proof)
		changed = attempt != ""
		return changed
	}, nil)
	if err != nil {
		slog.WarnContext(ctx, "agent_v2: 核对摘要之后的提交失败，回退到更早的历史", "key", v.source.key.String(), "err", err)
		return false
	}
	if changed {
		return false
	}
	if v.coverage != nil {
		// 新一轮可能从这个摘要再压缩。后续边界仍须验证同一批迟交的尝试。
		for _, attempt := range attempts {
			v.coverage.excluded.add(attempt)
		}
	}
	return true
}
