package compose_v2_test

// 延迟投递的发出者和目标各有独立身份。出边计算失败的成员不进入已完成队列，
// 因而续跑时只重做失败的实例，见 TestMultiInstance_CondFailedInstanceOnlyRerun。
// 已完成成员的投递通过 owner 和 owner_instance_id 核对发出者。此处固定跨进程的键名，
// 实际恢复时的归属检查见 TestResumeScheduleIdentity。

import (
	"encoding/json"
	"testing"

	"crew-go/compose_v2"
)

// TestSendOwner_OwnerWireName 钉住 owner 在 JSON 里的**键名**。
//
// **为什么钉键名而非 round-trip**：round-trip 是恒真的——去掉 `json:"owner"` tag
// 后 Go 仍按字段名大小写不敏感匹配，照样进出。真正会坏的是**跨进程/跨语言消费者**：
// 业务 PG backend 用 `->>'owner'` 取、其它语言 runtime 按 wire 名解——键名一改，
// 它们就静默读到空归属（排查一条 deferred send 是谁发的时候没得看）。
func TestSendOwner_OwnerWireName(t *testing.T) {
	data, err := compose_v2.MarshalCheckpoint(&compose_v2.Checkpoint{
		ID: "sid", GraphID: "g",
		DeferredSends: []compose_v2.SerializedSend{{Target: "z_node", Owner: "a_node"}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var raw struct {
		DeferredSends []map[string]json.RawMessage `json:"deferred_sends"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal raw: %v", err)
	}
	if len(raw.DeferredSends) != 1 {
		t.Fatalf("deferred_sends: expected 1, got %d", len(raw.DeferredSends))
	}
	got, ok := raw.DeferredSends[0]["owner"]
	if !ok {
		t.Fatalf("cp wire 缺 deferred_sends[].owner 键（实际键: %v）\n"+
			"  跨进程消费者按此键名读取发出者，缺失时无法与已完成成员核对",
			keysOf(raw.DeferredSends[0]))
	}
	if string(got) != `"a_node"` {
		t.Errorf("deferred_sends[].owner 值错: got %s, want \"a_node\"", got)
	}
	// omitempty：owner 空时不占 wire（旧 cp 也是这形态）
	data2, err := compose_v2.MarshalCheckpoint(&compose_v2.Checkpoint{
		ID: "sid", GraphID: "g",
		DeferredSends: []compose_v2.SerializedSend{{Target: "z_node"}},
	})
	if err != nil {
		t.Fatalf("marshal empty owner: %v", err)
	}
	var raw2 struct {
		DeferredSends []map[string]json.RawMessage `json:"deferred_sends"`
	}
	if err := json.Unmarshal(data2, &raw2); err != nil {
		t.Fatalf("unmarshal raw2: %v", err)
	}
	if _, present := raw2.DeferredSends[0]["owner"]; present {
		t.Errorf("owner 空时应 omitempty 不占 wire, 实际键: %v", keysOf(raw2.DeferredSends[0]))
	}
}

func keysOf(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

var errCondTransient = &transientErr{}

type transientErr struct{}

func (*transientErr) Error() string { return "transient upstream data error" }
