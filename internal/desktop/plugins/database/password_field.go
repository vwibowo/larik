package database

import (
	"larik/internal/desktop/pane"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func PasswordField(d *State, label string, hasSavedPassword bool) {
	rev := d.Rev
	ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Bold))
	password := pane.Ptr(rev, &d.DraftPassword)
	ui.TextInput(password).Placeholder("Enter password").Password(true).Key("db-profile-password").Label(label).Style(s.Width(s.Fill))
	if !hasSavedPassword {
		return
	}
	ui.Show(pane.Bool(rev, func() bool { return d.OldName != "" && d.DraftClearPassword }), func() {
		ui.Text("Saved password will be removed when you save.").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
	ui.Show(pane.Bool(rev, func() bool { return d.OldName != "" && !d.DraftClearPassword }), func() {
		ui.Text("A password is saved securely. Leave this blank to keep it.").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		ui.Button("Remove saved password").Key("db-profile-remove-password").Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
			d.DraftClearPassword, d.DraftPassword = true, ""
			rev.Bump()
		})
	})
}
