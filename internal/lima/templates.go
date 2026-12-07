package lima

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Template entries in the README look like:
//
//   - [`ubuntu-26.04`](./ubuntu-26.04.yaml), `ubuntu-lts`: Ubuntu 26.04 (Resolute Raccoon)
//   - [`default`](./default.yaml) (⭐Ubuntu, with containerd/nerdctl)
//
// Group 1 is the template name, group 2 the comma-separated aliases, group 3 the description.
var (
	readmeEntryRE = regexp.MustCompile("^- \\[`([^`]+)`\\]\\([^)]*\\)((?:, `[^`]+`)*)[:,]?\\s*(.*)$")
	readmeAliasRE = regexp.MustCompile("`([^`]+)`")
	// Of a Markdown link [text](address) only the text is kept.
	markdownLinkRE = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
)

type templateInfo struct {
	category    string
	description string
	recommended bool
}

// describeTemplates adds a category and a description to the templates from the README that
// Lima ships with them. The README is a nice-to-have: when it cannot be read or its format has
// changed, the templates still work, only without a description.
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

// templateDirs works out the template root directories from the locations of the template
// files: a location without "<template name>.yaml" is the root.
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

// parseTemplateReadme parses the template list of the README: subheadings are categories,
// list items are templates with their descriptions.
func parseTemplateReadme(text string) map[string]templateInfo {
	infos := map[string]templateInfo{}
	category := ""
	inList := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "## "):
			// Only the "Template list" section is the template list; later sections such as "Tier" are
			// not.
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
	// The description on the line of default is wrapped in parentheses as a whole.
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}
