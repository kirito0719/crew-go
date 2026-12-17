package compose_v2

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// 保留原先完整的 JSON 归一化过程作为对照。数值使用原文，数组保持顺序。
func referenceCheckpointDigest(raw []byte) ([sha256.Size]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return [sha256.Size]byte{}, err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	return sha256.Sum256(data), nil
}

func FuzzCheckpointDigest(f *testing.F) {
	for _, raw := range []string{
		`{"b":1,"a":{"2":false,"1":1e+3}}`,
		`[{"z":0,"中":1,"a":"a,b{}[]"},1,2,3,[null,true,{}]]`,
		`{"x":18446744073709551615,"y":9007199254740993,"n":-0.0}`,
		`{"z":"\u0062","a":"<>&\n\"","\u0061":3,"a":2}`,
		`{"z":1,"a":{"x":3,"x":4},"b":"\uD83D\uDCA1"}`,
		`{"a":"\uD800","n":"\/\t\r\b\f","x":"\u2028"}`,
		`{"b":1,"a":2,"b":3}`, `{"a\"b":"z","a":3}`,
		`{"html":"<tool_result>\r\n\t\u2028\u2029","url":"?x=1&y=2","a":"普通消息"}`,
		strings.Repeat("[", 9998) + "1" + strings.Repeat("]", 9998),
		"{\"a\":\"\xff\"}", `{"b":[],"a":{}}`, `null`,
	} {
		f.Add([]byte(raw))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if !json.Valid(raw) {
			return
		}
		// 业务 JSON 通过 RawMessage 嵌在真实存档里。摘要只接收 MarshalCheckpoint 的输出。
		cp := &Checkpoint{ID: "sample", SchemaVer: 27, PendingInterrupts: []*AskQuery{{Question: "区域", ResponseSchema: raw}}}
		data, err := MarshalCheckpoint(cp)
		if err != nil {
			t.Fatal(err)
		}
		before := bytes.Clone(data)
		got, err := checkpointDigest(data)
		want, oldErr := referenceCheckpointDigest(before)
		if (err == nil) != (oldErr == nil) || got != want || !bytes.Equal(data, before) {
			t.Fatalf("摘要或输入发生变化，错误 %v，原错误 %v，输入 %.300q", err, oldErr, before)
		}
	})
}

func BenchmarkCheckpointOrigin(b *testing.B) {
	for _, tc := range []struct {
		n             int
		prefix, label string
	}{
		{64, "", ""}, {1024, "", ""}, {1024, "<tool_result> https://example.org/?x=1&y=2\n", "tool-"},
	} {
		n := tc.n
		cm := NewChannelManager()
		ch := Append[string]("trace")
		if err := RegisterChannel(cm, ch); err != nil {
			b.Fatal(err)
		}
		values := make([]string, n)
		for i := range values {
			values[i] = fmt.Sprintf("%06d", i) + tc.prefix + strings.Repeat("x", 1018-len(tc.prefix))
		}
		if err := cm.ApplyAll([]ChannelWrite{Write(ch, values)}); err != nil {
			b.Fatal(err)
		}
		cp, err := cm.Snapshot()
		if err != nil {
			b.Fatal(err)
		}
		raw, err := MarshalCheckpoint(cp)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprintf("%s%dB", tc.label, len(raw)), func(b *testing.B) {
			b.Run("origin", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := checkpointRestoreOriginOf(cp); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("restore", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					mgr := NewChannelManager()
					if err := RegisterChannel(mgr, ch); err != nil {
						b.Fatal(err)
					}
					if err := mgr.Restore(cp); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}
