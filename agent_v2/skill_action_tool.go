package agent_v2

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"crew-go/compose_v2"
	"crew-go/skill"
	"crew-go/tool"
)

// RunSkillActionToolName 是 run_skill_action 框架工具名——LLM 调它触发 skill 暴露的 action
// （确定性执行：跑进程内 Go 函数，区别于 activate_skill 注入上下文）。
const RunSkillActionToolName = "run_skill_action"

// skillActionTool 是 run_skill_action 工具：LLM 传 (skill, action, args) → 框架调
// SkillBox.RunSkillAction → 结果回灌 LLM。框架只在有可调 action 时挂出。
//
// 与 activate_skill 不冲突：两工具职责正交——activate_skill 管 body/上下文（inline/fork），
// run_skill_action 管 declared go-func action（确定性执行）。一个 skill 可既能激活又有 action。
type skillActionTool struct {
	box         skill.SkillBox
	description string
	contracts   map[string]string // 按 skill 和 action 分开，未选中的 action 不参与逐项核验
}

// 展示文本和审批依据来自同一份目录。
func newSkillActionTool(box skill.SkillBox) *skillActionTool {
	type entry struct {
		skill  string
		action skill.SkillActionDescriptor
	}
	t := &skillActionTool{box: box, contracts: make(map[string]string)}
	if isFrameworkNil(box) {
		return t
	}
	var entries []entry
	for _, s := range box.ListSkills() {
		if s.DisableModelInvocation {
			continue
		}
		for _, a := range box.ListSkillActions(s.Name) {
			entries = append(entries, entry{s.Name, a})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].skill != entries[j].skill {
			return entries[i].skill < entries[j].skill
		}
		return entries[i].action.Name < entries[j].action.Name
	})
	var b strings.Builder
	b.WriteString("运行某个 skill 暴露的 action（确定性执行：跑进程内 Go 函数，区别于 activate_skill 注入上下文）。可运行的 action：\n")
	for _, e := range entries {
		a := e.action
		b.WriteString("- " + e.skill + " / " + a.Name)
		if a.Description != "" {
			b.WriteString("：" + a.Description)
		}
		var params string
		if len(a.ArgumentsSchema) > 0 {
			// 无法编码的 schema 沿用 SkillBox 的省略约定，摘要也只包含展示出的参数。
			if js, err := json.Marshal(a.ArgumentsSchema); err == nil {
				params = string(js)
				b.WriteString("（args: " + params + "）")
			}
		}
		b.WriteByte('\n')
		id := identityString(e.skill, a.Name)
		t.contracts[id] = fmt.Sprintf("action:%x", sha256.Sum256([]byte(identityString(id, a.Description, a.Runtime, params))))
	}
	t.description = b.String()
	return t
}

// 内置目录已经由 buildComposeGraph 固定版本。自定义目录可以变化，需要在派发前重新取声明。
// 最后一次核验与真正执行之间的原子性仍须由自定义实现保证。
func (t *skillActionTool) current() *skillActionTool {
	if _, fixed := t.box.(*skill.DefaultSkillBox); fixed {
		return t
	}
	return newSkillActionTool(t.box)
}

func (t *skillActionTool) Name() string { return RunSkillActionToolName }

func (t *skillActionTool) Description() string { return t.description }

func (t *skillActionTool) InputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"skill":  map[string]any{"type": "string", "description": "skill 名"},
			"action": map[string]any{"type": "string", "description": "action 名（见本工具描述里的清单）"},
			"args":   map[string]any{"type": "object", "description": "传给 action 的参数（按该 action 的 args schema 填）"},
		},
		"required": []any{"skill", "action"},
	}
}

func skillActionNames(args map[string]any) (string, string) {
	skillName, _ := args["skill"].(string)
	actionName, _ := args["action"].(string)
	return skillName, actionName
}

func (t *skillActionTool) Call(ctx context.Context, args map[string]any) (*tool.Result, error) {
	skillName, actionName := skillActionNames(args)
	if skillName == "" || actionName == "" {
		return tool.Failure(tool.ErrCodeInvalidArguments, "run_skill_action 需要 skill + action"), nil
	}
	actionArgs, ok := args["args"].(map[string]any)
	if _, present := args["args"]; present && !ok {
		return tool.Failure(tool.ErrCodeInvalidArguments, "run_skill_action 的 args 须为对象"), nil
	}

	// DisableModelInvocation gate（同 activate_skill）：该 skill 禁止 LLM 调则其 action 也不可调。
	for _, s := range t.box.ListSkills() {
		if s.Name == skillName && s.DisableModelInvocation {
			return tool.Failure(SkillDisabledErrCode,
				fmt.Sprintf("skill %q is not model-invocable (disable-model-invocation=true)", skillName)), nil
		}
	}

	id := identityString(skillName, actionName)
	declared, ok := t.contracts[id]
	if !ok {
		return tool.Failure(tool.ErrCodeNotFound, fmt.Sprintf("run_skill_action %s/%s 未声明", skillName, actionName)), nil
	}
	if t.current().contracts[id] != declared {
		// 审批启发式也可能间接导致自定义目录换版。即便整批已通过预检也不能交付给新版。
		return nil, toolDispatchConflict{
			instance: toolBatchFrom(ctx).callInstanceID(compose_v2.GetCurrentToolCallIndex(ctx)),
			reason:   fmt.Sprintf("skill action %q/%q changed after approval", skillName, actionName),
		}
	}
	res, err := t.box.RunSkillAction(ctx, skillName, actionName, actionArgs)
	if err != nil {
		// 必传的错原样往上走（compose_v2.MustPropagate）：中断（业务 ActionFunc 抛 InterruptError
		// 做 HITL、敏感 action 执行前审批——吞掉的话 HITL 链断）、调用方喊停、软取消、陈旧写回、
		// 终局失败、坏档、身份冲突。
		//
		// 这里曾经手写判据、只认中断与 ctx 错：动作返回 ErrRunAborted / ErrSoftCanceled 被转成
		// 一条工具结果回灌模型，Run 照常成功（实测：最终答复「算好了」，err == nil）。ctx 那一档
		// 也从「错误链上有 ctx 错」改成「调用方的 ctx 死了没」：动作自己的超时是这次调用失败了，
		// 该让模型看见、换条路，不是整个 Run 被喊停。
		if compose_v2.MustPropagate(ctx, err) {
			return nil, err
		}
		code := tool.ErrCodeInternal
		if errors.Is(err, skill.ErrSkillActionNotFound) {
			code = tool.ErrCodeNotFound
		}
		return tool.Failure(code,
			fmt.Sprintf("run_skill_action %s/%s: %v", skillName, actionName, err)), nil
	}
	if res == nil {
		return tool.NormalizeResult(nil, nil)
	}
	return formatActionResult(res), nil
}

// formatActionResult 在进入工具账之前确定成败。钩子、上行信号和模型都消费同一份结构化结果。
func formatActionResult(res *skill.SkillExecutionResult) *tool.Result {
	var b strings.Builder
	if res.Output != "" {
		b.WriteString(res.Output)
	}
	if res.Stdout != "" {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(res.Stdout)
	}
	if res.Stderr != "" {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("[stderr] " + res.Stderr)
	}
	if !res.Success || res.ExitCode != 0 || res.Error != "" || res.ErrorCode != "" {
		msg := res.Error
		if msg == "" {
			msg = "action failed"
		}
		if res.ExitCode != 0 {
			msg = fmt.Sprintf("%s (exit %d)", msg, res.ExitCode)
		}
		if b.Len() > 0 {
			msg += "\n" + b.String()
		}
		code := res.ErrorCode
		if code == "" {
			code = "failed"
		}
		return tool.Failure(code, msg)
	}
	if b.Len() == 0 {
		return tool.Success("(action succeeded, no output)")
	}
	return tool.Success(b.String())
}
