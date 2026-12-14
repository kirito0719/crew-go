package schema

import (
	"encoding/json"
	"fmt"
	"strings"

	"crew-go/modules/common"
)

// ToolInfo 是 modules/common.ToolInfo 的别名。
type ToolInfo = common.ToolInfo

// ToolCall 表示模型请求的工具调用。
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"` // 始终为 "function"
	Function FunctionCall `json:"function"`
}

// FunctionCall 保存函数名和 JSON 编码的参数。
type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON 字符串
}

// ParseArguments 解码单个 JSON 对象。数字原样保留为 json.Number，
// 包括嵌套对象和数组中的数值，避免审批和执行看到不同的订单号。
func (fc *FunctionCall) ParseArguments() (map[string]any, error) {
	if fc == nil {
		return nil, fmt.Errorf("missing function call")
	}
	dec := json.NewDecoder(strings.NewReader(fc.Arguments))
	dec.UseNumber()
	var args map[string]any
	if err := dec.Decode(&args); err != nil {
		return nil, err
	}
	if args == nil {
		return nil, fmt.Errorf("工具参数应为 JSON 对象，收到 null")
	}
	if strings.Trim(fc.Arguments[dec.InputOffset():], " \r\n\t") != "" {
		return nil, fmt.Errorf("unexpected data after tool arguments")
	}
	return args, nil
}

// ToolChoice 控制模型如何选择工具。
type ToolChoice string

const (
	ToolChoiceAuto     ToolChoice = "auto"
	ToolChoiceNone     ToolChoice = "none"
	ToolChoiceRequired ToolChoice = "required"
)
