package tutorial_test

import (
	"crew-go/agent_v2"
	"crew-go/model"
)

// ──────────────────────────────────────────────────────────────────
// 6. HandoffAgent（进阶）— 医院分诊流程（模型 B：transfer_to_agent 工具自主转交）
//
// **模型 B**（doc/v2/handoff.md）：sub-agent 配 WithHandoffTransfer() 后，LLM 调
// transfer_to_agent({agent_name}) 工具自主发起转交 → return-direct 短路当前 agent →
// 控制权转移给目标 agent 接管。替代 v1 文本 "HANDOFF: x" / v2 早期 annotation-only
// （纯 LLM 无法产生 annotation，不可用）方案——本测试真实 LLM 端到端验证转交链。
//
// 转交链：reception（前台）→ triage（分诊）→ 科室（emergency/internal_medicine/
// orthopedics）。reception/triage 配 transfer 工具（能转交）；科室是终点（不配）。
// ──────────────────────────────────────────────────────────────────

func newHospitalTriage(modelFor func(name string) model.ChatModel) *agent_v2.HandoffAgent {
	// 两轮可调用转交工具，允许一次重选。预算耗尽时框架另给一轮禁用工具的收尾。
	reception := agent_v2.NewBasicAgent(
		agent_v2.WithName("reception"),
		agent_v2.WithSystemPrompt(
			"你是医院前台。患者描述任何身体症状时，必须调用 transfer_to_agent 工具转给分诊护士"+
				"（参数 agent_name=\"triage\"），不要自己评估病情。仅当患者咨询纯行政事务"+
				"（停车、探视时间等）才直接回答。",
		),
		agent_v2.WithModel(modelFor("reception")),
		agent_v2.WithHandoffTransfer(),
		agent_v2.WithMaxRounds(2),
	)
	triage := agent_v2.NewBasicAgent(
		agent_v2.WithName("triage"),
		agent_v2.WithSystemPrompt(
			"你是分诊护士。评估患者症状紧急程度，调用 transfer_to_agent 工具转给对应科室：\n"+
				"- 胸痛/偏瘫/呼吸困难等急症 → 参数 agent_name=\"emergency\"\n"+
				"- 普通内科症状（发烧、咳嗽等）→ 参数 agent_name=\"internal_medicine\"\n"+
				"- 骨骼/关节问题 → 参数 agent_name=\"orthopedics\"\n"+
				"必须调用工具转交，不要自己处置。",
		),
		agent_v2.WithModel(modelFor("triage")),
		agent_v2.WithHandoffTransfer(),
		agent_v2.WithMaxRounds(2),
	)
	// 科室是转交链终点——不配 transfer 工具，处理完即回复（done）。
	department := func(name, label string) agent_v2.Agent {
		return agent_v2.NewBasicAgent(
			agent_v2.WithName(name),
			agent_v2.WithSystemPrompt("这是模拟分诊。你是"+label+"接待员，只回复“"+label+"已接收”，不提供医疗建议。"),
			agent_v2.WithModel(modelFor(name)),
		)
	}

	// 候选名单同时约束送模的工具参数和实际派发，防止前台绕过分诊。
	return agent_v2.NewHandoffAgent(
		agent_v2.WithHandoffName("hospital_triage"),
		agent_v2.WithHandoffInitial("reception"),
		agent_v2.WithHandoffTargets("reception", "triage"),
		agent_v2.WithHandoffTargets("triage", "emergency", "internal_medicine", "orthopedics"),
		agent_v2.WithHandoffMaxHops(6),
	).
		AddAgent("reception", reception).
		AddAgent("triage", triage).
		AddAgent("emergency", department("emergency", "急诊科")).
		AddAgent("internal_medicine", department("internal_medicine", "内科")).
		AddAgent("orthopedics", department("orthopedics", "骨科"))
}
