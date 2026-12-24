package desktop

import (
	"runtime"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	terminalplugin "larik/internal/desktop/plugins/terminal"
)

const (
	gap       = 8  // between panes, and around them
	titleH    = 44 // the title bar
	cardR     = 12 // the panes' corners
	headerH   = 33 // the panes' headers
	activeFor = 1500 * time.Millisecond
)

func (a *App) view() {
	c := ui.Current()
	// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
	a.services = c.Services()
	a.runPosted()
	applyDesktopTheme()
	k := colorsOf()
	a.focusedWin = a.win == nil || a.win.IsFocused()
	a.sidebarFocused = false
	background := s.Transparent
	// TODO(mygo 1.0): c.Vibrancy() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if k.themed {
		background = k.window
	} else if !c.Vibrancy() {
		background = ui.DarkTheme().Background
		if !c.Theme().Dark {
			background = s.Hex("#f5f5f7")
		}
	}
	c.Root().Style(s.Background(background))
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	windowWidth, _ := c.Size()
	a.windowWidth = windowWidth
	showSidebar := a.sidebarVisible(windowWidth)
	// The title bar runs the window's width; under it the sidebar, a card
	// like the panes', sits left of them, the divider in the gap between.
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		a.titleBar(k, showSidebar, windowWidth)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Padding(0, gap, gap, gap)).Children(func() {
			paneArea := func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Height(s.Fill)).Children(func() {
					if t := a.tab(); t != nil {
						a.tabContent(k, t)
					}
				})
			}
			if !showSidebar {
				paneArea()
				return
			}
			a.sidebarSplit(k, windowWidth, paneArea)
		})
	})
	if !a.sidebarWidthDue.IsZero() {
		if c.Now().Before(a.sidebarWidthDue) {
			// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
			c.After(a.sidebarWidthDue.Sub(c.Now()))
		} else {
			a.sidebarWidthDue = time.Time{}
			a.savePreferences()
		}
	}
	if a.err != "" {
		a.errorBanner(k)
	}
	a.updateBrowserMenu()
	a.shortcuts()
	a.palette(k)
	a.cheatSheet(k)
	a.filesDialogs()
	if a.saveDue && time.Since(a.lastSave) > time.Second {
		a.save()
	}
	// The window's title, which the Window menu and Mission Control show,
	// is the active tab's.
	if t := a.tab(); t != nil && a.win != nil {
		name, detail := t.label()
		if title := strings.TrimSpace(name + " " + detail); title != a.title {
			a.title = title
			a.win.SetTitle(title)
		}
	}
}

// sidebarSplit lays out the sidebar card left of the panes, with a divider
// in the gap between them drawn as the panes' own: unseen until hovered,
// then a short grip at its middle. Dragging it, or the arrows once it has
// the focus, resizes the sidebar; a double click puts back the default.
func (a *App) sidebarSplit(k *colors, windowWidth float32, paneArea func()) {
	c := ui.Current()
	limit := sidebarWidthLimit(windowWidth)
	width := min(prefs.SidebarWidth, limit)
	set := func(w float32) {
		w = min(max(w, sidebarMinWidth), limit)
		if w == width {
			return
		}
		width, prefs.SidebarWidth = w, w
		a.sidebarWidthDue = c.Now().Add(350 * time.Millisecond)
		a.changed() // the sidebar, built already, takes it in the next frame
	}
	ui.Row().Key("sidebar-split").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		ui.Box().Key("sidebar-slot").Style(s.Width(width), s.NoShrink(true), s.MinHeight(0)).Children(func() {
			a.sidebarView(k)
		})
		div := ui.Box().Key("sidebar-divider").Style(s.Width(gap), s.NoShrink(true), s.Cursor(s.CursorResizeColumn)).
			Role(ui.RoleSplitter).Label("Divider").Focusable().FocusRing(false).
			OnShortcut(0, ui.KeyLeft, func() { set(width - 10) }).
			OnShortcut(0, ui.KeyRight, func() { set(width + 10) })
		// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
		if dx, _, ok := div.Dragged(); ok {
			set(width + dx)
		}
		// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
		if div.DoubleClicked() {
			set(defaultSidebarWidth)
		}
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
		// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
		if div.Hovered() || div.Dragging() || div.Pressed() || div.Focused() {
			div.Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(ui.Rect{X: r.X + r.W/2 - 1.5, Y: r.Y + r.H/2 - 18, W: 3, H: 36}, k.iconMuted.Alpha(0.6), 1.5)
			})
		}
		paneArea()
	})
}

// titleBar draws the title bar under the window's controls: the host,
// the tabs, and the buttons of the command palette and a new tab.
func (a *App) titleBar(k *colors, sidebarShown bool, windowWidth float32) {
	c := ui.Current()
	// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
	bar := c.TitleBar()
	left := float32(12)
	if bar.Left > 0 {
		left = bar.Left + 14 // past the window's controls
	}
	// TODO(mygo 1.0): .Padding(max(bar.Right, 10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Height(titleH), s.Padding(0, max(bar.Right, 10), 0, left), s.Gap(14), s.Align(s.Center)).DragWindow().Children(func() {
		a.sidebarToggle(k, sidebarShown, windowWidth)
		a.hostChip(k)
		if !a.tabStripHidden() {
			a.tabStrip(k)
		}
		// The title bar between the tabs and the buttons, which drags the
		// window, and a double click on which zooms it.
		ui.Spacer().Style(s.MinWidth(titleFree - 14))
		ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			iconButton(k, "command", "Command Palette", 30, 17).Tooltip(tip("Command Palette", &cmdPalette)).OnClick(func() {
				a.openPalette()
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if !a.isRemote() && iconButton(k, "users", "Workspace", 30, 17).Tooltip(tip("Workspace: your AI team's task board", &cmdWorkspace)).Clicked() {
				a.openWorkspace()
			}
			iconButton(k, "plus", "New Tab", 30, 19).Tooltip(tip("New Tab", &cmdNewTab)).OnClick(func() {
				a.newTab(a.currentDir())
			})
		})
	})
}

func (a *App) sidebarToggle(k *colors, shown bool, windowWidth float32) {
	label := "Show Sidebar"
	if shown {
		label = "Hide Sidebar"
	}
	narrow := windowWidth > 0 && windowWidth < sidebarMinRoom
	if narrow {
		label = "Widen window to show Sidebar"
	}
	tip := label
	if keys := effectiveKeys(&cmdSidebar); keys != "" && !narrow {
		tip += "  " + keys
	}
	b := ui.ButtonBase().Key("sidebar-toggle").Style(s.Width(30), s.Height(30), s.Align(s.Center), s.Justify(s.Center), s.Radius(7)).
		Role(ui.RoleButton).Label(label).Tooltip(tip).Disabled(narrow)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(k.hover)
	}
	b.Children(func() {
		// TODO(mygo 1.0): .TextColor(k.iconMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon("columns-2")).Style(s.Width(16), s.Height(16), s.TextColor(k.iconMuted))
	})
	b.OnClick(func() {
		a.toggleSidebar()
	})
}

// tip is the tooltip of a button that runs a command: its label and its
// keys.
func tip(label string, cmd *command) string {
	if effectiveKeys(cmd) == "" {
		return label
	}
	return label + "  " + effectiveKeys(cmd)
}

// iconButton is a borderless button of an icon, with a face on hover;
// label names it for screen readers and its tooltip.
func iconButton(k *colors, name, label string, size, iconSize float32) ui.Element {
	b := ui.Box().Style(s.Width(size), s.Height(size), s.Align(s.Center), s.Justify(s.Center), s.Radius(size/2.6), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(label)
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Pressed() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(k.pressed)
	} else if b.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(k.hover)
	}
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
	b.Transition(ui.ElementTransition{Colors: true, Duration: 120 * time.Millisecond})
	col := k.iconMuted
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		col = k.text
	}
	b.Children(func() {
		// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon(name)).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(col))
	})
	return b
}

// tabContent lays out the panes of a tab, or the one zoomed.
func (a *App) tabContent(k *colors, t *Tab) {
	if t.Zoom != nil {
		a.paneCard(k, t, t.Zoom).Style(s.Grow(1))
		return
	}
	a.node(k, t, t.Root).Style(s.Grow(1))
}

// node lays out a node of the tree of splits.
func (a *App) node(k *colors, t *Tab, n *Node) ui.Element {
	if n.Pane != nil {
		return a.paneCard(k, t, n.Pane)
	}
	var box ui.Element
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if n.Vertical {
		box = ui.Column().Key(n.ID)
	} else {
		box = ui.Row().Key(n.ID)
	}
	// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .MinHeight is an attribute now: put s.MinHeight(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .MinWidth is an attribute now: put s.MinWidth(…) in the element's Style, given a signal or a function of the state
	box.MinWidth(0).MinHeight(0).AlignItems(s.Stretch)
	bounds := box.Bounds()
	// The tree may change as its panes build, as a split: build the
	// children it has now.
	first, second, ratio := n.A, n.B, n.Ratio
	box.Children(func() {
		// TODO(mygo 1.0): .Grow(ratio) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		a.node(k, t, first).Style(s.Grow(ratio), s.Basis(0), s.MinWidth(0), s.MinHeight(0))
		div := ui.Box().Key("divider").Role(ui.RoleSplitter).Label("Divider")
		if n.Vertical {
			// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
			div.Height(gap).Cursor(s.CursorResizeRow)
		} else {
			// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
			div.Width(gap).Cursor(s.CursorResizeColumn)
		}
		// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
		if dx, dy, ok := div.Dragged(); ok {
			total := bounds.W - gap
			d := dx
			if n.Vertical {
				total, d = bounds.H-gap, dy
			}
			if total > 0 {
				n.Ratio = min(max(n.Ratio+d/total, 0.08), 0.92)
				a.changed()
			}
		}
		// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
		if div.DoubleClicked() {
			n.Ratio = 0.5
			a.changed()
		}
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
		// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
		if div.Hovered() || div.Dragging() || div.Pressed() {
			div.Draw(func(p *ui.Painter, r ui.Rect) {
				if n.Vertical {
					p.Fill(ui.Rect{X: r.X + r.W/2 - 18, Y: r.Y + r.H/2 - 1.5, W: 36, H: 3}, k.iconMuted.Alpha(0.6), 1.5)
				} else {
					p.Fill(ui.Rect{X: r.X + r.W/2 - 1.5, Y: r.Y + r.H/2 - 18, W: 3, H: 36}, k.iconMuted.Alpha(0.6), 1.5)
				}
			})
		}
		// TODO(mygo 1.0): .Grow(1 - ratio) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		a.node(k, t, second).Style(s.Grow(1-ratio), s.Basis(0), s.MinWidth(0), s.MinHeight(0))
	})
	return box
}

// styleCard gives a card the panes' face: their fill, border, corners and
// shadow. border is its own, except a plain one in light opaque windows,
// which takes the theme's. It returns the opacity of the card's fill, for
// content that paints its own background.
func styleCard(k *colors, card ui.Element, border s.Color) float32 {
	c := ui.Current()
	fill := k.card
	opacity := float32(fill.A) / 255
	// TODO(mygo 1.0): c.Vibrancy() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	if k.themed {
		// A theme's cards are its own opaque face, light or dark.
	} else if c.Vibrancy() {
		fill = s.Transparent
	} else if !c.Theme().Dark {
		fill, opacity = s.Hex("#ffffff"), 1
		if border != k.focusBorder && border != k.attention {
			border = s.Palette.Border
		}
	}
	// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
	// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Clip is an attribute now: put s.Overflow(s.Clip) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	card.Radius(cardR).Clip().Background(fill).Border(1.5, border).
		Shadow(0, 1, 2, 0, k.shadow).
		Shadow(0, 6, 22, -2, k.shadow)
	return opacity
}

// paneCard draws a pane: a card with a header over its picker or terminal.
func (a *App) paneCard(k *colors, t *Tab, p *Pane) ui.Element {
	c := ui.Current()
	card := ui.Column().Key(p.ID).Style(s.Radius(cardR), s.Overflow(s.Clip), s.MinWidth(0), s.MinHeight(0))
	contentOpacity := styleCard(k, card, a.paneBorder(k, t, p))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hovered := card.Hovered()
	// The whole card accepts pane moves, so native and plugin content does
	// not need to know about the host's split tree.
	// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
	x, y, _ := card.PointerPosition()
	// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if dragged, over := ui.DragOver[*Pane](card); over && dragged != p && dragged.Tab == t && t.Zoom == nil {
		place := paneDropAt(x, y, card.Bounds().W, card.Bounds().H)
		card.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			drawPaneDropTargets(painter, r, place, c.Theme().Dark, k)
		})
	}
	// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if dragged, dropped := ui.Drop[*Pane](card); dropped {
		place := paneDropAt(x, y, card.Bounds().W, card.Bounds().H)
		a.later(func() { a.movePane(dragged, p, place) })
	}
	card.Children(func() {
		a.paneHeader(k, t, p, hovered)
		body := ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Padding(0, 5, 6, 5))
		body.Children(func() {
			if p.empty {
				a.emptyPaneView(k, t, p)
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.unavailableKind != "" {
				// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Pane plugin unavailable: " + p.unavailableKind).Style(s.TextColor(k.textMuted))
				return
			}
			if p.instance != nil {
				if binding, ok := paneBindings[p.instance.Kind()]; ok {
					binding.render(a, k, t, p, contentOpacity)
				}
			}
		})
	})
	p.bounds = card.Bounds()
	if card.FocusWithin() && t.Focus != p && a.focusReq == nil {
		t.setFocus(p)
		a.changed()
	}
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if card.Pressed() && t.Focus != p {
		t.setFocus(p)
		a.focusReq = p
	}
	return card
}

func (a *App) renderTerminal(t *Tab, p *Pane) {
	if p.terminal() == nil {
		return
	}
	tv := terminalplugin.View(p.terminal())
	if a.focusReq == p && a.tab() == t {
		// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
		tv.Focus()
		a.focusReq = nil
	}
	if tv.Focused() && t.Focus != p && a.focusReq == nil {
		t.setFocus(p)
		a.changed()
	}
	if tv.Focused() {
		p.attention = false
	}
}

// paneBorder identifies the selected pane while keeping inactive windows
// and temporary keyboard surfaces visually quieter.
func (a *App) paneBorder(k *colors, t *Tab, p *Pane) s.Color {
	if p != nil && p.blocked() {
		return k.attention // a program waits for you: the ring cmux-style users look for
	}
	if t == nil || t.Focus != p || a.tab() != t {
		return k.cardBorder
	}
	if !a.focusedWin || a.paletteOpen || a.cheatOpen || a.renaming != nil {
		return k.focusBorder.Alpha(0.1)
	}
	return k.focusBorder
}

// paneHeader draws a pane's program, title and directory, its activity,
// and its buttons.
func (a *App) paneHeader(k *colors, t *Tab, p *Pane, hovered bool) {
	name, detail := p.label()
	prog := paneProgram(p)
	h := ui.Row().Style(s.Height(headerH), s.Padding(0, 8, 0, 12), s.Gap(7), s.Align(s.Center), s.MinWidth(0))
	// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
	if h.DoubleClicked() {
		t.setFocus(p)
		a.toggleZoom()
	}
	// TODO(mygo 1.0): this handler changes a.focusReq, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	h.OnClick(func() {
		t.setFocus(p)
		a.focusReq = p
	})
	h.Children(func() {
		grip := ui.Box().Key("move-pane").Style(s.Width(14), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorGrab)).
			Role(ui.RoleButton).Label("Move pane").Tooltip(movePaneTip()).Disabled(t.Zoom != nil)
		if t.Zoom == nil {
			grip.Drag(p)
		}
		// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
		if grip.Dragging() {
			// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
			grip.Cursor(s.CursorGrabbing).Style(ui.LiveOpacity(0.55))
		}
		grip.Children(func() {
			// TODO(mygo 1.0): .TextColor(k.iconMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon("grip-vertical")).Style(s.Width(13), s.Height(13), s.TextColor(k.iconMuted))
		})
		iconColor := k.text
		if p.empty {
			iconColor = prog.TileFg
		}
		// TODO(mygo 1.0): .TextColor(iconColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(programIcon(prog.Glyph)).Style(s.Width(14.5), s.Height(14.5), s.TextColor(iconColor))
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(5), s.Align(s.Center), s.Overflow(s.ClipX)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(name).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(k.text), s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true), s.MaxWidth(s.Percent(80)))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if detail != "" {
				// TODO(mygo 1.0): .TextColor(k.text.Alpha(0.86)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(detail).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(k.text.Alpha(0.86)), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
			}
			a.activityBadge(k, p)
		})
		show := hovered
		// TODO(mygo 1.0): .Opacity(map[bool]float32{true: 1, false: 0}[show]) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Opacity(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Gap(1), s.Align(s.Center), s.Opacity(map[bool]float32{true: 1, false: 0}[show])).Children(func() {
			if !show {
				return
			}
			iconButton(k, "columns-2", "Split Right", 26, 16).Tooltip(tip("Split Right", &cmdSplitRight)).OnClick(func() {
				t.setFocus(p)
				a.split(false)
			})
			iconButton(k, "rows-2", "Split Down", 26, 16).Tooltip(tip("Split Down", &cmdSplitDown)).OnClick(func() {
				t.setFocus(p)
				a.split(true)
			})
			zoom, label := "maximize-2", "Zoom"
			if t.Zoom == p {
				zoom, label = "minimize-2", "Unzoom"
			}
			iconButton(k, zoom, "Zoom", 26, 16).Tooltip(tip(label, &cmdZoom)).OnClick(func() {
				t.setFocus(p)
				a.toggleZoom()
			})
			iconButton(k, "x", "Close Pane", 26, 17).Tooltip(tip("Close Pane", &cmdClosePane)).OnClick(func() {
				a.later(func() { a.requestClosePane(p) })
			})
		})
	})
}

// status is what a pane is doing.
type status int

const (
	statusIdle      status = iota // a shell at its prompt
	statusRunning                 // a program printing
	statusQuiet                   // a program running quietly
	statusAttention               // done or ringing out of sight
	statusBlocked                 // a program waits for you
)

func (a *App) statusOf(p *Pane) status {
	c := ui.Current()
	if p.blocked() {
		return statusBlocked
	}
	if p.attention {
		return statusAttention
	}
	if p.info.Idle || p.info.Program == "" || programOf(p.info.Program).Shell {
		return statusIdle
	}
	if p.agentWorking() {
		return statusRunning
	}
	last := time.Unix(0, p.lastData.Load())
	if since := c.Now().Sub(last); since < activeFor {
		// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
		c.After(activeFor - since)
		return statusRunning
	}
	return statusQuiet
}

// activityBadge shows what a pane does: a pulse while its program
// prints, a dot when it asks for attention.
func (a *App) activityBadge(k *colors, p *Pane) {
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch a.statusOf(p) {
	case statusRunning:
		activityDot(k.busy, 6)
	case statusBlocked:
		// TODO(mygo 1.0): .Background(k.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(k.attention), s.Margin(0, 0, 0, 2)).Tooltip(strings.TrimSpace("Needs you: " + p.waitingText()))
	case statusAttention:
		// TODO(mygo 1.0): .Background(k.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(k.attention), s.Margin(0, 0, 0, 2)).Tooltip("Needs attention")
	}
}

// activityDot is the dot of a program printing: a solid dot in a soft
// halo. It does not animate, as drawing frames all along would cost more
// than it tells.
func activityDot(col s.Color, size float32) ui.Element {
	e := ui.Box().Style(s.Width(size+6), s.Height(size+6), s.Margin(0, 0, 0, 1)).Tooltip("Printing")
	e.Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		halo := size/2 + 2.5
		p.Fill(ui.Rect{X: cx - halo, Y: cy - halo, W: 2 * halo, H: 2 * halo}, col.Alpha(0.22), halo)
		p.Fill(ui.Rect{X: cx - size/2, Y: cy - size/2, W: size, H: size}, col, size/2)
	})
	return e
}

// errorBanner shows what went wrong with the server.
func (a *App) errorBanner(k *colors) {
	ui.Overlay(func() {
		ui.Row().Style(s.Position(s.Absolute), s.Bottom(18), s.Left(0), s.Right(0), s.Justify(s.Center)).PassThrough(true).Children(func() {
			// TODO(mygo 1.0): .Background(k.panel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(k.panelBorder) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Shadow(k.shadowFocused) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Shadow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Gap(10), s.Padding(8, 10, 8, 14), s.Radius(12), s.Background(k.panel), s.BorderWidth(1), s.BorderColor(k.panelBorder), s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: k.shadowFocused}), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(s.Hex("#ef4444")))
				// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(a.err).Style(s.FontSize(12.5), s.TextColor(k.text), s.MaxWidth(520))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if state, _ := a.hostState(a.current); a.lost != "" || state == connLost || state == connFailed && a.switching == "" {
					ui.Button("Reconnect").Key("reconnect").OnClick(func() {
						a.reconnect()
					})
				}
				// TODO(mygo 1.0): this handler changes a.err, a.lost, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				iconButton(k, "x", "Dismiss", 22, 14).OnClick(func() {
					a.err, a.lost = "", ""
				})
			})
		})
	})
}

// tabStripHidden tells that the title bar leaves out the tabs: the window
// has one, and Settings › Workspace hides a lone tab.
func (a *App) tabStripHidden() bool { return prefs.HideSingleTab && len(a.tabs) == 1 }

// movePaneTip names the keys that move a pane, beside dragging its grip.
func movePaneTip() string {
	keys := effectiveKeys(&cmdSwapLeft)
	if keys == "" {
		return "Move pane"
	}
	if runtime.GOOS == "darwin" && keys == cmdSwapLeft.Keys {
		return "Move pane: drag, or ⌥⇧⌘ and an arrow"
	}
	return "Move pane: drag, or " + keys + " and the other arrows"
}
