package compose_v2

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
)

// CheckpointSummary 只包含结构和计数。Bytes 是完整 JSON 字节数，
// CallerResult 表示本槽有子调用回执字段。Transfers 和 ClearedTransfers
// 统计父节点持有的交接记录数，以及其中已标记清理完成的数量。
type CheckpointSummary struct {
	Status           string           `json:"status"`
	StatusCode       CheckpointStatus `json:"status_code"`
	SchemaVersion    int              `json:"schema_version"`
	Bytes            int              `json:"bytes"`
	Pending          int              `json:"pending"`
	Completed        int              `json:"completed"`
	ConsumedAnswers  int              `json:"consumed_answers"`
	CallerResult     bool             `json:"caller_result"`
	Transfers        int              `json:"transfers"`
	ClearedTransfers int              `json:"cleared_transfers"`
}

// CheckpointChange 描述一个变化的存档字段。对象只统计新增、删除和改写的键数，
// 数组只报告第一个不同的位置（从零计，追加或截短时等于共同前缀长度）。
// 标量只报告字段名。字段名来自存档协议，不包含业务键名。
type CheckpointChange struct {
	Field      string `json:"field"`
	Added      int    `json:"added,omitempty"`
	Removed    int    `json:"removed,omitempty"`
	Modified   int    `json:"modified,omitempty"`
	FirstIndex *int   `json:"first_index,omitempty"`
}

// CheckpointDiff 按协议字段名排序，Changes 为空表示没有检测到字段变化。
type CheckpointDiff struct {
	Before  CheckpointSummary  `json:"before"`
	After   CheckpointSummary  `json:"after"`
	Changes []CheckpointChange `json:"changes"`
}

// DiffCheckpoints 比较两个非空存档的序列化内容，忽略对象键序，保留数组顺序
// 和数值字面量。单独列出 caller.result。仅供诊断，不用于授权、领取或条件删档。
// 结果不含标识符、问题、消息、回执正文和密钥，仍可能透露规模和进度。
func DiffCheckpoints(before, after *Checkpoint) (CheckpointDiff, error) {
	left, a, err := checkpointFields(before)
	if err != nil {
		return CheckpointDiff{}, err
	}
	right, b, err := checkpointFields(after)
	if err != nil {
		return CheckpointDiff{}, err
	}
	result := CheckpointDiff{Before: a, After: b, Changes: []CheckpointChange{}}
	keys := slices.AppendSeq(slices.Collect(maps.Keys(left)), maps.Keys(right))
	slices.Sort(keys)
	for _, name := range slices.Compact(keys) {
		x, existsX := left[name]
		y, existsY := right[name]
		if existsX == existsY && reflect.DeepEqual(x, y) {
			continue
		}
		change := CheckpointChange{Field: name}
		xMap, _ := x.(map[string]any)
		yMap, _ := y.(map[string]any)
		for k, v := range xMap {
			if next, ok := yMap[k]; !ok {
				change.Removed++
			} else if !reflect.DeepEqual(v, next) {
				change.Modified++
			}
		}
		for k := range yMap {
			if _, ok := xMap[k]; !ok {
				change.Added++
			}
		}
		xList, _ := x.([]any)
		yList, _ := y.([]any)
		if xList != nil || yList != nil {
			i := 0
			for i < min(len(xList), len(yList)) && reflect.DeepEqual(xList[i], yList[i]) {
				i++
			}
			change.FirstIndex = &i
		}
		result.Changes = append(result.Changes, change)
	}
	return result, nil
}

func checkpointFields(cp *Checkpoint) (map[string]any, CheckpointSummary, error) {
	data, err := MarshalCheckpoint(cp)
	if err != nil {
		// 编码器错误可能带出非法 JSON 原文。
		return nil, CheckpointSummary{}, errors.New("cannot encode checkpoint for comparison")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var fields map[string]any
	if err := dec.Decode(&fields); err != nil {
		return nil, CheckpointSummary{}, errors.New("cannot decode checkpoint for comparison")
	}
	if caller, ok := fields["caller"].(map[string]any); ok {
		if result, ok := caller["result"]; ok {
			fields["caller.result"] = result
			delete(caller, "result")
		}
	}
	_, hasResult := fields["caller.result"]
	summary := CheckpointSummary{
		Status: cp.Status.String(), StatusCode: cp.Status, SchemaVersion: cp.SchemaVer, Bytes: len(data),
		Pending: len(cp.PendingInterrupts), Completed: len(cp.CompletedFrontier),
		ConsumedAnswers: len(cp.ConsumedAnswers), CallerResult: hasResult,
	}
	if cp.Status != CPStatusUnset && summary.Status == CPStatusUnset.String() {
		summary.Status = "unknown"
	}
	for _, value := range cp.NodeStates {
		if value.Type != nestedTransferType {
			continue
		}
		var transfer nestedTransfer
		if err := json.Unmarshal(value.Data, &transfer); err != nil || !transfer.Source.hasNestedResult() || transfer.Source.Caller == nil || len(transfer.Source.Caller.Result) == 0 {
			return nil, CheckpointSummary{}, errors.New("invalid nested checkpoint transfer")
		}
		summary.Transfers++
		if transfer.Cleared {
			summary.ClearedTransfers++
		}
	}
	return fields, summary, nil
}
