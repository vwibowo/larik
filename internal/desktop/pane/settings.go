package pane

// SettingsChrome lets pane plugins render controls with the Desktop Settings
// window's shared group and row styling. Rev follows the host's plain
// state, so controls bound to it (Field, Ptr, Live) show changes made
// elsewhere; RowLive is Row with a detail that follows it.
type SettingsChrome struct {
	Rev     *Rev
	Group   func(string, func())
	Row     func(string, string, func())
	RowLive func(string, func() string, func())
	Divider func()
	Hint    func(string)
}
