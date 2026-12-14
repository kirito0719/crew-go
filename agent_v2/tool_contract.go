package agent_v2

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"

	"crew-go/compose_v2"
	"crew-go/schema"
	"crew-go/tool"
)

const toolContractsAnnotation = "_crew_tool_contracts"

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
	return hex.EncodeToString(sum[:]), nil
}

// toolCatalog 按本次执行取得的工具表只计算一次。模型选择的名字逐项绑定。
// 钩子可能在提问后才给出改写目标，首次改写还未落账时，要求目录摘要相同。
type toolCatalog struct {
	contracts map[string]string
	digest    string
}

func lazyToolCatalog(tk *tool.Toolkit) func() (*toolCatalog, error) {
	return sync.OnceValues(func() (*toolCatalog, error) {
		contracts := make(map[string]string)
		for _, t := range tk.List() {
			name := t.Name()
			digest, err := toolContract(tk, name)
			if err != nil {
				return nil, err
			}
			contracts[name] = digest
		}
		wire, err := json.Marshal(contracts)
		if err != nil {
			return nil, fmt.Errorf("encode tool catalog: %w", err)
		}
		sum := sha256.Sum256(wire)
		return &toolCatalog{contracts, hex.EncodeToString(sum[:])}, nil
	})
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
		name := tc.Function.Name
		digest := catalog.contracts[name]
		if digest == "" {
			digest = "missing"
		}
		s.contracts["tool:"+name] = digest
	}
	return nil
}

type toolRestoreKey struct{}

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
func validateToolContracts(ctx context.Context, tk *tool.Toolkit, calls []schema.ToolCall, records []*toolCallRecord, eligible func(string) bool, middleware bool) error {
	contracts := toolBindingFrom(ctx).contracts
	saved, _ := ctx.Value(toolRestoreKey{}).(*compose_v2.Checkpoint)
	loadCatalog := lazyToolCatalog(tk)
	for i, tc := range calls {
		rec := records[i]
		if rec != nil && rec.Result != nil && rec.Result.ToolMsg != nil {
			continue
		}
		name := tc.Function.Name
		if !eligible(name) {
			continue
		}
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
		expected, _ := contracts["tool:"+name].(string)
		if rec != nil && rec.Contract != "" {
			expected = rec.Contract
		}
		current, err := toolContract(tk, name)
		if err != nil {
			return err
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
		} else if current != expected {
			return compose_v2.RejectCheckpointIdentity(saved, fmt.Sprintf("tool %q at index %d changed its declaration", name, i))
		}
		if rec == nil {
			rec = &toolCallRecord{}
			records[i] = rec
		}
		rec.Contract = current
		if expected == "" {
			// OnToolStart 可在首派时改写名称，恢复时原模型声明不包含该目标。
			if err := compose_v2.SaveNodeState(toolMemoContext(ctx, tc, i), rec); err != nil {
				return fmt.Errorf("save contract for tool %q: %w", name, err)
			}
		}
	}
	return nil
}
