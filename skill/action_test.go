package skill_test

import (
	"context"
	"testing"

	"crew-go/skill"
)

func mkSkill(t *testing.T, root, name string) {
	t.Helper()
	writeSkill(t, root, name, "---\nname: "+name+"\ndescription: test skill\n---\nbody\n")
}

// TestRunSkillAction_GoFunc：注册 go-func action → RunSkillAction 进程内调 → 拿结果；
// ListSkillActions 含注册的 action。
func TestRunSkillAction_GoFunc(t *testing.T) {
	root := t.TempDir()
	mkSkill(t, root, "calc")
	box, err := skill.NewDefaultSkillBox(root,
		skill.WithSkillActionFunc("calc", skill.SkillActionDescriptor{Name: "add", Description: "加法"},
			func(_ context.Context, args map[string]any) (*skill.SkillExecutionResult, error) {
				return &skill.SkillExecutionResult{Success: true, Output: "x=" + args["x"].(string)}, nil
			}))
	if err != nil {
		t.Fatalf("new box: %v", err)
	}
	res, err := box.RunSkillAction(context.Background(), "calc", "add", map[string]any{"x": "42"})
	if err != nil {
		t.Fatalf("RunSkillAction: %v", err)
	}
	if !res.Success || res.Output != "x=42" {
		t.Errorf("go action 结果错: %+v", res)
	}
	acts := box.ListSkillActions("calc")
	if len(acts) != 1 || acts[0].Name != "add" || acts[0].Runtime != "go" {
		t.Errorf("ListSkillActions 应含 add(go), 实际 %+v", acts)
	}
}

func TestRunSkillAction_ReplacementPublishesOneDeclarationAndFunction(t *testing.T) {
	root := t.TempDir()
	mkSkill(t, root, "calc")
	register := func(name, version string) skill.SkillBoxOption {
		return skill.WithSkillActionFunc("calc", skill.SkillActionDescriptor{
			Name: name, Description: version, ArgumentsSchema: map[string]any{"title": version},
		}, func(context.Context, map[string]any) (*skill.SkillExecutionResult, error) {
			return &skill.SkillExecutionResult{Success: true, Output: version}, nil
		})
	}
	box, err := skill.NewDefaultSkillBox(root, skill.WithHotReload(true), register("add", "v1"), register("other", "sibling"), register("add", "v2"))
	if err != nil {
		t.Fatal(err)
	}
	view, revision := box.Snapshot()
	onlyNew, err := skill.NewDefaultSkillBox(root, skill.WithHotReload(true), register("add", "v2"), register("other", "sibling"))
	if err != nil {
		t.Fatal(err)
	}
	_, wantRevision := onlyNew.Snapshot()
	list := view.ListSkillActions("calc")
	got, err := view.RunSkillAction(t.Context(), "calc", "add", nil)
	if err != nil || got == nil || got.Output != "v2" || len(list) != 2 || list[1].Name != "other" ||
		list[0].Name != "add" || list[0].Description != got.Output || list[0].ArgumentsSchema["title"] != got.Output ||
		revision == "" || revision != wantRevision {
		t.Fatalf("目录、执行和版本不一致，声明 %v，结果 %v，错误 %v，版本 %q，预期 %q", list, got, err, revision, wantRevision)
	}
}
