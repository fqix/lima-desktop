package lima

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// README 里的模板条目形如：
//
//   - [`ubuntu-26.04`](./ubuntu-26.04.yaml), `ubuntu-lts`: Ubuntu 26.04 (Resolute Raccoon)
//   - [`default`](./default.yaml) (⭐Ubuntu, with containerd/nerdctl)
//
// 第 1 组是模板名，第 2 组是逗号分隔的别名，第 3 组是说明。
var (
	readmeEntryRE = regexp.MustCompile("^- \\[`([^`]+)`\\]\\([^)]*\\)((?:, `[^`]+`)*)[:,]?\\s*(.*)$")
	readmeAliasRE = regexp.MustCompile("`([^`]+)`")
	// Markdown 链接 [文字](地址) 只保留文字。
	markdownLinkRE = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
)

type templateInfo struct {
	category    string
	description string
	recommended bool
}

// describeTemplates 用 Lima 随模板附带的 README 给模板补上分类和说明。
// README 只是锦上添花：读不到或格式变了，模板照样可用，只是没有说明。
func describeTemplates(templates []Template) {
	infos := map[string]templateInfo{}
	for _, dir := range templateDirs(templates) {
		data, err := os.ReadFile(filepath.Join(dir, "README.md"))
		if err != nil {
			continue
		}
		for name, info := range parseTemplateReadme(string(data)) {
			if _, exists := infos[name]; !exists {
				infos[name] = info
			}
		}
	}
	for i, t := range templates {
		if info, ok := infos[t.Name]; ok {
			templates[i].Category = info.category
			templates[i].Description = info.description
			templates[i].Recommended = info.recommended
		}
	}
}

// templateDirs 从模板文件的位置反推出模板根目录：位置去掉 "<模板名>.yaml" 就是根目录。
func templateDirs(templates []Template) []string {
	seen := map[string]bool{}
	var dirs []string
	for _, t := range templates {
		suffix := filepath.FromSlash(t.Name) + ".yaml"
		root, ok := strings.CutSuffix(t.Location, suffix)
		if !ok || root == "" {
			continue
		}
		root = filepath.Clean(root)
		if !seen[root] {
			seen[root] = true
			dirs = append(dirs, root)
		}
	}
	return dirs
}

// parseTemplateReadme 解析 README 的模板列表：小标题是分类，列表项是模板及其说明。
func parseTemplateReadme(text string) map[string]templateInfo {
	infos := map[string]templateInfo{}
	category := ""
	inList := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "## "):
			// 只有 "Template list" 这一节是模板列表，后面的 "Tier" 等章节不是。
			inList = strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(line, "## ")), "Template list")
			category = ""
			continue
		case strings.HasPrefix(line, "###"):
			category = strings.TrimSpace(strings.TrimLeft(line, "#"))
			continue
		}
		if !inList {
			continue
		}
		match := readmeEntryRE.FindStringSubmatch(line)
		if match == nil {
			continue
		}

		description := match[3]
		info := templateInfo{
			category:    category,
			recommended: strings.Contains(description, "⭐"),
		}
		info.description = cleanDescription(description)

		infos[match[1]] = info
		for _, alias := range readmeAliasRE.FindAllStringSubmatch(match[2], -1) {
			infos[alias[1]] = info
		}
	}
	return infos
}

func cleanDescription(s string) string {
	s = markdownLinkRE.ReplaceAllString(s, "$1")
	s = strings.NewReplacer("⭐", "", "☆", "").Replace(s)
	s = strings.TrimSpace(s)
	// default 那一行的说明整个包在括号里。
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}
