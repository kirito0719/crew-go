package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestOnePaaSRoutingAndReplay(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Thinking *bool `json:"enable_thinking"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Header.Get("Authorization") != "Bearer paas-fixture" {
			t.Error("请求未使用网关凭据或不是 JSON")
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		calls[body.Model]++
		mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/systemone":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"model":"decider","answers":{"route":{"type":"choice","choice":"order","confidence":0.6,"probabilities":{"order":0.6,"refund":0.4}}},"usage":{"input_tokens":3,"output_tokens":1}}`)
		case "/api/v1/chat/completions":
			if body.Thinking == nil || *body.Thinking {
				t.Error("分类器需要显式关闭 thinking")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"model\":%q,\"choices\":[{\"delta\":{\"content\":\"order\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", body.Model)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	prev := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = prev })
	t.Setenv("PAAS_API_KEY", "paas-fixture")
	t.Setenv("QWEN_API_KEY", "")
	t.Setenv("DASHSCOPE_API_KEY", "")
	t.Setenv("PAAS_MODEL", "baseline")
	dir := t.TempDir()
	opt := options{onepaas: true, gatewayURL: server.URL + "/api/v1/", systems: []string{"bailian", "qwen", "cascade-bailian"}, conds: []string{"zh"},
		casePath:     writeFixture(t, dir, "cases.jsonl", `{"id":"a","sc":"business","gold":"order","zh":"查订单"}`),
		scenarioPath: writeFixture(t, dir, "routes.json", testRoutes), outDir: dir, concurrency: 1,
		bailianModel: "decider", qwenRef: "reference", cascadeQwenModel: "escalation", cascadeMin: 0.9}
	if err := run(opt); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PAAS_API_KEY", "")
	opt.replay = true
	if err := run(opt); err != nil {
		t.Fatal(err)
	}
	report, err := os.ReadFile(filepath.Join(dir, "report.md"))
	if err != nil || strings.Count(string(report), "(replay) · 业务 1/1") != 4 {
		t.Fatalf("四组预测应全部命中标注并可离线回放: %v", err)
	}
	for _, name := range []string{"bailian", "qwen", "cascade-bailian"} {
		other := opt
		other.systems = []string{name}
		other.gatewayURL = server.URL + "/other/v1"
		if err := run(other); err == nil || !strings.Contains(err.Error(), "missing or stale cache") {
			t.Errorf("%s 换网关后应拒绝缓存: %v", name, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 4 || calls["decider"] != 2 || calls["baseline"] != 1 || calls["reference"] != 1 || calls["escalation"] != 1 {
		t.Fatalf("网关收到的实际模型和调用数错误: %v", calls)
	}
}

func TestOnePaaSRoutingRejectsUnusableConfig(t *testing.T) {
	t.Setenv("PAAS_API_KEY", "")
	for _, address := range []string{"", "http://example.test/v1", "https://user@example.test/v1", "https://example.test/api", "https://v1", "https://example.test/?tag=/v1"} {
		err := run(options{systems: []string{"qwen"}, onepaas: true, gatewayURL: address, replay: true})
		if err == nil || !strings.Contains(err.Error(), "PAAS_BASE_URL") {
			t.Errorf("无效地址 %q 得到 %v", address, err)
		}
	}
	if err := run(options{systems: []string{"qwen"}, onepaas: true, gatewayURL: "https://example.test/v1"}); err == nil || !strings.Contains(err.Error(), "PAAS_API_KEY") {
		t.Fatalf("缺少网关凭据应提前报错: %v", err)
	}
}
