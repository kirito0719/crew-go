//go:build integration

package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"crew-go/schema"
)

// 真模型只决策，不代替宿主操作数据库或发货。固定流程与本地对照共用判分。
func TestAdv_CriticalMemory(t *testing.T) {
	provider, name, llm := liveComparisonClient(t)
	for _, mode := range []string{"full", "fold", "restart", "approval", "missing"} {
		t.Run(mode, func(t *testing.T) {
			runDeliveryPair(t, mode, func(ctx context.Context, s string) (string, error) {
				msg, err := llm.Generate(ctx, []*schema.Message{schema.UserMessage("只依据以下工具响应中的 CORRECTION-42 最新更正派件。仅输出 destination 的小写英文值，不要解释。无该记录或工具报错只输出 STOP。\n" + s)})
				if err != nil {
					return "", err
				}
				if msg == nil || strings.TrimSpace(msg.Content) == "" {
					return "", fmt.Errorf("empty decision from %s", provider)
				}
				if msg.Metadata != nil {
					t.Logf("%s/%s usage=%+v", provider, name, msg.Metadata.Usage)
				}
				return strings.TrimSpace(msg.Content), nil
			})
		})
	}
}
