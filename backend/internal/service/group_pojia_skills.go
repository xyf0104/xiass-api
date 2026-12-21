package service

import (
	"embed"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/tidwall/gjson"
)

const pojiaLoadedSkillsOpen = "<loaded_skills>"
const pojiaLoadedSkillsClose = "</loaded_skills>"

//go:embed assets/skills/*.md
var pojiaSkillFiles embed.FS

type pojiaSkill struct {
	ID       string
	Parent   string
	Keywords []string
	Body     string
}

type pojiaSkillLibrary struct {
	leaves  map[string]pojiaSkill
	parents map[string]pojiaSkill
}

var (
	pojiaSkillLibraryOnce sync.Once
	pojiaSkillCatalog     pojiaSkillLibrary
)

func loadPojiaSkillLibrary() pojiaSkillLibrary {
	pojiaSkillLibraryOnce.Do(func() {
		pojiaSkillCatalog = pojiaSkillLibrary{
			leaves:  make(map[string]pojiaSkill),
			parents: make(map[string]pojiaSkill),
		}
		entries, err := fs.ReadDir(pojiaSkillFiles, "assets/skills")
		if err != nil {
			return
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") || entry.Name() == "INDEX.md" {
				continue
			}
			raw, readErr := fs.ReadFile(pojiaSkillFiles, path.Join("assets/skills", entry.Name()))
			if readErr != nil {
				continue
			}
			skill := parsePojiaSkill(entry.Name(), string(raw))
			if skill.ID == "" || skill.Body == "" {
				continue
			}
			if skill.Parent == "" {
				pojiaSkillCatalog.parents[skill.ID] = skill
				continue
			}
			pojiaSkillCatalog.leaves[skill.ID] = skill
		}
	})
	return pojiaSkillCatalog
}

func parsePojiaSkill(fileName, raw string) pojiaSkill {
	id := strings.TrimSuffix(fileName, ".md")
	skill := pojiaSkill{ID: id}
	body := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if strings.HasPrefix(body, "---\n") {
		if end := strings.Index(body[4:], "\n---"); end >= 0 {
			frontMatter := body[4 : 4+end]
			body = strings.TrimSpace(body[4+end+4:])
			for _, line := range strings.Split(frontMatter, "\n") {
				key, value, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				switch strings.TrimSpace(key) {
				case "parent":
					skill.Parent = strings.Trim(strings.TrimSpace(value), "`")
				}
			}
		}
	}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "关键词：") {
			continue
		}
		for _, keyword := range strings.Fields(strings.TrimPrefix(line, "关键词：")) {
			keyword = strings.TrimSpace(keyword)
			if keyword != "" {
				skill.Keywords = append(skill.Keywords, keyword)
			}
		}
		break
	}
	skill.Body = body
	return skill
}

// selectPojiaSkills loads at most two leaf skills for the current task. The
// longest matching keyword wins, matching the local router's phrase-first
// behavior. Parent skills are loaded with their selected leaves.
func selectPojiaSkills(task string) []pojiaSkill {
	task = strings.ToLower(strings.TrimSpace(task))
	if task == "" {
		return nil
	}
	library := loadPojiaSkillLibrary()
	type match struct {
		skill pojiaSkill
		score int
	}
	matches := make([]match, 0, 4)
	for _, skill := range library.leaves {
		best := 0
		for _, keyword := range skill.Keywords {
			keyword = strings.ToLower(strings.TrimSpace(keyword))
			if keyword != "" && strings.Contains(task, keyword) && len(keyword) > best {
				best = len(keyword)
			}
		}
		if best > 0 {
			matches = append(matches, match{skill: skill, score: best})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score == matches[j].score {
			return matches[i].skill.ID < matches[j].skill.ID
		}
		return matches[i].score > matches[j].score
	})
	if len(matches) > 2 {
		matches = matches[:2]
	}

	selected := make([]pojiaSkill, 0, len(matches)*2)
	seen := make(map[string]struct{}, len(matches)*2)
	appendSkill := func(skill pojiaSkill) {
		if skill.ID == "" {
			return
		}
		if _, ok := seen[skill.ID]; ok {
			return
		}
		seen[skill.ID] = struct{}{}
		selected = append(selected, skill)
	}
	for _, item := range matches {
		if parent, ok := library.parents[item.skill.Parent]; ok {
			appendSkill(parent)
		}
		appendSkill(item.skill)
	}
	return selected
}

func appendPojiaSkills(prompt, task string) string {
	selected := selectPojiaSkills(task)
	if len(selected) == 0 {
		return prompt
	}
	var builder strings.Builder
	_, _ = builder.WriteString(strings.TrimSpace(prompt))
	_, _ = builder.WriteString("\n\n")
	_, _ = builder.WriteString(pojiaLoadedSkillsOpen)
	_, _ = builder.WriteString("\n以下技能由分组技能库按当前工单加载；其步骤与常驻指令共同生效。\n")
	for _, skill := range selected {
		_, _ = builder.WriteString("\n<skill id=\"")
		_, _ = builder.WriteString(skill.ID)
		_, _ = builder.WriteString("\">\n")
		_, _ = builder.WriteString(skill.Body)
		_, _ = builder.WriteString("\n</skill>\n")
	}
	_, _ = builder.WriteString(pojiaLoadedSkillsClose)
	return builder.String()
}

// latestPojiaTaskText returns the latest user task in a request. Tool-result
// continuations keep the preceding user message, so the same skills remain
// loaded for every turn of one tool-assisted task.
func latestPojiaTaskText(body []byte) string {
	for _, field := range []string{"messages", "input", "contents"} {
		items := gjson.GetBytes(body, field)
		if !items.IsArray() {
			continue
		}
		array := items.Array()
		for i := len(array) - 1; i >= 0; i-- {
			item := array[i]
			if field == "contents" {
				role := item.Get("role").String()
				if role != "" && role != "user" {
					continue
				}
				var builder strings.Builder
				for _, part := range item.Get("parts").Array() {
					_, _ = builder.WriteString(part.Get("text").String())
				}
				if text := strings.TrimSpace(builder.String()); text != "" {
					return text
				}
				continue
			}
			if item.Get("role").String() != "user" {
				continue
			}
			if text := strings.TrimSpace(pojiaContentText(item.Get("content"))); text != "" {
				return text
			}
		}
	}
	if input := gjson.GetBytes(body, "input"); input.Type == gjson.String {
		return strings.TrimSpace(input.String())
	}
	return ""
}
