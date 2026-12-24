package database

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func PasswordField(d *State, label string, hasSavedPassword bool) {
	ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Bold))
	// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftPassword in a *ui.Signal and pass it
	ui.TextInput(&d.DraftPassword).Placeholder("Enter password").Password(true).Key("db-profile-password").Label(label).Style(s.Width(s.Fill))
	if d.OldName == "" {
		return
	}
	if !hasSavedPassword {
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if d.DraftClearPassword {
		ui.Text("Saved password will be removed when you save.").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		return
	}
	ui.Text("A password is saved securely. Leave this blank to keep it.").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	// TODO(mygo 1.0): this handler changes d.DraftClearPassword, d.DraftPassword, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	ui.Button("Remove saved password").Key("db-profile-remove-password").Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
		d.DraftClearPassword, d.DraftPassword = true, ""
	})
}
