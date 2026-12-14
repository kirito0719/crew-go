package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// predictionPath 单独寻址每条预测。输入指纹含系统配置和全部模型，条件和轮次进一步隔离观测。
func predictionPath(dir string, jb job, id, hash string) string {
	identity := fmt.Sprintf("%q/%q/%d/%q/%q", jb.sys.key(), jb.cond.Name, jb.pass, id, hash)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
	return filepath.Join(dir, "predictions", digest[:2], digest+".jsonl")
}

func readPrediction(path, id, hash string) (record, bool, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return record{}, false, nil
	}
	if err != nil {
		return record{}, false, fmt.Errorf("read prediction: %w", err)
	}
	var rec record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return record{}, false, fmt.Errorf("decode prediction %s: %w", path, err)
	}
	if rec.ID != id || rec.InputHash != hash {
		return record{}, false, fmt.Errorf("unexpected prediction identity in %s", path)
	}
	return rec, true, nil
}

func savePrediction(dir string, jb job, rec record, inputs ...string) error {
	path := predictionPath(dir, jb, rec.ID, rec.InputHash)
	raw, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encode prediction %q: %w", rec.ID, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create prediction directory: %w", err)
	}
	return writeAtomic(path, append(raw, '\n'), inputs...)
}

// artifactMode 按实际文件身份检查。输入可能通过多层软链接或硬链接指向产物。
func artifactMode(path string, inputs ...string) (os.FileMode, error) {
	dst, err := os.Stat(path)
	if os.IsNotExist(err) {
		return 0o644, nil
	}
	if err != nil {
		return 0, fmt.Errorf("stat %s: %w", path, err)
	}
	for _, input := range inputs {
		if input == "" {
			continue
		}
		src, err := os.Stat(input)
		if err != nil {
			return 0, fmt.Errorf("stat input %s: %w", input, err)
		}
		if os.SameFile(src, dst) {
			return 0, fmt.Errorf("output %s conflicts with input %s", path, input)
		}
	}
	return dst.Mode().Perm(), nil
}

// writeAtomic 让并发读者只看到写完的文件，临时文件由本次写入独占。
func writeAtomic(path string, data []byte, inputs ...string) error {
	mode, err := artifactMode(path, inputs...)
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), ".routing-eval-"+rand.Text())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("create temporary file for %s: %w", path, err)
	}
	defer os.Remove(tmp) // 改名成功后临时路径已消失；失败时尽力清理。
	if _, err := f.Write(data); err != nil {
		_ = f.Close() // 保留首次写入错误。
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close temporary file for %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("publish %s: %w", path, err)
	}
	return nil
}

// loadLegacyCache 读取旧版按执行单元汇总的 JSONL，调用方逐条验证输入指纹。
func loadLegacyCache(dir string, jb job) (map[string]record, error) {
	name := strings.NewReplacer(":", "_", "/", "_", " ", "_").Replace(jb.sys.key()) + "__" + jb.cond.Name
	if jb.pass > 1 {
		name += fmt.Sprintf("__pass%d", jb.pass)
	}
	name += ".jsonl"
	if filepath.Base(name) != name || !filepath.IsLocal(name) || strings.ContainsRune(name, 0) {
		return nil, nil
	}
	// Windows 上带 > 的级联名称等无法生成旧文件。
	if runtime.GOOS == "windows" && strings.ContainsAny(name, `<>:"|?*`) {
		return nil, nil
	}
	path := filepath.Join(dir, name)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) || errors.Is(err, syscall.ENAMETOOLONG) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read cache %s: %w", path, err)
	}
	out := make(map[string]record)
	for i, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec record
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return nil, fmt.Errorf("cache %s line %d: %w", path, i+1, err)
		}
		out[rec.ID] = rec
	}
	return out, nil
}
