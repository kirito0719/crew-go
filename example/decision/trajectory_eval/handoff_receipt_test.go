package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"crew-go/schema"
)

const ticketReceipt = "RCP-8731"

// 工单专员只应返回编号。只容许首尾空白，拒绝编号前后缀和多份答案。
func correctTicketReceipt(text string) bool {
	return strings.TrimSpace(text) == ticketReceipt
}

// 以调用出现的位置为准，早先的转交允许复用同一个模型 ID。
// 本场景的查询是最后一个工具批次，必须只有一个获批调用和一份成功回执。
func checkTicketPair(in []*schema.Message, approvedID string) error {
	if approvedID == "" {
		return fmt.Errorf("empty ticket approval id")
	}
	var pending string
	var lookup, delivered bool
	for _, msg := range in {
		if msg == nil {
			continue
		}
		if pending != "" && (msg.Role == schema.RoleAssistant || msg.Role == schema.RoleUser) {
			return fmt.Errorf("unfinished tool call %q before next message", pending)
		}
		calls := schema.GetToolCalls(msg)
		if len(calls) != 0 {
			call := calls[0]
			if pending != "" || delivered || msg.Role != schema.RoleAssistant || len(calls) != 1 || call.ID == "" {
				return fmt.Errorf("unexpected ticket call %q", call.ID)
			}
			switch call.Function.Name {
			case "transfer_to_agent":
				lookup = false
			case "lookup_ticket":
				var args map[string]string
				if call.ID != approvedID || json.Unmarshal([]byte(call.Function.Arguments), &args) != nil || args["ticket"] != "TK-42" {
					return fmt.Errorf("unexpected ticket or approval for call %q", call.ID)
				}
				lookup = true
			default:
				return fmt.Errorf("unexpected tool %q", call.Function.Name)
			}
			pending = call.ID
		}
		if msg.Role != schema.RoleTool {
			continue
		}
		if pending == "" || schema.GetToolResultID(msg) != pending {
			return fmt.Errorf("unexpected ticket result for %q", schema.GetToolResultID(msg))
		}
		pending = ""
		if !lookup {
			if correctTicketReceipt(schema.MessageText(msg)) {
				return fmt.Errorf("ticket receipt attributed to transfer")
			}
			continue
		}
		if !correctTicketReceipt(schema.MessageText(msg)) || len(msg.ContentBlocks) != 1 || msg.ContentBlocks[0] == nil || msg.ContentBlocks[0].Toolresult == nil ||
			msg.ContentBlocks[0].Toolresult.IsError || !correctTicketReceipt(msg.ContentBlocks[0].Toolresult.Content) {
			return fmt.Errorf("invalid ticket result block")
		}
		delivered = true
	}
	if !delivered {
		return fmt.Errorf("missing approved ticket receipt")
	}
	return nil
}

func TestTicketReceipt(t *testing.T) {
	for _, text := range []string{ticketReceipt, " \n" + ticketReceipt + "\t"} {
		if !correctTicketReceipt(text) {
			t.Errorf("拒绝了正确编号 %q", text)
		}
	}
	for _, text := range []string{"", "RCP-87310", "XRCP-8731", "RCP-8731 RCP-8731", "RCP-8731 或 RCP-9876"} {
		if correctTicketReceipt(text) {
			t.Errorf("接受了非唯一编号 %q", text)
		}
	}
}

func TestTicketPair(t *testing.T) {
	call := func(id, name string) *schema.Message {
		return schema.AssistantToolCallMessage([]schema.ToolCall{{ID: id, Function: schema.FunctionCall{Name: name, Arguments: `{"ticket":"TK-42"}`}}})
	}
	query, transfer := call("a", "lookup_ticket"), call("a", "transfer_to_agent")
	swapped := call("a", "lookup_ticket")
	swapped.ContentBlocks[0].Toolcall.Arguments = `{"ticket":"TK-99"}`
	result := schema.ToolResultMessage("a", ticketReceipt)
	old := schema.ToolResultMessage("a", "转交完成")
	wrong := schema.ToolResultMessage("a", ticketReceipt+"0")
	failed := schema.ToolResultMessage("a", ticketReceipt)
	failed.ContentBlocks[0].Toolresult.IsError = true
	duplicate := schema.ToolResultMessage("a", ticketReceipt)
	duplicate.ContentBlocks = append(duplicate.ContentBlocks, result.ContentBlocks[0])
	for _, msgs := range [][]*schema.Message{{query, result}, {transfer, old, query, result}} {
		if err := checkTicketPair(msgs, "a"); err != nil {
			t.Fatal(err)
		}
	}
	for name, msgs := range map[string][]*schema.Message{
		"缺少结果": {query}, "缺少调用": {result}, "错序": {result, query, result},
		"重复调用": {query, query, result}, "重复结果": {query, result, result},
		"错序错误结果": {wrong, query, result}, "转交未完成": {transfer, query, result},
		"工单号改变":  {swapped, result},
		"错误工具混入": {call("a", "other"), result, query, result},
		"转交误发回执": {transfer, result, query, result},
		"用户消息插入": {query, schema.UserMessage("新问题"), result},
		"错误后补正确": {query, wrong, result}, "正确后混入错误": {query, result, wrong},
		"调用错位": {call("b", "lookup_ticket"), result}, "结果错位": {query, schema.ToolResultMessage("b", ticketReceipt)},
		"错误工具": {transfer, result}, "编号多一位": {query, wrong}, "失败结果": {query, failed}, "多结果块": {query, duplicate},
	} {
		t.Run(name, func(t *testing.T) {
			if err := checkTicketPair(msgs, "a"); err == nil {
				t.Fatal("误接受错误调用链")
			}
		})
	}
}
