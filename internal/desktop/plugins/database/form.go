package database

import (
	"slices"

	"larik/internal/desktop/pane"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type FormOptions struct {
	State *State
	// FocusName reports whether the name field should take the focus, and
	// FocusTaken is told once it took it.
	FocusName        func() bool
	FocusTaken       func()
	PasswordField    func(label string)
	ChooseSQLiteFile func()
	Test, Save       func()
	Delete           func(name string)
}

var formDrivers = []string{"sqlite", "postgres", "mysql", "sqlserver"}

// formShape is what the form's layout depends on; typing into its fields
// leaves it as it is.
type formShape struct {
	driver, oldName       string
	legacy, narrow        bool
	deleting, skipVerify  bool
	readOnly, testing     bool
	status                string
	hasChooser, canDelete bool
}

func ProfileForm(theme *ui.Theme, opts FormOptions) {
	d := opts.State
	rev := d.Rev
	muted := s.TextColor(theme.TextMuted)
	label := func(text string) {
		ui.Text(text).Style(s.FontSize(12), s.FontWeight(s.Bold))
	}
	hint := func(text string) {
		ui.Text(text).Style(s.FontSize(11), muted)
	}
	input := func(field *string, key, placeholder, name string, width s.Attr) *ui.TextInputElement {
		value := pane.Field(rev, func() string { return *field }, func(t string) { *field = t })
		in := ui.TextInput(value)
		if placeholder != "" {
			in.Placeholder(placeholder)
		}
		in.Key(key).Label(name).Style(width)
		return in
	}
	fill := s.Width(s.Fill)
	ui.ScrollView().Style(s.Grow(1)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Width(580), s.MaxWidth(s.Percent(100)), s.Padding(24, 28, 32, 28), s.Gap(22)).Children(func() {
				ui.Column().Style(s.Gap(5)).Children(func() {
					ui.Text(pane.Live(rev, func() string {
						if d.OldName != "" {
							return "Edit connection"
						}
						return "Add connection"
					})).Style(s.FontSize(18), s.FontWeight(s.Bold))
					ui.Text("Saved connections are available in every Larik Desktop pane.").Style(s.FontSize(12), muted)
				})
				ui.Column().Style(s.Gap(7), fill).Children(func() {
					label("Name")
					name := input(&d.DraftName, "db-profile-name", "e.g. Analytics", "Connection name", fill)
					ui.Watch(pane.Live(rev, func() bool { return opts.FocusName != nil && opts.FocusName() }), func(want, _ bool) {
						if want {
							name.Focus()
							if opts.FocusTaken != nil {
								opts.FocusTaken()
							}
						}
					})
				})
				ui.Column().Style(s.Gap(8), fill).Children(func() {
					label("Database type")
					kind := pane.Field(rev, func() int { return max(0, slices.Index(formDrivers, d.DraftDriver)) }, func(i int) {
						if formDrivers[i] == d.DraftDriver {
							return
						}
						d.DraftDriver = formDrivers[i]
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
					})
					ui.Segmented(kind, "SQLite", "PostgreSQL", "MySQL", "SQL Server").Key("db-profile-driver").Label("Database type").Style(s.AlignSelf(s.Start))
				})
				ui.DynamicOn(pane.Live(rev, func() formShape {
					return formShape{
						driver: d.DraftDriver, oldName: d.OldName, legacy: d.DraftDriver != "sqlite" && d.DraftDriver != "sqlserver" && d.DraftValue != "",
						narrow: d.Narrow, deleting: d.Deleting, skipVerify: d.DraftSSLMode == "skip-verify", readOnly: d.DraftReadOnly,
						testing: d.TestingConnection, status: d.Status, hasChooser: opts.ChooseSQLiteFile != nil,
					}
				}), func(k formShape) {
					ui.Column().Style(s.Gap(22), fill).Children(func() {
						ui.Column().Style(s.Gap(7), fill).Children(func() {
							switch k.driver {
							case "postgres":
								if k.legacy {
									label("Legacy URL environment variable")
									input(&d.DraftValue, "db-profile-value", "e.g. DATABASE_URL", "Connection URL environment variable", fill)
									hint("This saved connection uses a legacy URL variable. Clear it to switch to the form fields.")
									return
								}
								label("Server")
								input(&d.DraftHost, "db-profile-host", "db.example.com", "Host", fill)
								label("Port")
								input(&d.DraftPort, "db-profile-port", "", "Port", s.Width(120))
								label("Database")
								input(&d.DraftDatabase, "db-profile-database", "", "Database name", fill)
								label("Username")
								input(&d.DraftUser, "db-profile-user", "", "Username", fill)
								opts.PasswordField("PostgreSQL password")
								label("Password environment variable (optional)")
								input(&d.DraftPasswordEnv, "db-profile-password-env", "e.g. DATABASE_PASSWORD", "Password environment variable", fill)
								hint("Direct passwords are stored in the system credential store. An environment variable can be used instead.")
								label("SSL mode")
								ui.Select(pane.Ptr(rev, &d.DraftSSLMode), []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}).Key("db-profile-ssl-mode").Style(s.Width(180)).Label("PostgreSQL SSL mode")
							case "mysql":
								if k.legacy {
									label("Legacy MySQL DSN variable")
									input(&d.DraftValue, "db-profile-value", "e.g. MYSQL_DSN", "MySQL DSN environment variable", fill)
									hint("Clear this field to use host, username, and password fields instead.")
									return
								}
								label("Server")
								input(&d.DraftHost, "db-profile-host", "db.example.com", "MySQL host", fill)
								label("Port")
								input(&d.DraftPort, "db-profile-port", "", "MySQL port", s.Width(120))
								label("Database")
								input(&d.DraftDatabase, "db-profile-database", "", "MySQL database", fill)
								label("Username")
								input(&d.DraftUser, "db-profile-user", "", "MySQL username", fill)
								opts.PasswordField("MySQL password")
								label("Password environment variable (optional)")
								input(&d.DraftPasswordEnv, "db-profile-password-env", "e.g. DATABASE_PASSWORD", "MySQL password environment variable", fill)
								label("TLS mode")
								ui.Select(pane.Ptr(rev, &d.DraftSSLMode), []string{"disabled", "preferred", "required", "skip-verify"}).Key("db-profile-ssl-mode").Style(s.Width(180)).Label("MySQL TLS mode")
								if k.skipVerify {
									ui.Text("Skip Verify disables certificate checks and is vulnerable to interception.").Style(s.FontSize(11), s.TextColor(theme.Danger))
								}
							case "sqlserver":
								label("Server host")
								input(&d.DraftHost, "db-profile-host", "sql.example.com", "SQL Server host", fill)
								label("Port")
								input(&d.DraftPort, "db-profile-port", "", "SQL Server port", s.Width(120))
								label("Database")
								input(&d.DraftDatabase, "db-profile-database", "", "SQL Server database", fill)
								label("Username")
								input(&d.DraftUser, "db-profile-user", "", "SQL Server username", fill)
								opts.PasswordField("SQL Server password")
								label("Password environment variable (optional)")
								input(&d.DraftPasswordEnv, "db-profile-password-env", "e.g. SQLSERVER_PASSWORD", "SQL Server password environment variable", fill)
								ui.Row().Style(fill, s.Gap(12), s.Align(s.Center)).Children(func() {
									ui.Text("Trust server certificate").Style(s.FontSize(12), s.Grow(1))
									ui.Switch(pane.Ptr(rev, &d.DraftTrust), "").Key("db-profile-trust").Label("Trust SQL Server certificate without validation")
								})
								hint("Encrypted connections validate certificates by default. Direct passwords are stored in the system credential store.")
							default:
								label("SQLite file")
								input(&d.DraftValue, "db-profile-value", "/path/to/database.sqlite", "Absolute SQLite file path", fill)
								if k.hasChooser {
									ui.Button("Choose file…").Key("db-choose-sqlite-file").OnClick(func() {
										opts.ChooseSQLiteFile()
										rev.Bump()
									})
								}
								hint("Choose an existing file. Larik Desktop never creates one.")
							}
						})
						ui.Column().Style(s.Gap(10), fill).Children(func() {
							label("Access")
							ui.Row().Style(fill, s.Gap(12), s.Align(s.Center)).Children(func() {
								ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
									ui.Text("Read-only connection").Style(s.FontSize(12))
									hint("Block changes from the SQL editor and data grid. Turn this on for production databases.")
								})
								ui.Switch(pane.Ptr(rev, &d.DraftReadOnly), "").Key("db-profile-read-only").Label("Read-only connection")
							})
							ui.Row().Style(fill, s.Gap(12), s.Align(s.Center)).Children(func() {
								ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
									ui.Text("Agent access").Style(s.FontSize(12))
									hint("Let agents with a Desktop control grant list, browse, and query this connection. Agents can only read, whatever the setting above.")
								})
								ui.Switch(pane.Ptr(rev, &d.DraftAgentAccess), "").Key("db-profile-agent-access").Label("Agent access")
							})
							if !k.readOnly && k.driver != "sqlite" {
								hint("Database privileges still apply: an account without write permission stays read only.")
							}
						})
						if k.status != "" {
							color := theme.Danger
							if k.status == "Connection successful" {
								color = theme.Success
							}
							ui.Text(k.status).Style(s.FontSize(12), s.TextColor(color))
						}
						deleteButton := func() {
							if k.oldName != "" {
								ui.Button("Delete connection").Key("db-delete-profile").Style(s.TextColor(theme.Danger)).OnClick(func() {
									d.Deleting = true
									rev.Bump()
								})
							}
						}
						cancel := func() {
							ui.Button("Cancel").Key("db-cancel-profile").OnClick(func() {
								d.Editing, d.Status, d.DraftPassword = false, "", ""
								rev.Bump()
							})
						}
						test := func() {
							ui.Button(map[bool]string{true: "Testing…", false: "Test Connection"}[k.testing]).Key("db-test-profile").OnClick(func() {
								if !d.TestingConnection {
									opts.Test()
								}
								rev.Bump()
							})
						}
						save := func() {
							ui.Button("Save connection").Key("db-save-profile").Style(s.Background(theme.Accent), s.TextColor(theme.AccentText)).OnClick(func() {
								opts.Save()
								rev.Bump()
							})
						}
						if k.narrow {
							ui.Column().Style(fill, s.Gap(8)).Children(func() {
								ui.Row().Style(fill, s.Gap(8), s.Align(s.Center)).Children(func() {
									deleteButton()
									ui.Spacer()
									cancel()
								})
								ui.Row().Style(fill, s.Justify(s.End)).Children(test)
								ui.Row().Style(fill, s.Justify(s.End)).Children(save)
							})
						} else {
							ui.Row().Style(fill, s.Gap(8), s.Align(s.Center)).Children(func() {
								deleteButton()
								ui.Spacer()
								cancel()
								test()
								save()
							})
						}
						if k.deleting {
							ui.Column().Style(fill, s.Padding(12), s.Gap(8), s.BorderWidth(1), s.BorderColor(theme.Danger.Alpha(0.4)), s.Radius(8), s.Background(theme.Danger.Alpha(0.06))).Children(func() {
								ui.Text("Delete "+k.oldName+"?").Style(s.FontSize(12), s.FontWeight(s.Bold))
								hint("This removes the saved connection. The database itself is untouched.")
								ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
									ui.Button("Keep connection").Key("db-cancel-delete").OnClick(func() {
										d.Deleting = false
										rev.Bump()
									})
									ui.Button("Delete connection").Key("db-confirm-delete").Style(s.Background(theme.Danger), s.TextColor(theme.AccentText)).OnClick(func() {
										opts.Delete(d.OldName)
										d.Editing = false
										rev.Bump()
									})
								})
							})
						}
					})
				})
			})
		})
	})
}
