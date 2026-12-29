package agent_v2

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"crew-go/schema"
	"crew-go/tool"
)

// ToolAccessAction 区分工具发现、实际执行和读取同批已完成的回执。
type ToolAccessAction string

const (
	ToolDiscover ToolAccessAction = "discover"
	ToolExecute  ToolAccessAction = "execute"
	ToolReplay   ToolAccessAction = "replay"
)

// ToolAccess 按当前主体和工具名判断权限。可能在同一调用中多次或并发执行，须只读、并发安全。
type ToolAccess func(ctx context.Context, name string, action ToolAccessAction) bool

// WithToolAccess 给 BasicAgent 的业务工具加实时权限检查。未配置时沿用原行为。
// 原轮绑定和审批只能缩小可执行范围。恢复时仍检查现有权限，撤权后不派发。
// ToolReplay 只控制工具账及中间件端点回执的重放，历史、转存、后台任务和外部系统另行授权。
// 框架内置工具不受此选项控制。启用状态属于图身份，策略语义换版需更新存档修订号。
func WithToolAccess(check ToolAccess) Option {
	if check == nil {
		panic("agent_v2: nil tool access policy")
	}
	return func(c *Config) { c.toolAccess = check }
}

// ErrToolReplayDenied 表示当前主体无权读取已完成的工具回执。恢复读取权限后可再次续跑。
var ErrToolReplayDenied = errors.New("tool replay denied")

func (p ToolAccess) visible(ctx context.Context, infos []*schema.ToolInfo, kit *tool.Toolkit) []*schema.ToolInfo {
	if p == nil {
		return infos
	}
	allowed := make([]*schema.ToolInfo, 0, len(infos))
	for _, info := range infos {
		if info != nil && (isFrameworkMintedIn(kit, info.Name) || p(ctx, info.Name, ToolDiscover)) {
			allowed = append(allowed, info)
		}
	}
	return allowed
}

// 先检查整批回执，避免部分成员开始派发后才发现无法读取。按原调用身份识别业务工具，
// 旧目标下架或改为框架工具不能让旧回执绕过校验。
func (p ToolAccess) checkReplay(ctxs []context.Context, calls []schema.ToolCall, records []*toolCallRecord) error {
	if p == nil {
		return nil
	}
	for i, r := range records {
		if r == nil || (r.Result == nil && r.endpoint == nil) {
			continue
		}
		if r.endpoint == nil && !strings.HasPrefix(r.Contract, readContractPrefix) && !strings.HasPrefix(r.Contract, writeContractPrefix) {
			continue
		}
		name := calls[i].Function.Name
		if !p(ctxs[i], name, ToolReplay) {
			return fmt.Errorf("tool %q at index %d: %w", name, i, ErrToolReplayDenied)
		}
	}
	return nil
}

func toolAccessDenied(id string) *schema.Message {
	return markToolDenied(schema.ToolResultMessage(id, "[tool_denied] 当前主体无权执行工具"))
}
