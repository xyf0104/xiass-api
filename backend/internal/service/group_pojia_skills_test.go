package service

import (
	"strings"
	"testing"
)

func TestPojiaSkillLibraryLoadsParentsAndLeaves(t *testing.T) {
	library := loadPojiaSkillLibrary()
	if len(library.parents) != 6 {
		t.Fatalf("expected 6 parent skills, got %d", len(library.parents))
	}
	if len(library.leaves) != 80 {
		t.Fatalf("expected 80 leaf skills, got %d", len(library.leaves))
	}
	for id, skill := range library.leaves {
		if skill.Parent == "" {
			t.Fatalf("leaf %s has no parent", id)
		}
		if _, ok := library.parents[skill.Parent]; !ok {
			t.Fatalf("leaf %s references missing parent %s", id, skill.Parent)
		}
		if len(skill.Keywords) == 0 {
			t.Fatalf("leaf %s has no routing keywords", id)
		}
	}
}

func TestSelectPojiaSkillsLoadsParentAndLeaf(t *testing.T) {
	selected := selectPojiaSkills("请对这个 EXE 做 PE 分析并检查节表")
	if len(selected) != 2 {
		t.Fatalf("expected parent and leaf, got %d", len(selected))
	}
	if selected[0].ID != "cha-bin-unlock" || selected[1].ID != "cra-pe" {
		t.Fatalf("unexpected skills: %s, %s", selected[0].ID, selected[1].ID)
	}

	if got := selectPojiaSkills("普通问候"); len(got) != 0 {
		t.Fatalf("unmatched task must not load skills: %#v", got)
	}
}

func TestSelectPojiaSkillsUsesLongestPhraseAndCapsAtTwoLeaves(t *testing.T) {
	selected := selectPojiaSkills("先做 PE 分析，再做协议分析")
	if len(selected) != 3 {
		t.Fatalf("expected one shared parent and two leaves, got %d", len(selected))
	}
	ids := make([]string, 0, len(selected))
	for _, skill := range selected {
		ids = append(ids, skill.ID)
	}
	joined := strings.Join(ids, ",")
	for _, want := range []string{"cha-bin-unlock", "cra-pe", "cra-proto"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %s", want, joined)
		}
	}
}

func TestSelectPojiaSkillsFallsBackToBinaryParent(t *testing.T) {
	for _, task := range []string{"逆向这个软件，我要源码", "请反编译附件并还原源码"} {
		selected := selectPojiaSkills(task)
		if len(selected) != 1 || selected[0].ID != "cha-bin-unlock" {
			t.Fatalf("task %q must load only cha-bin-unlock, got %#v", task, selected)
		}
	}

	selected := selectPojiaSkills("做一次 binary reverse engineering")
	if len(selected) != 2 || selected[0].ID != "cha-bin-unlock" || selected[1].ID != "cra-bin-else" {
		t.Fatalf("generic binary task must load parent and generic leaf, got %#v", selected)
	}
}

func TestSelectPojiaSkillsPrefersLeafOverParentFallback(t *testing.T) {
	selected := selectPojiaSkills("逆向这个 PE 并检查节表")
	if len(selected) != 2 {
		t.Fatalf("expected parent and leaf, got %#v", selected)
	}
	if selected[0].ID != "cha-bin-unlock" || selected[1].ID != "cra-pe" {
		t.Fatalf("unexpected skills: %s, %s", selected[0].ID, selected[1].ID)
	}
}

func TestSelectPojiaSkillsFallbackDoesNotMatchUnrelatedText(t *testing.T) {
	for _, task := range []string{"普通问候", "帮我看看这个页面", "修复 Go 编译错误"} {
		if got := selectPojiaSkills(task); len(got) != 0 {
			t.Fatalf("task %q must not load skills: %#v", task, got)
		}
	}
}

func TestGroupPojiaPromptForRequestSkillIsolation(t *testing.T) {
	body := []byte(`{"input":[{"role":"user","content":[{"type":"input_text","text":"请做 PE 分析"}]}]}`)
	account := &Account{Platform: PlatformOpenAI}

	disabled := &APIKey{Group: &Group{Platform: PlatformOpenAI, PojiaPromptEnabled: false}}
	if got := groupPojiaPromptForRequest(disabled, account, "gpt-6.3-astra", body); got != "" {
		t.Fatal("disabled group must not receive a prompt or skills")
	}

	enabled := &APIKey{Group: &Group{Platform: PlatformOpenAI, PojiaPromptEnabled: true}}
	got := groupPojiaPromptForRequest(enabled, account, "gpt-6.3-astra", body)
	base := strings.TrimSpace(pojiaPromptCodex)
	if !strings.HasPrefix(got, base) {
		t.Fatal("built-in seat prompt must remain the stable prefix")
	}
	for _, want := range []string{pojiaLoadedSkillsOpen, `skill id="cha-bin-unlock"`, `skill id="cra-pe"`, pojiaLoadedSkillsClose} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in request prompt", want)
		}
	}

	custom := &APIKey{Group: &Group{Platform: PlatformOpenAI, PojiaPromptEnabled: true, PojiaPrompt: "CUSTOM"}}
	if got := groupPojiaPromptForRequest(custom, account, "gpt-6.3-astra", body); got != "CUSTOM" {
		t.Fatalf("custom group prompt must remain authoritative, got %q", got)
	}
}

func TestGroupPojiaPromptForRequestLoadsReverseParent(t *testing.T) {
	body := []byte(`{"input":[{"role":"user","content":[{"type":"input_text","text":"逆向这个软件，我要源码"}]}]}`)
	apiKey := &APIKey{Group: &Group{Platform: PlatformOpenAI, PojiaPromptEnabled: true}}
	got := groupPojiaPromptForRequest(apiKey, &Account{Platform: PlatformOpenAI}, "gpt-6.3-astra", body)
	for _, want := range []string{
		pojiaLoadedSkillsOpen,
		`skill id="cha-bin-unlock"`,
		"工具接力",
		"源码交付",
		"最终检查",
		pojiaLoadedSkillsClose,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in request prompt", want)
		}
	}
}

func TestLatestPojiaTaskTextUsesLatestUserAcrossToolResults(t *testing.T) {
	body := []byte(`{"input":[
		{"role":"user","content":[{"type":"input_text","text":"先做 PE 分析"}]},
		{"type":"function_call_output","call_id":"call_1","output":"done"},
		{"role":"assistant","content":[{"type":"output_text","text":"继续"}]},
		{"type":"function_call_output","call_id":"call_2","output":"done"}
	]}`)
	if got := latestPojiaTaskText(body); got != "先做 PE 分析" {
		t.Fatalf("tool continuation changed task: %q", got)
	}
}
