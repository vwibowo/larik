package database

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type FormOptions struct {
	State            *State
	FocusName        bool
	PasswordField    func(label string)
	ChooseSQLiteFile func()
	Test, Save       func()
	Delete           func(name string)
}

func ProfileForm(theme *ui.Theme, opts FormOptions) {
	d := opts.State
	ui.ScrollView().Style(s.Grow(1)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Width(580), s.MaxWidth(s.Percent(100)), s.Padding(24, 28, 32, 28), s.Gap(22)).Children(func() {
				title := "Add connection"
				if d.OldName != "" {
					title = "Edit connection"
				}
				ui.Column().Style(s.Gap(5)).Children(func() {
					ui.Text(title).Style(s.FontSize(18), s.FontWeight(s.Bold))
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Saved connections are available in every Larik Desktop pane.").Style(s.FontSize(12), s.TextColor(theme.TextMuted))
				})
				ui.Column().Style(s.Gap(7), s.Width(s.Fill)).Children(func() {
					ui.Text("Name").Style(s.FontSize(12), s.FontWeight(s.Bold))
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftName in a *ui.Signal and pass it
					name := ui.TextInput(&d.DraftName).Placeholder("e.g. Analytics").Key("db-profile-name").Label("Connection name").Style(s.Width(s.Fill))
					if opts.FocusName {
						// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
						name.Focus()
					}
				})
				ui.Column().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
					ui.Text("Database type").Style(s.FontSize(12), s.FontWeight(s.Bold))
					kind := 0
					drivers := []string{"sqlite", "postgres", "mysql", "sqlserver"}
					for i, driver := range drivers {
						if d.DraftDriver == driver {
							kind = i
						}
					}
					// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep kind in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.Segmented(&kind, "SQLite", "PostgreSQL", "MySQL", "SQL Server").Key("db-profile-driver").Label("Database type").Style(s.AlignSelf(s.Start)).Changed() {
						d.DraftDriver = drivers[kind]
						d.DraftValue, d.DraftPassword, d.DraftPasswordEnv = "", "", ""
						d.DraftClearPassword = false
						d.DraftSSLMode = ""
						port := "1433"
						if d.DraftDriver == "postgres" {
							port = "5432"
							d.DraftSSLMode = "prefer"
						} else if d.DraftDriver == "mysql" {
							port, d.DraftSSLMode = "3306", "required"
						}
						d.DraftHost, d.DraftPort, d.DraftDatabase, d.DraftUser, d.DraftTrust = "", port, "", "", false
						d.DraftPasswordEnv = ""
					}
				})
				ui.Column().Style(s.Gap(7), s.Width(s.Fill)).Children(func() {
					switch d.DraftDriver {
					case "postgres":
						if d.DraftValue != "" {
							ui.Text("Legacy URL environment variable").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftValue in a *ui.Signal and pass it
							ui.TextInput(&d.DraftValue).Placeholder("e.g. DATABASE_URL").Key("db-profile-value").Label("Connection URL environment variable").Style(s.Width(s.Fill))
							// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("This saved connection uses a legacy URL variable. Clear it to switch to the form fields.").Style(s.FontSize(11), s.TextColor(theme.TextMuted))
						} else {
							ui.Text("Server").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftHost in a *ui.Signal and pass it
							ui.TextInput(&d.DraftHost).Placeholder("db.example.com").Key("db-profile-host").Label("Host").Style(s.Width(s.Fill))
							ui.Text("Port").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftPort in a *ui.Signal and pass it
							ui.TextInput(&d.DraftPort).Key("db-profile-port").Label("Port").Style(s.Width(120))
							ui.Text("Database").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftDatabase in a *ui.Signal and pass it
							ui.TextInput(&d.DraftDatabase).Key("db-profile-database").Label("Database name").Style(s.Width(s.Fill))
							ui.Text("Username").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftUser in a *ui.Signal and pass it
							ui.TextInput(&d.DraftUser).Key("db-profile-user").Label("Username").Style(s.Width(s.Fill))
							opts.PasswordField("PostgreSQL password")
							ui.Text("Password environment variable (optional)").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftPasswordEnv in a *ui.Signal and pass it
							ui.TextInput(&d.DraftPasswordEnv).Placeholder("e.g. DATABASE_PASSWORD").Key("db-profile-password-env").Label("Password environment variable").Style(s.Width(s.Fill))
							// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("Direct passwords are stored in the system credential store. An environment variable can be used instead.").Style(s.FontSize(11), s.TextColor(theme.TextMuted))
							ui.Text("SSL mode").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep d.DraftSSLMode in a *ui.Signal and pass it
							ui.Select(&d.DraftSSLMode, []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}).Key("db-profile-ssl-mode").Style(s.Width(180)).Label("PostgreSQL SSL mode")
						}
					case "mysql":
						if d.DraftValue != "" {
							ui.Text("Legacy MySQL DSN variable").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftValue in a *ui.Signal and pass it
							ui.TextInput(&d.DraftValue).Placeholder("e.g. MYSQL_DSN").Key("db-profile-value").Label("MySQL DSN environment variable").Style(s.Width(s.Fill))
							// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("Clear this field to use host, username, and password fields instead.").Style(s.FontSize(11), s.TextColor(theme.TextMuted))
						} else {
							ui.Text("Server").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftHost in a *ui.Signal and pass it
							ui.TextInput(&d.DraftHost).Placeholder("db.example.com").Key("db-profile-host").Label("MySQL host").Style(s.Width(s.Fill))
							ui.Text("Port").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftPort in a *ui.Signal and pass it
							ui.TextInput(&d.DraftPort).Key("db-profile-port").Label("MySQL port").Style(s.Width(120))
							ui.Text("Database").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftDatabase in a *ui.Signal and pass it
							ui.TextInput(&d.DraftDatabase).Key("db-profile-database").Label("MySQL database").Style(s.Width(s.Fill))
							ui.Text("Username").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftUser in a *ui.Signal and pass it
							ui.TextInput(&d.DraftUser).Key("db-profile-user").Label("MySQL username").Style(s.Width(s.Fill))
							opts.PasswordField("MySQL password")
							ui.Text("Password environment variable (optional)").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftPasswordEnv in a *ui.Signal and pass it
							ui.TextInput(&d.DraftPasswordEnv).Placeholder("e.g. DATABASE_PASSWORD").Key("db-profile-password-env").Label("MySQL password environment variable").Style(s.Width(s.Fill))
							ui.Text("TLS mode").Style(s.FontSize(12), s.FontWeight(s.Bold))
							// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep d.DraftSSLMode in a *ui.Signal and pass it
							ui.Select(&d.DraftSSLMode, []string{"disabled", "preferred", "required", "skip-verify"}).Key("db-profile-ssl-mode").Style(s.Width(180)).Label("MySQL TLS mode")
							if d.DraftSSLMode == "skip-verify" {
								// TODO(mygo 1.0): .TextColor(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("Skip Verify disables certificate checks and is vulnerable to interception.").Style(s.FontSize(11), s.TextColor(theme.Danger))
							}
						}

					case "sqlserver":
						ui.Text("Server host").Style(s.FontSize(12), s.FontWeight(s.Bold))
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftHost in a *ui.Signal and pass it
						ui.TextInput(&d.DraftHost).Placeholder("sql.example.com").Key("db-profile-host").Label("SQL Server host").Style(s.Width(s.Fill))
						ui.Text("Port").Style(s.FontSize(12), s.FontWeight(s.Bold))
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftPort in a *ui.Signal and pass it
						ui.TextInput(&d.DraftPort).Key("db-profile-port").Label("SQL Server port").Style(s.Width(120))
						ui.Text("Database").Style(s.FontSize(12), s.FontWeight(s.Bold))
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftDatabase in a *ui.Signal and pass it
						ui.TextInput(&d.DraftDatabase).Key("db-profile-database").Label("SQL Server database").Style(s.Width(s.Fill))
						ui.Text("Username").Style(s.FontSize(12), s.FontWeight(s.Bold))
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftUser in a *ui.Signal and pass it
						ui.TextInput(&d.DraftUser).Key("db-profile-user").Label("SQL Server username").Style(s.Width(s.Fill))
						opts.PasswordField("SQL Server password")
						ui.Text("Password environment variable (optional)").Style(s.FontSize(12), s.FontWeight(s.Bold))
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftPasswordEnv in a *ui.Signal and pass it
						ui.TextInput(&d.DraftPasswordEnv).Placeholder("e.g. SQLSERVER_PASSWORD").Key("db-profile-password-env").Label("SQL Server password environment variable").Style(s.Width(s.Fill))
						ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
							ui.Text("Trust server certificate").Style(s.FontSize(12), s.Grow(1))
							// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep d.DraftTrust in a *ui.Signal and pass it
							// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
							ui.Switch(&d.DraftTrust).Key("db-profile-trust").Label("Trust SQL Server certificate without validation")
						})
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("Encrypted connections validate certificates by default. Direct passwords are stored in the system credential store.").Style(s.FontSize(11), s.TextColor(theme.TextMuted))
					default:
						ui.Text("SQLite file").Style(s.FontSize(12), s.FontWeight(s.Bold))
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.DraftValue in a *ui.Signal and pass it
						ui.TextInput(&d.DraftValue).Placeholder("/path/to/database.sqlite").Key("db-profile-value").Label("Absolute SQLite file path").Style(s.Width(s.Fill))
						// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if opts.ChooseSQLiteFile != nil && ui.Button("Choose file…").Key("db-choose-sqlite-file").Clicked() {
							opts.ChooseSQLiteFile()
						}
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("Choose an existing file. Larik Desktop never creates one.").Style(s.FontSize(11), s.TextColor(theme.TextMuted))
					}
				})
				ui.Column().Style(s.Gap(10), s.Width(s.Fill)).Children(func() {
					ui.Text("Access").Style(s.FontSize(12), s.FontWeight(s.Bold))
					ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
						ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
							ui.Text("Read-only connection").Style(s.FontSize(12))
							// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("Block changes from the SQL editor and data grid. Turn this on for production databases.").Style(s.FontSize(11), s.TextColor(theme.TextMuted))
						})
						// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep d.DraftReadOnly in a *ui.Signal and pass it
						// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
						ui.Switch(&d.DraftReadOnly).Key("db-profile-read-only").Label("Read-only connection")
					})
					ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
						ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
							ui.Text("Agent access").Style(s.FontSize(12))
							// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("Let agents with a Desktop control grant list, browse, and query this connection. Agents can only read, whatever the setting above.").Style(s.FontSize(11), s.TextColor(theme.TextMuted))
						})
						// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep d.DraftAgentAccess in a *ui.Signal and pass it
						// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
						ui.Switch(&d.DraftAgentAccess).Key("db-profile-agent-access").Label("Agent access")
					})
					if !d.DraftReadOnly && d.DraftDriver != "sqlite" {
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("Database privileges still apply: an account without write permission stays read only.").Style(s.FontSize(11), s.TextColor(theme.TextMuted))
					}
				})
				if d.Status != "" {
					color := theme.Danger
					if d.Status == "Connection successful" {
						color = theme.Success
					}
					// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(d.Status).Style(s.FontSize(12), s.TextColor(color))
				}
				actions := func() {
					// TODO(mygo 1.0): .TextColor(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if d.OldName != "" && ui.Button("Delete connection").Key("db-delete-profile").Style(s.TextColor(theme.Danger)).Clicked() {
						d.Deleting = true
					}
					ui.Spacer()
					// TODO(mygo 1.0): this handler changes d.Editing, d.Status, d.DraftPassword, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button("Cancel").Key("db-cancel-profile").OnClick(func() {
						d.Editing, d.Status, d.DraftPassword = false, "", ""
					})
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if ui.Button(map[bool]string{true: "Testing…", false: "Test Connection"}[d.TestingConnection]).Key("db-test-profile").Clicked() && !d.TestingConnection {
						opts.Test()
					}
					// TODO(mygo 1.0): .Background(theme.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(theme.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Button("Save connection").Key("db-save-profile").Style(s.Background(theme.Accent), s.TextColor(theme.AccentText)).OnClick(func() {
						opts.Save()
					})
				}
				if d.Narrow {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							// TODO(mygo 1.0): .TextColor(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
							// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
							if d.OldName != "" && ui.Button("Delete connection").Key("db-delete-profile").Style(s.TextColor(theme.Danger)).Clicked() {
								d.Deleting = true
							}
							ui.Spacer()
							ui.Button("Cancel").Key("db-cancel-profile").OnClick(func() {
								d.Editing, d.Status, d.DraftPassword = false, "", ""
							})
						})
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
							// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
							// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
							if ui.Button(map[bool]string{true: "Testing…", false: "Test Connection"}[d.TestingConnection]).Key("db-test-profile").Clicked() && !d.TestingConnection {
								opts.Test()
							}
						})
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
							// TODO(mygo 1.0): .Background(theme.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(theme.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Button("Save connection").Key("db-save-profile").Style(s.Background(theme.Accent), s.TextColor(theme.AccentText)).OnClick(func() {
								opts.Save()
							})
						})
					})
				} else {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(actions)
				}
				if d.Deleting {
					// TODO(mygo 1.0): .Border(theme.Danger.Alpha(0.4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(theme.Danger.Alpha(0.06)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8), s.BorderWidth(1), s.BorderColor(theme.Danger.Alpha(0.4)), s.Radius(8), s.Background(theme.Danger.Alpha(0.06))).Children(func() {
						ui.Text("Delete "+d.OldName+"?").Style(s.FontSize(12), s.FontWeight(s.Bold))
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("This removes the saved connection. The database itself is untouched.").Style(s.FontSize(11), s.TextColor(theme.TextMuted))
						ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
							// TODO(mygo 1.0): this handler changes d.Deleting, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
							ui.Button("Keep connection").Key("db-cancel-delete").OnClick(func() {
								d.Deleting = false
							})
							// TODO(mygo 1.0): .Background(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(theme.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Button("Delete connection").Key("db-confirm-delete").Style(s.Background(theme.Danger), s.TextColor(theme.AccentText)).OnClick(func() {
								opts.Delete(d.OldName)
								d.Editing = false
							})
						})
					})
				}
			})
		})
	})
}
