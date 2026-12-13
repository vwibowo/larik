package pane

// SettingsChrome lets pane plugins render controls with the Desktop Settings
// window's shared group and row styling.
type SettingsChrome struct {
	Group   func(string, func())
	Row     func(string, string, func())
	Divider func()
	Hint    func(string)
}
