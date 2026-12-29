package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	left := write("left", `{"status":1,"task_id":"secret"}`)
	right := write("right", `{"status":4,"task_id":"other"}`)
	var out bytes.Buffer
	if err := run([]string{left, right}, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "secret") || !strings.Contains(out.String(), `"task_id"`) || !strings.Contains(out.String(), `"resuming"`) {
		t.Fatal("wrong diff")
	}
	for _, bad := range []string{"null", "{}{}", `{"secret":true}`, `{"status":"secret"}`, "!"} {
		out.Reset()
		if err := run([]string{left, write("bad", bad)}, &out); err == nil || strings.Contains(err.Error(), "secret") || out.Len() != 0 {
			t.Fatal("invalid snapshot accepted or leaked")
		}
	}
}
