// Package skills finds skills: folders holding a SKILL.md that tells the model how to do one kind of task. The model
// is only told each skill's name, description and path; it reads the file with bash when the task calls for it, so a
// skill costs a line of context until used. The person's own ~/.config/larik/skills always load. A project's
// .larik/skills are repository content, which is untrusted input, so they load only from a trusted folder.
package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"larik/internal/agentsmd"
	desktopskill "larik/internal/desktop/skill"
)

const (
	maxSkills   = 100
	maxDescribe = 300
	maxFile     = 64 << 10 // only the top of SKILL.md is read, for its header
)

// Skill is one skill found on disk.
type Skill struct {
	Name, Description, Path string // Path is the SKILL.md file
	Owner                   string // "yours", "project" or "built-in"
}

// Result is the skills to offer, and a project folder with skills that was left out for lack of trust.
type Result struct {
	Skills  []Skill
	Pending string
}

// ProjectDir is where a project keeps its skills.
func ProjectDir(workdir string) string { return filepath.Join(workdir, ".larik", "skills") }

// Load lists the built-in skills, the person's and, if workdir is trusted, the project's. A project skill replaces a
// personal one of the same name, since it is the more specific, and either replaces a built-in one.
func Load(home, workdir string) Result {
	var res Result
	byName := map[string]Skill{}
	for _, s := range builtin(home) {
		byName[s.Name] = s
	}
	for _, s := range scan(filepath.Join(home, "skills"), "yours") {
		byName[s.Name] = s
	}
	if pd := ProjectDir(workdir); isDir(pd) {
		if agentsmd.Trusted(home, workdir) {
			for _, s := range scan(pd, "project") {
				byName[s.Name] = s
			}
		} else {
			res.Pending = pd
		}
	}
	for _, s := range byName {
		res.Skills = append(res.Skills, s)
	}
	sort.Slice(res.Skills, func(i, j int) bool { return res.Skills[i].Name < res.Skills[j].Name })
	if len(res.Skills) > maxSkills {
		res.Skills = res.Skills[:maxSkills]
	}
	return res
}

// builtin are the skills larik ships: larik-desktop, to drive Larik Desktop's panes. The model reads a skill from
// disk, so each is kept up to date under home/builtin-skills; one that cannot be written is left out.
func builtin(home string) []Skill {
	path := filepath.Join(home, "builtin-skills", desktopskill.Name, "SKILL.md")
	text := desktopskill.Text("larik")
	if b, err := os.ReadFile(path); err != nil || string(b) != text {
		if os.MkdirAll(filepath.Dir(path), 0o700) != nil || os.WriteFile(path, []byte(text), 0o600) != nil {
			return nil
		}
	}
	_, desc := parseHeader([]byte(text))
	return []Skill{{Name: desktopskill.Name, Description: desc, Path: path, Owner: "built-in"}}
}

func isDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func scan(dir, owner string) []Skill {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Skill
	for _, e := range ents {
		path := filepath.Join(dir, e.Name(), "SKILL.md")
		// A symlinked folder is followed on purpose: people link a shared skills repository into place.
		if st, err := os.Stat(path); err != nil || st.IsDir() {
			continue
		}
		name, desc := header(path)
		if name == "" {
			name = e.Name()
		}
		if !validName.MatchString(name) {
			continue // the name becomes a slash command, so keep it plain
		}
		if r := []rune(desc); len(r) > maxDescribe {
			desc = string(r[:maxDescribe]) + "…"
		}
		out = append(out, Skill{Name: name, Description: desc, Path: path, Owner: owner})
	}
	return out
}

// header reads name and description from the "---" block at the top of the file. Values may be quoted, or continue on
// indented lines after "key: >" or "key: |".
func header(path string) (name, desc string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	buf := make([]byte, maxFile)
	n, _ := f.Read(buf)
	return parseHeader(buf[:n])
}

func parseHeader(content []byte) (string, string) {
	lines := strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", firstParagraph(lines)
	}
	vals, key := map[string]string{}, ""
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "---" {
			break
		}
		if strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t") {
			if key != "" {
				vals[key] = strings.TrimSpace(vals[key] + " " + strings.TrimSpace(l))
			}
			continue
		}
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if v == ">" || v == "|" || v == ">-" || v == "|-" {
			v = ""
		}
		vals[key] = strings.Trim(v, `"'`)
	}
	return vals["name"], vals["description"]
}

// firstParagraph is the description of a skill with no header: its first line of prose.
func firstParagraph(lines []string) string {
	for _, l := range lines {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#"))
		if l != "" {
			return l
		}
	}
	return ""
}

// Note is the block added to the first message.
func Note(list []Skill) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<skills>\nSkills are folders of instructions for particular kinds of task. When a task matches one, " +
		"read its SKILL.md with bash first; the folder may hold scripts and references it mentions.\n")
	for _, s := range list {
		fmt.Fprintf(&b, "- %s: %s (%s)\n", s.Name, s.Description, s.Path)
	}
	b.WriteString("</skills>")
	return b.String()
}

// ValidateContent checks editable skill metadata without executing instructions.
func ValidateContent(folder string, content []byte) error {
	if len(content) > maxFile {
		return fmt.Errorf("Skill files must fit within %d bytes", maxFile)
	}
	name, desc := parseHeader(content)
	if name == "" {
		name = folder
	}
	if !validName.MatchString(name) {
		return fmt.Errorf("Skill name must use lowercase letters, digits, hyphens or underscores (1–64 characters)")
	}
	if desc == "" {
		return fmt.Errorf("Add a description explaining when this skill should be used")
	}
	return nil
}
