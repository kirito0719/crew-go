package compose_v2_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/compose_v2"
)

// 空目标不参与派发，因此不能消耗实例号，也不能因为未使用的输入让中断档无法恢复。
func TestResumeSkipsIgnoredSends(t *testing.T) {
	for _, target := range []compose_v2.NodeID{"", compose_v2.EndNode} {
		t.Run("target_"+string(target), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var sends, approved atomic.Int32
			unused := compose_v2.LastValue[string]("unused")
			b := compose_v2.NewBuilder()
			b.AddNode("prepare", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
				sends.Add(1)
				compose_v2.SendFrom(ctx, compose_v2.SendDirective{Target: target, Input: []compose_v2.ChannelWrite{compose_v2.Write(unused, "unused")}})
				return nil, nil
			})
			b.AddNode("confirm", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
				if _, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "继续？"}); err != nil {
					return nil, err
				}
				approved.Add(1)
				return nil, nil
			})
			g, err := b.AddEdge(compose_v2.StartNode, "prepare").AddEdge(compose_v2.StartNode, "confirm").Compile()
			if err != nil {
				t.Fatal(err)
			}
			cm := compose_v2.NewChannelManager()
			_, answer := graphConflictAnswer(t, compose_v2.Run(ctx, g, cm), "继续？")
			cp, err := cm.SnapshotForGraph(g)
			if err != nil {
				t.Fatal(err)
			}
			if len(cp.DeferredSends) != 0 || cp.InstanceHighWater != 0 {
				t.Errorf("忽略的目标留下 %d 条投递，序号 %d", len(cp.DeferredSends), cp.InstanceHighWater)
			}
			// 旧版已将这些指令写进存档。只含占位目标时，也无需处理其中的私有输入。
			for _, version := range []int{26, 27} {
				legacy := *cp
				legacy.SchemaVer = version
				legacy.InstanceHighWater = 1
				legacy.DeferredSends = []compose_v2.SerializedSend{{Target: target, Owner: "prepare", InstanceID: "i1",
					Input: []compose_v2.SerializedWrite{{Channel: "unused", Type: "string", Data: []byte(`"x"`)}}}}
				legacy.DeferredSendMin = 0
				if version == 27 {
					legacy.DeferredSendMin = 1
				}
				if err := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), compose_v2.WithResumeFrom(&legacy), answer); err != nil {
					t.Errorf("版本 %d 忽略目标未能恢复 %v", version, err)
				}
			}
			if err := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), compose_v2.WithResumeFrom(cp), answer); err != nil || sends.Load() != 1 || approved.Load() != 3 {
				t.Fatalf("投递分支执行 %d 次，确认 %d 次，错误 %v", sends.Load(), approved.Load(), err)
			}
		})
	}
}

func TestCheckpointRejectsInvalidUTF8Names(t *testing.T) {
	const invalid = "step\xff"
	const valid = "step\ufffd"
	b := compose_v2.NewBuilder().AddNode(invalid, noScheduleWrites).AddNode(valid, noScheduleWrites).AddEdge(compose_v2.StartNode, invalid)
	if _, err := b.Compile(); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Errorf("JSON 往返会改变节点身份，编译错误 %v", err)
	}
	cm := compose_v2.NewChannelManager()
	bad := compose_v2.WithChannel(compose_v2.NewBuilder(), compose_v2.LastValue[string](invalid))
	if _, err := bad.AddNode(valid, noScheduleWrites).AddEdge(compose_v2.StartNode, valid).Compile(); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Errorf("接受了序列化后会改名的图通道 %v", err)
	}
	if err := compose_v2.RegisterChannel(cm, compose_v2.LastValue[string](invalid)); err == nil {
		t.Error("接受了序列化后会改名的通道")
	}
	if err := compose_v2.RegisterChannel(cm, compose_v2.LastValue[string](valid)); err != nil {
		t.Fatal(err)
	}
	if _, err := compose_v2.NewBuilder().AddNode(valid, noScheduleWrites).AddEdge(compose_v2.StartNode, valid).Compile(); err != nil {
		t.Fatal(err)
	}
}

// 与占位目标混排时，真正的投递只提交一次。发出方可在返回前复用写入切片。
func TestResumeKeepsOriginalSendWrites(t *testing.T) {
	for _, mode := range []string{"reuse", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			valid, invalid := compose_v2.LastValue[string]("ch\ufffd"), compose_v2.LastValue[string]("ch\xff")
			private := compose_v2.LastValue[string]("private")
			b := compose_v2.WithChannel(compose_v2.NewBuilder(), valid)
			compose_v2.WithChannel(b, private)
			var sends, deliveries atomic.Int32
			var got string
			b.AddNode("prepare", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
				sends.Add(1)
				name := valid
				if mode == "invalid" {
					name = invalid
				}
				payload := []compose_v2.ChannelWrite{compose_v2.Write(name, "original")}
				input := []compose_v2.ChannelWrite{compose_v2.Write(private, "one")}
				skip := compose_v2.SendDirective{Target: compose_v2.EndNode, Payload: []compose_v2.ChannelWrite{compose_v2.Write(invalid, "discard")}}
				compose_v2.SendFrom(ctx, skip, compose_v2.SendDirective{Target: "worker", Payload: payload, Input: input}, skip)
				if mode == "reuse" {
					payload[0], input[0] = compose_v2.Write(name, "overwritten"), compose_v2.Write(private, "two")
				}
				return nil, nil
			})
			b.AddNode("gate", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
				_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "继续？"})
				return nil, err
			})
			b.AddNode("worker", func(ctx context.Context, chs compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
				deliveries.Add(1)
				shared, _ := compose_v2.Get(chs, valid)
				own, _ := compose_v2.Get(chs, private)
				got = shared + "/" + own
				return nil, nil
			})
			g, err := b.AddEdge(compose_v2.StartNode, "prepare").AddEdge(compose_v2.StartNode, "gate").Compile()
			if err != nil {
				t.Fatal(err)
			}
			cm := compose_v2.NewChannelManager()
			err = compose_v2.Run(ctx, g, cm)
			if mode == "invalid" && errors.Is(err, compose_v2.ErrRunAborted) {
				if !strings.Contains(err.Error(), "UTF-8") || sends.Load() != 1 || deliveries.Load() != 0 {
					t.Fatalf("投递失败原因错误 %v", err)
				}
				return
			}
			_, answer := graphConflictAnswer(t, err, "继续？")
			saved, err := cm.SnapshotForGraph(g)
			if err != nil {
				t.Fatal(err)
			}
			if len(saved.DeferredSends) != 1 || saved.DeferredSendMin == 0 || saved.InstanceHighWater != saved.DeferredSendMin {
				t.Errorf("投递数量与发号不一致 %d / %d / %d", len(saved.DeferredSends), saved.InstanceHighWater, saved.DeferredSendMin)
			}
			raw, err := compose_v2.MarshalCheckpoint(saved)
			if err != nil {
				t.Fatal(err)
			}
			cp, err := compose_v2.UnmarshalCheckpoint(raw)
			if err != nil {
				t.Fatal(err)
			}
			// 显式导入也要在复制副本之前检查名字，避免复制本身把坏名字替换为已注册通道。
			if mode == "reuse" {
				cp.DeferredSends[0].Payload[0].Channel = invalid.Name()
				badErr := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), compose_v2.WithResumeFrom(cp), answer)
				if !errors.Is(badErr, compose_v2.ErrCheckpointNotResumable) || deliveries.Load() != 0 {
					t.Errorf("显式导入改写了投递目标，实际执行 %d 次，错误 %v", deliveries.Load(), badErr)
				}
				cp.DeferredSends[0].Payload[0].Channel = valid.Name()
			}
			err = compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), compose_v2.WithResumeFrom(cp), answer)
			if mode == "invalid" || err != nil || sends.Load() != 1 || deliveries.Load() != 1 || got != "original/one" {
				t.Fatalf("投递源执行 %d 次，目标执行 %d 次，收到 %q，恢复错误 %v", sends.Load(), deliveries.Load(), got, err)
			}
		})
	}
}
