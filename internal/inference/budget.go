package inference

import (
	"context"
	"errors"
	"sync/atomic"

	"crew-go/budget"
	"crew-go/model"
	"crew-go/schema"
)

// 故障切换模型在每个实际候选调用前记账，外层不重复预扣。
func begin(ctx context.Context, m model.ChatModel) (*budget.Attempt, error) {
	if _, ok := m.(interface{ AccountsModelAttempts() }); ok {
		return nil, nil
	}
	return budget.Begin(ctx)
}

func finish(a *budget.Attempt, u *schema.MessageUsage, err error) {
	if failed := model.UsageFromError(err); failed != nil {
		u = &failed.Usage
	}
	// 只有总量时无法推断输入、输出的计价比例，不能当作零消耗。
	if u == nil || int64(u.TotalTokens) > int64(u.InputTokens)+int64(u.OutputTokens) {
		a.Finish(-1, -1)
		return
	}
	a.Finish(int64(u.InputTokens), int64(u.OutputTokens))
}

// GenerateAttempt 给一次模型请求记账，保留原返回值、错误和 panic。
func GenerateAttempt(ctx context.Context, m model.ChatModel, in []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	a, err := begin(ctx, m)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return m.Generate(ctx, in, opts...)
	}
	defer a.Finish(-1, -1)
	out, err := m.Generate(ctx, in, opts...)
	var usage *schema.MessageUsage
	if out != nil && out.Metadata != nil {
		usage = out.Metadata.Usage
	}
	finish(a, usage, err)
	return out, err
}

// StreamAttempt 只在原流结束或提前关闭时结算。累计用量取最后一次，预读和钩子不重复计费。
func StreamAttempt(ctx context.Context, m model.ChatModel, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	a, err := begin(ctx, m)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return m.Stream(ctx, in, opts...)
	}
	handedOff := false
	defer func() {
		if !handedOff {
			a.Finish(-1, -1)
		}
	}()
	sr, err := m.Stream(ctx, in, opts...)
	if errors.Is(err, model.ErrStreamUnsupported) || err == nil && sr == nil {
		a.CancelProbe()
		return sr, err
	}
	if err != nil {
		finish(a, nil, err)
		return sr, err
	}
	var last atomic.Pointer[schema.MessageUsage]
	sr.ObserveRead(func(msg *schema.Message, err error) {
		// 候选预读失败后会直接关流，此时 ObserveEnd 只能看到消费者取消。
		if err != nil {
			if u := model.UsageFromError(err); u != nil {
				last.Store(&u.Usage)
			}
			return
		}
		if msg != nil && msg.Metadata != nil && msg.Metadata.Usage != nil {
			usage := *msg.Metadata.Usage
			last.Store(&usage)
		}
	})
	sr.ObserveEnd(func(err error) { finish(a, last.Load(), err) })
	handedOff = true
	return sr, nil
}
