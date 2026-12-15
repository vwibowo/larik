package tui

import (
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"larik/internal/permission"
)

// shellApprovalChoices name the shell approval levels, for the /approval
// command, the settings row and the composer's tag alike.
var shellApprovalChoices = []struct {
	level permission.ShellApproval
	label string
	desc  string
}{
	{permission.ShellStrict, "Strict", "ask before any command Larik doesn't recognize"},
	{permission.ShellRelaxed, "Relaxed", "run project commands; ask about dangerous ones or when the model flags a risk"},
	{permission.ShellModel, "Model", "the model decides what to ask about; Larik keeps a small safety floor"},
}

// shellApprovalNow is the level in force: what the checker uses, which is
// what a project that requires strict approval has made of the setting.
func (m *model) shellApprovalNow() permission.ShellApproval {
	return m.agent.Perms().ShellApproval()
}

// approvalCommand shows the shell approval level, or sets it.
func (m *model) approvalCommand(arg string) tea.Cmd {
	if arg == "" {
		return m.println(m.approvalReport())
	}
	level := permission.ShellApproval(strings.ToLower(arg))
	if arg == "default" {
		level = permission.ShellRelaxed
	}
	if _, err := permission.ParseShellApproval(string(level)); err != nil || level == "" {
		return m.println(m.st.err.Render("usage: /approval [strict|relaxed|model|default]"))
	}
	if m.opts.Config.ShellApprovalPinned() {
		return m.println(m.st.err.Render("this project's settings require strict shell approval; edit its settings file to change that"))
	}
	value := string(level)
	if level == permission.ShellRelaxed {
		value = ""
	}
	if err := m.opts.Config.SetUserSetting("shell_approval", value); err != nil {
		return m.println(m.st.err.Render("couldn't save shell approval: " + err.Error()))
	}
	m.opts.Config.ShellApproval = value
	m.agent.Perms().SetShellApproval(string(level))
	return m.println(m.st.dim.Render("shell approval set to ") + m.approvalStyle(level).Render(string(level)) + m.st.dim.Render(" · saved as default"))
}

// approvalReport says what the current level is and what each one does.
func (m *model) approvalReport() string {
	cur := m.shellApprovalNow()
	dim := m.st.dim
	var b strings.Builder
	b.WriteString(dim.Render("shell approval  ") + m.approvalStyle(cur).Render(string(cur)))
	if cur == permission.ShellRelaxed {
		b.WriteString(dim.Render("  (default)"))
	}
	b.WriteString("\n")
	for _, c := range shellApprovalChoices {
		mark := "  "
		if c.level == cur {
			mark = "▸ "
		}
		b.WriteString(dim.Render("  "+mark) + m.approvalStyle(c.level).Render(padRight(string(c.level), 8)) + dim.Render(c.desc) + "\n")
	}
	if m.opts.Config.ShellApprovalPinned() {
		b.WriteString(dim.Render("  this project's settings require strict; only that file can loosen it") + "\n")
	}
	if mode := m.agent.Perms().Mode(); mode != permission.ModeBuild {
		b.WriteString(dim.Render("  applies in Build mode; "+string(mode)+" mode ignores it") + "\n")
	}
	b.WriteString(dim.Render("  change it with /approval strict|relaxed|model, or in /settings"))
	return b.String()
}

func padRight(s string, n int) string {
	if len(s) >= n {
		return s + " "
	}
	return s + strings.Repeat(" ", n-len(s))
}

// approvalStyle colors a level: plain for strict, dim for the default, and
// the warning color for the loosest.
func (m *model) approvalStyle(level permission.ShellApproval) lipgloss.Style {
	switch level {
	case permission.ShellStrict:
		return lipgloss.NewStyle().Foreground(m.st.fgColor)
	case permission.ShellModel:
		return m.st.warn
	}
	return m.st.dim
}

// approvalTag is the label on the composer's top border, in the modes it
// applies to: Plan and Chat deny what it would ask about, and Yolo asks
// about nothing.
func (m *model) approvalTag() string {
	if m.width < 44 || m.agent.Perms().Mode() != permission.ModeBuild {
		return ""
	}
	level := m.shellApprovalNow()
	return m.approvalStyle(level).Render("shell: " + string(level))
}

// tagTopBorder sets a label in the right of a rendered box's top border,
// in the border's color, without changing the box's size.
func tagTopBorder(box string, border color.Color, tag string) string {
	top, rest, ok := strings.Cut(box, "\n")
	if !ok {
		return box
	}
	// "╭" dashes " " tag " " "─╮"
	dashes := lipgloss.Width(top) - lipgloss.Width(tag) - 5
	if dashes < 3 {
		return box
	}
	line := lipgloss.NewStyle().Foreground(border)
	return line.Render("╭"+strings.Repeat("─", dashes)) + " " + tag + " " + line.Render("─╮") + "\n" + rest
}

// shellApprovalSettingChoices are the levels as the settings row lists them.
func shellApprovalSettingChoices() []settingChoice {
	out := make([]settingChoice, 0, len(shellApprovalChoices))
	for _, c := range shellApprovalChoices {
		out = append(out, settingChoice{value: string(c.level), label: c.label, desc: c.desc, warn: c.level == permission.ShellModel})
	}
	return out
}
