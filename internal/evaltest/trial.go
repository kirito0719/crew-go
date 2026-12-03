// Package evaltest 把测试侧实际观测的试验写入 go test -v 日志。
package evaltest

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"

	"crew-go/internal/evalreport"
)

// Log 记录一行可回放的试验。重复实验由调用脚本显式指定轮次，避免把重复导入当作独立运行。
func Log(t *testing.T, r evalreport.Trial) {
	t.Helper()
	r.Run = 1
	if value := os.Getenv("CREW_EVAL_RUN"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			t.Fatalf("invalid CREW_EVAL_RUN %q", value)
		}
		r.Run = n
	}
	r.Source = "fresh"
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("evaluation_trial %s", raw)
}
