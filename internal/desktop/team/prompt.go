package team

import (
	"fmt"
	"strings"
)

// Prompt is what the agent of a task is told: its role, the task, where it
// works, and how to use the board.
func Prompt(team Config, role Role, t Task, control string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are the %s (@%s) on an AI team working in Larik Desktop.\n", role.Name, role.Handle)
	if p := strings.TrimSpace(role.Prompt); p != "" {
		b.WriteString(p)
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\nTask #%d: %s\n", t.ID, t.Title)
	if in := strings.TrimSpace(t.Instructions); in != "" {
		b.WriteString(in)
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\nFolder: %s\n", t.Dir)
	switch {
	case t.ReviewOf != 0 && t.Branch != "":
		fmt.Fprintf(&b, "You are reviewing task #%d. Its work is on branch %s, which is checked out; it started from %s. "+
			"Read `git log %s..%s` and `git diff %s...%s`, and run the project's tests. Do not commit, push or switch branches.\n",
			t.ReviewOf, t.Branch, t.Base, t.Base, t.Branch, t.Base, t.Branch)
		fmt.Fprintf(&b, "When you have decided, either approve it:\n  %s task %d approve --text \"why it is ready\"\n", control, t.ReviewOf)
		fmt.Fprintf(&b, "or send it back to its engineer:\n  %s task %d reopen --text \"what to change, concretely\"\n", control, t.ReviewOf)
	case t.Branch != "":
		fmt.Fprintf(&b, "You are on branch %s, made for this task from %s. Commit your work to it. "+
			"Do not push, merge, open a pull request or switch branches, and leave nothing uncommitted.\n", t.Branch, t.Base)
		if t.Rounds > 0 {
			b.WriteString("Review sent this task back. Your earlier work is already committed on this branch: " +
				"address each review note above and commit on top of it.\n")
		}
	}
	b.WriteString("\nThe team's task board (Larik Desktop control CLI):\n")
	if t.Workspace != 0 {
		fmt.Fprintf(&b, "  %s task list --workspace %d\n", control, t.Workspace)
	} else {
		fmt.Fprintf(&b, "  %s task list\n", control)
	}
	fmt.Fprintf(&b, "  %s task add --role <handle> --dir <folder> --title \"...\" --text \"instructions\"\n", control)
	b.WriteString("Roles:")
	for _, r := range team.Roles {
		fmt.Fprintf(&b, " @%s (%s)", r.Handle, r.Name)
	}
	b.WriteString("\n")
	if role.Branch && t.ReviewOf == 0 {
		b.WriteString("Add tasks only when asked to; do your own task yourself.\n")
	}
	fmt.Fprintf(&b, "\nWhen you have finished, report it and then exit:\n  %s task %d done --text \"what you did, in a few lines\"\n", control, t.ID)
	fmt.Fprintf(&b, "If the task cannot be done, say why and exit:\n  %s task %d fail --text \"why\"\n", control, t.ID)
	return b.String()
}
