package agent_v2

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"crew-go/compose_v2"
	"crew-go/schema"
	"crew-go/tool"
)

const (
	toolContractsAnnotation = "_crew_tool_contracts"
	deferredContractPrefix  = "deferred:"
	readContractPrefix      = "read:"
	writeContractPrefix     = "write:"
)

// businessToolContract 让模型选项、改写目录和调用账使用同一种身份。旧执行器拿裸摘要核对时也会拒绝换版。
func businessToolContract(digest string, readOnly bool) string {
	if readOnly {
		return readContractPrefix + digest
	}
	return writeContractPrefix + digest
}

// toolContract 区分缺席、框架工具和业务声明。逐项校验时无关工具的上下架不影响恢复。
// 闭包内部行为不在声明里，变更时还需由应用更新 compose_v2.WithCheckpointRevisionCtx。
func toolContract(tk *tool.Toolkit, name string) (string, error) {
	t := tk.Get(name)
	if t == nil {
		return "missing", nil
	}
	if isFrameworkMinted(t) {
		return "framework", nil
	}
	data, err := json.Marshal(tool.ToolInfo(t))
	if err != nil {
		return "", fmt.Errorf("encode contract for tool %q: %w", name, err)
	}
	sum := sha256.Sum256(data)
	return businessToolContract(hex.EncodeToString(sum[:]), tool.IsReadOnly(t)), nil
}

// toolCatalog 按本次执行取得的工具表只计算一次。模型选择的名字逐项绑定。
// 钩子可能在提问后才给出改写目标，首次改写还未落账时，要求目录摘要相同。
type toolCatalog struct {
	contracts map[string]string
	actions   *skillActionTool
	digest    string
}

func lazyToolCatalog(tk *tool.Toolkit) func() (*toolCatalog, error) {
	return sync.OnceValues(func() (*toolCatalog, error) {
		contracts := make(map[string]string)
		actions, _ := tk.Get(RunSkillActionToolName).(*skillActionTool)
		for _, t := range tk.List() {
			name := t.Name()
			digest, err := toolContract(tk, name)
			if err != nil {
				return nil, err
			}
			contracts[name] = digest
		}
		// 记录原目录的延迟名单，避免新版本的延迟策略吞掉旧问题，或让原本不可见的调用获得执行权。
		if search, ok := tk.Get(toolSearchToolName).(*toolSearchTool); ok {
			for _, t := range search.deferred {
				contracts[t.Name()] = deferredContractPrefix + contracts[t.Name()]
			}
		}
		if actions != nil {
			// 未知改写目标须比对完整目录，不能只看到 run_skill_action 的框架标记。
			wire, err := json.Marshal(actions.contracts)
			if err != nil {
				return nil, fmt.Errorf("encode action catalog: %w", err)
			}
			contracts[RunSkillActionToolName] = fmt.Sprintf("actions:%x", sha256.Sum256(wire))
		}
		wire, err := json.Marshal(contracts)
		if err != nil {
			return nil, fmt.Errorf("encode tool catalog: %w", err)
		}
		sum := sha256.Sum256(wire)
		return &toolCatalog{contracts: contracts, actions: actions, digest: hex.EncodeToString(sum[:])}, nil
	})
}

// selectedContract 将同名框架入口下的不同业务 action 分开绑定。这里只寻址，参数校验仍在派发时给出工具失败回执。
func selectedContract(tc schema.ToolCall, actions *skillActionTool, digest string) (string, string) {
	if tc.Function.Name != RunSkillActionToolName || actions == nil {
		if digest == "" {
			digest = "missing"
		}
		return "tool:" + tc.Function.Name, digest
	}
	args, err := tc.Function.ParseArguments()
	if err != nil {
		return "action:invalid", "invalid"
	}
	id := identityString(skillActionNames(args))
	digest = actions.contracts[id]
	if digest == "" {
		digest = "missing_action"
	}
	return fmt.Sprintf("action:%x", sha256.Sum256([]byte(id))), digest
}

// bindCalls 仅给可能被改写的原始答复和工具批次保存摘要，普通最终消息不带这些标注。
func (s *toolSelection) bindCalls(out *schema.Message) error {
	if s.catalog == nil || out == nil {
		return nil
	}
	catalog, err := s.catalog()
	if err != nil {
		return err
	}
	s.contracts = map[string]any{"catalog": catalog.digest}
	for _, tc := range schema.GetToolCalls(out) {
		key, digest := selectedContract(tc, catalog.actions, catalog.contracts[tc.Function.Name])
		s.contracts[key] = digest
	}
	return nil
}

type toolRestoreKey struct{}

// toolDispatchConflict 仅在实际派发前的最后一次身份检查使用。外层调用负责从本轮的存档中
// 找回受阻问题，后台执行上下文不持有原存档。工具内部子图自行返回的冲突沿用子图的待答项。
type toolDispatchConflict struct {
	instance string
	reason   string
}

func (e toolDispatchConflict) Error() string { return e.reason }
func (e toolDispatchConflict) Unwrap() error { return compose_v2.ErrGraphIDConflict }

func (e toolDispatchConflict) reject(ctx context.Context, rec *toolCallRecord) error {
	saved, _ := ctx.Value(toolRestoreKey{}).(*compose_v2.Checkpoint)
	if saved == nil {
		return compose_v2.RejectCheckpointIdentity(nil, e.reason)
	}
	source := &compose_v2.Checkpoint{GraphID: saved.GraphID}
	for _, q := range saved.PendingInterrupts {
		if q == nil {
			continue
		}
		// 旧账没有逐项问题清单时，用原问题上的实例 ID 区分兄弟，保留无法归属的旧问题。
		if slices.Contains(rec.PendingIDs, q.InterruptID) ||
			len(rec.PendingIDs) == 0 && (q.ToolCallInstanceID == "" || q.ToolCallInstanceID == e.instance) {
			source.PendingInterrupts = append(source.PendingInterrupts, q)
		}
	}
	return compose_v2.RejectCheckpointIdentity(source, e.reason)
}

// 每次图执行只保留接管时的身份与待答项。版本冲突时引擎据此保留原问题，
// 即便本次 Resume 带了答案，也不能把未交给原工具的答案当成已消费。
func withToolRestore(ctx context.Context, opts []compose_v2.RunOption) (context.Context, []compose_v2.RunOption) {
	source := new(compose_v2.Checkpoint)
	ctx = context.WithValue(ctx, toolRestoreKey{}, source)
	return ctx, append(opts, compose_v2.WithRestoreSource(func(saved *compose_v2.Checkpoint) {
		source.GraphID, source.PendingInterrupts = saved.GraphID, saved.PendingInterrupts
	}))
}

// validateToolContracts 在启动任何兄弟调用之前核对整批。审批后的改写目标按实际调用实例核对。
// 已交付回执直接重放，不依赖当前是否还注册着同一实现。
func validateToolContracts(ctx context.Context, tk *tool.Toolkit, calls []schema.ToolCall, records []*toolCallRecord, deferred map[string]bool, middleware bool) error {
	selection := toolBindingFrom(ctx)
	contracts := selection.contracts
	finalRound := isFinalRound(ctx)
	revealed := newRevealedNames(revealedFromChannelCtx(ctx))
	saved, _ := ctx.Value(toolRestoreKey{}).(*compose_v2.Checkpoint)
	loadCatalog := lazyToolCatalog(tk)
	actions, _ := tk.Get(RunSkillActionToolName).(*skillActionTool)
	var liveActions *skillActionTool
	for i, tc := range calls {
		rec := records[i]
		if rec != nil && rec.Result != nil && rec.Result.ToolMsg != nil {
			continue
		}
		name := tc.Function.Name
		call := compose_v2.WithCurrentToolCallContext(ctx, tc.ID, i)
		endpoint, _ := compose_v2.GetStepResult[*endpointRecord](toolExecutionState(call, name), endpointRecordStep)
		if endpoint != nil && endpoint.Result != nil {
			// 工具体已经完成，只剩中间件的后处理。禁止换成后台执行或新工具。
			if !middleware || isFrameworkMintedIn(tk, name) {
				return compose_v2.RejectCheckpointIdentity(saved, fmt.Sprintf("tool %q at index %d requires its result middleware", name, i))
			}
			if rec == nil {
				rec = &toolCallRecord{}
				records[i] = rec
			}
			rec.endpoint = endpoint
			continue
		}
		if rec == nil {
			rec = &toolCallRecord{}
			records[i] = rec
		}
		hidden := deferred[name] && !revealed[name]
		original, _ := contracts["tool:"+name].(string)
		if rec.Contract == "" && strings.HasPrefix(original, deferredContractPrefix) && !revealed[name] {
			// 此轮模型原本没有解锁该工具。即便后来取消延迟，仍交付原来的拒绝回执。
			rec.notRevealed = true
			continue
		}
		if (finalRound && !isFrameworkFinalOutput(tk, name)) || !selection.allows(name) {
			continue
		}
		digest, err := toolContract(tk, name)
		if err != nil {
			return err
		}
		key, current := selectedContract(tc, actions, digest)
		if name == RunSkillActionToolName && actions != nil {
			// OnToolStart 已经运行。自定义目录可能在构图之后换版，不能仅与构图时的副本核对。
			if liveActions == nil {
				liveActions = actions.current()
			}
			if liveActions != actions {
				if _, actual := selectedContract(tc, liveActions, digest); actual != current {
					return compose_v2.RejectCheckpointIdentity(saved, fmt.Sprintf("skill action at index %d changed before dispatch", i))
				}
			}
		}
		expected, _ := contracts[key].(string)
		expected = strings.TrimPrefix(expected, deferredContractPrefix)
		if rec.Contract != "" {
			// 调用账绑定的是钩子改写后的实际目标。已批准和自动放行的未完成调用也必须核对。
			expected = rec.Contract
			if rec.ApprovalReadOnly != nil && len(expected) == sha256.Size*2 {
				expected = businessToolContract(expected, *rec.ApprovalReadOnly)
			}
		}
		if expected == "" {
			// 旧挂起档没有能证明工具身份的摘要。已完成回执、被过滤的调用和软降落已在上方处理。
			if contracts == nil && saved != nil && saved.GraphID != "" {
				return compose_v2.RejectCheckpointIdentity(saved, fmt.Sprintf("tool %q at index %d lacks a saved declaration", name, i))
			}
			if contracts != nil {
				catalog, err := loadCatalog()
				if err != nil {
					return err
				}
				if contracts["catalog"] != catalog.digest {
					return compose_v2.RejectCheckpointIdentity(saved, fmt.Sprintf("cannot verify rewritten tool %q at index %d after catalog change", name, i))
				}
			}
			if hidden {
				rec.notRevealed = true
				continue
			}
		} else if hidden || current != expected {
			return compose_v2.RejectCheckpointIdentity(saved, fmt.Sprintf("tool %q at index %d changed its declaration", name, i))
		}
		rec.Contract, rec.ApprovalReadOnly = current, nil
		if expected == "" {
			// OnToolStart 可在首派时改写名称，恢复时原模型声明不包含该目标。
			if err := compose_v2.SaveNodeState(toolMemoContext(ctx, tc, i), rec); err != nil {
				return fmt.Errorf("save contract for tool %q: %w", name, err)
			}
		}
	}
	return nil
}
