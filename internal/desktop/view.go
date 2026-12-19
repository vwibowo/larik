package desktop

import (
	"runtime"
	"strings"
	"time"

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

func (a *App) view(c *ui.Context) {
	a.services = c.Services()
	a.runPosted()
	applyDesktopTheme(c)
	k := colorsOf(c)
	a.focusedWin = a.win == nil || a.win.IsFocused()
	a.sidebarFocused = false
	background := ui.Transparent
	if k.themed {
		background = k.window
	} else if !c.Vibrancy() {
		background = ui.DarkTheme().Background
		if !c.Theme().Dark {
			background = ui.Hex("#f5f5f7")
		}
	}
	c.Root().Background(background)
	windowWidth, _ := c.Size()
	a.windowWidth = windowWidth
	showSidebar := a.sidebarVisible(windowWidth)
	// The title bar runs the window's width; under it the sidebar, a card
	// like the panes', sits left of them, the divider in the gap between.
	ui.Column(c).Fill().MinWidth(0).MinHeight(0).Children(func() {
		a.titleBar(c, k, showSidebar, windowWidth)
		ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Padding(0, gap, gap, gap).Children(func() {
			paneArea := func() {
				ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).FillHeight().Children(func() {
					if t := a.tab(); t != nil {
						a.tabContent(c, k, t)
					}
				})
			}
			if !showSidebar {
				paneArea()
				return
			}
			a.sidebarSplit(c, k, windowWidth, paneArea)
		})
	})
	if !a.sidebarWidthDue.IsZero() {
		if c.Now().Before(a.sidebarWidthDue) {
			c.After(a.sidebarWidthDue.Sub(c.Now()))
		} else {
			a.sidebarWidthDue = time.Time{}
			a.savePreferences()
		}
	}
	if a.err != "" {
		a.errorBanner(c, k)
	}
	a.updateBrowserMenu()
	a.shortcuts(c)
	a.palette(c, k)
	a.cheatSheet(c, k)
	a.filesDialogs(c)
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
func (a *App) sidebarSplit(c *ui.Context, k *colors, windowWidth float32, paneArea func()) {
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
	ui.Row(c.Key("sidebar-split")).Grow(1).MinWidth(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
		ui.Box(c.Key("sidebar-slot")).Width(width).Shrink(0).MinHeight(0).Children(func() {
			a.sidebarView(c, k)
		})
		div := ui.Box(c.Key("sidebar-divider")).Width(gap).Shrink(0).Cursor(ui.CursorResizeColumn).
			Role(ui.RoleSplitter).Label("Divider").Focusable().FocusRing(false).
			OnShortcut(0, ui.KeyLeft, func() { set(width - 10) }).
			OnShortcut(0, ui.KeyRight, func() { set(width + 10) })
		if dx, _, ok := div.Dragged(); ok {
			set(width + dx)
		}
		if div.DoubleClicked() {
			set(defaultSidebarWidth)
		}
		if div.Hovered() || div.Dragging() || div.Pressed() || div.Focused() {
			div.Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(ui.Rect{X: r.X + r.W/2 - 1.5, Y: r.Y + r.H/2 - 18, W: 3, H: 36}, k.iconMuted.Alpha(0.6), 1.5)
			})
		}
		paneArea()
	})
}

// ownControls tells that the title bar draws the window's controls: on
// Windows, whose own would look like none of the rest of it.
var ownControls = runtime.GOOS == "windows"

// titleBar draws the title bar under the window's controls: the host,
// the tabs, and the buttons of the command palette and a new tab.
func (a *App) titleBar(c *ui.Context, k *colors, sidebarShown bool, windowWidth float32) {
	bar := c.TitleBar()
	left := float32(12)
	if bar.Left > 0 {
		left = bar.Left + 14 // past the window's controls
	}
	ui.Row(c).Height(titleH).Padding(0, max(bar.Right, 10), 0, left).Gap(14).AlignItems(ui.Center).DragWindow().Children(func() {
		a.sidebarToggle(c, k, sidebarShown, windowWidth)
		a.hostChip(c, k)
		if !a.tabStripHidden() {
			a.tabStrip(c, k)
		}
		// The title bar between the tabs and the buttons, which drags the
		// window, and a double click on which zooms it.
		ui.Spacer(c).MinWidth(titleFree - 14)
		ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
			if iconButton(c, k, "command", "Command Palette", 30, 17).Tooltip(tip("Command Palette", &cmdPalette)).Clicked() {
				a.openPalette()
			}
			if !a.isRemote() && iconButton(c, k, "users", "Workspace", 30, 17).Tooltip(tip("Workspace: your AI team's task board", &cmdWorkspace)).Clicked() {
				a.openWorkspace()
			}
			if iconButton(c, k, "plus", "New Tab", 30, 19).Tooltip(tip("New Tab", &cmdNewTab)).Clicked() {
				a.newTab(a.currentDir())
			}
		})
		a.windowControls(c, k)
	})
}

func (a *App) sidebarToggle(c *ui.Context, k *colors, shown bool, windowWidth float32) {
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
	b := ui.ButtonBase(c.Key("sidebar-toggle")).Size(30, 30).Center().Radius(7).
		Role(ui.RoleButton).Label(label).Tooltip(tip).Disabled(narrow)
	if b.Hovered() {
		b.Background(k.hover)
	}
	b.Children(func() { ui.Icon(c, icon("columns-2")).Size(16, 16).TextColor(k.iconMuted) })
	if b.Clicked() {
		a.toggleSidebar()
	}
}

// windowControls draws the buttons that minimize, maximize and close the
// window, when it has none of its own: they are the title bar's other
// buttons, and close's face turns red, as Windows has it.
func (a *App) windowControls(c *ui.Context, k *colors) {
	win := a.win
	if !ownControls || win == nil || win.IsFullScreen() {
		return
	}
	maximized := win.IsMaximized()
	ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Box(c).Size(1, 16).Margin(0, 6).Background(k.tabSep)
		if iconButton(c, k, "minus", "Minimize", 30, 16).Tooltip("Minimize").Clicked() {
			win.Minimize()
		}
		glyph, label := "square", "Maximize"
		if maximized {
			glyph, label = "copy", "Restore"
		}
		if iconButton(c, k, glyph, label, 30, 13).Tooltip(label).Clicked() {
			if maximized {
				win.Unmaximize()
			} else {
				win.Maximize()
			}
		}
		b := ui.Box(c).Size(30, 30).Center().Radius(30 / 2.6).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label("Close").Tooltip("Close")
		col := k.iconMuted
		if b.Pressed() {
			b.Background(closeRed.Alpha(0.8))
			col = ui.Hex("#ffffff")
		} else if b.Hovered() {
			b.Background(closeRed)
			col = ui.Hex("#ffffff")
		}
		b.Transition(ui.ElementTransition{Colors: true, Duration: 120 * time.Millisecond})
		b.Children(func() {
			ui.Icon(c, icon("x")).Size(17, 17).TextColor(col)
		})
		if b.Clicked() {
			win.Close()
		}
	})
}

// closeRed is the face of the close button under the pointer: Windows 11's.
var closeRed = ui.Hex("#c42b1c")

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
func iconButton(c *ui.Context, k *colors, name, label string, size, iconSize float32) ui.Element {
	b := ui.Box(c).Size(size, size).Center().Radius(size / 2.6).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(label)
	if b.Pressed() {
		b.Background(k.pressed)
	} else if b.Hovered() {
		b.Background(k.hover)
	}
	b.Transition(ui.ElementTransition{Colors: true, Duration: 120 * time.Millisecond})
	col := k.iconMuted
	if b.Hovered() {
		col = k.text
	}
	b.Children(func() {
		ui.Icon(c, icon(name)).Size(iconSize, iconSize).TextColor(col)
	})
	return b
}

// tabContent lays out the panes of a tab, or the one zoomed.
func (a *App) tabContent(c *ui.Context, k *colors, t *Tab) {
	if t.Zoom != nil {
		a.paneCard(c, k, t, t.Zoom).Grow(1)
		return
	}
	a.node(c, k, t, t.Root).Grow(1)
}

// node lays out a node of the tree of splits.
func (a *App) node(c *ui.Context, k *colors, t *Tab, n *Node) ui.Element {
	if n.Pane != nil {
		return a.paneCard(c, k, t, n.Pane)
	}
	var box ui.Element
	if n.Vertical {
		box = ui.Column(c.Key(n.ID))
	} else {
		box = ui.Row(c.Key(n.ID))
	}
	box.MinWidth(0).MinHeight(0).AlignItems(ui.Stretch)
	bounds := box.Bounds()
	// The tree may change as its panes build, as a split: build the
	// children it has now.
	first, second, ratio := n.A, n.B, n.Ratio
	box.Children(func() {
		a.node(c, k, t, first).Grow(ratio).Basis(0).MinWidth(0).MinHeight(0)
		div := ui.Box(c.Key("divider")).Role(ui.RoleSplitter).Label("Divider")
		if n.Vertical {
			div.Height(gap).Cursor(ui.CursorResizeRow)
		} else {
			div.Width(gap).Cursor(ui.CursorResizeColumn)
		}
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
		if div.DoubleClicked() {
			n.Ratio = 0.5
			a.changed()
		}
		if div.Hovered() || div.Dragging() || div.Pressed() {
			div.Draw(func(p *ui.Painter, r ui.Rect) {
				if n.Vertical {
					p.Fill(ui.Rect{X: r.X + r.W/2 - 18, Y: r.Y + r.H/2 - 1.5, W: 36, H: 3}, k.iconMuted.Alpha(0.6), 1.5)
				} else {
					p.Fill(ui.Rect{X: r.X + r.W/2 - 1.5, Y: r.Y + r.H/2 - 18, W: 3, H: 36}, k.iconMuted.Alpha(0.6), 1.5)
				}
			})
		}
		a.node(c, k, t, second).Grow(1 - ratio).Basis(0).MinWidth(0).MinHeight(0)
	})
	return box
}

// styleCard gives a card the panes' face: their fill, border, corners and
// shadow. border is its own, except a plain one in light opaque windows,
// which takes the theme's. It returns the opacity of the card's fill, for
// content that paints its own background.
func styleCard(c *ui.Context, k *colors, card ui.Element, border ui.Color) float32 {
	fill := k.card
	opacity := float32(fill.A) / 255
	if k.themed {
		// A theme's cards are its own opaque face, light or dark.
	} else if c.Vibrancy() {
		fill = ui.Transparent
	} else if !c.Theme().Dark {
		fill, opacity = ui.Hex("#ffffff"), 1
		if border != k.focusBorder && border != k.attention {
			border = c.Theme().Border
		}
	}
	card.Radius(cardR).Clip().Background(fill).Border(1.5, border).
		Shadow(0, 1, 2, 0, k.shadow).
		Shadow(0, 6, 22, -2, k.shadow)
	return opacity
}

// paneCard draws a pane: a card with a header over its picker or terminal.
func (a *App) paneCard(c *ui.Context, k *colors, t *Tab, p *Pane) ui.Element {
	card := ui.Column(c.Key(p.ID)).Radius(cardR).Clip().MinWidth(0).MinHeight(0)
	contentOpacity := styleCard(c, k, card, a.paneBorder(k, t, p))
	hovered := card.Hovered()
	// The whole card accepts pane moves, so native and plugin content does
	// not need to know about the host's split tree.
	x, y, _ := card.PointerPosition()
	if dragged, over := ui.DragOver[*Pane](card); over && dragged != p && dragged.Tab == t && t.Zoom == nil {
		place := paneDropAt(x, y, card.Bounds().W, card.Bounds().H)
		card.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			drawPaneDropTargets(painter, r, place, c.Theme().Dark, k)
		})
	}
	if dragged, dropped := ui.Drop[*Pane](card); dropped {
		place := paneDropAt(x, y, card.Bounds().W, card.Bounds().H)
		a.later(c, func() { a.movePane(dragged, p, place) })
	}
	card.Children(func() {
		a.paneHeader(c, k, t, p, hovered)
		body := ui.Box(c).Grow(1).MinHeight(0).Padding(0, 5, 6, 5)
		body.Children(func() {
			if p.empty {
				a.emptyPaneView(c, k, t, p)
				return
			}
			if p.unavailableKind != "" {
				ui.Text(c, "Pane plugin unavailable: "+p.unavailableKind).TextColor(k.textMuted)
				return
			}
			if p.instance != nil {
				if binding, ok := paneBindings[p.instance.Kind()]; ok {
					binding.render(a, c, k, t, p, contentOpacity)
				}
			}
		})
	})
	p.bounds = card.Bounds()
	if card.FocusWithin() && t.Focus != p && a.focusReq == nil {
		t.setFocus(p)
		a.changed()
	}
	if card.Pressed() && t.Focus != p {
		t.setFocus(p)
		a.focusReq = p
	}
	return card
}

func (a *App) renderTerminal(c *ui.Context, t *Tab, p *Pane) {
	if p.terminal() == nil {
		return
	}
	tv := terminalplugin.View(c, p.terminal())
	if a.focusReq == p && a.tab() == t {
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
func (a *App) paneBorder(k *colors, t *Tab, p *Pane) ui.Color {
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
func (a *App) paneHeader(c *ui.Context, k *colors, t *Tab, p *Pane, hovered bool) {
	name, detail := p.label()
	prog := paneProgram(p)
	h := ui.Row(c).Height(headerH).Padding(0, 8, 0, 12).Gap(7).AlignItems(ui.Center).MinWidth(0)
	if h.DoubleClicked() {
		t.setFocus(p)
		a.toggleZoom()
	}
	if h.Clicked() {
		t.setFocus(p)
		a.focusReq = p
	}
	h.Children(func() {
		grip := ui.Box(c.Key("move-pane")).Size(14, 22).Center().Cursor(ui.CursorGrab).
			Role(ui.RoleButton).Label("Move pane").Tooltip(movePaneTip()).Disabled(t.Zoom != nil)
		if t.Zoom == nil {
			grip.Drag(p)
		}
		if grip.Dragging() {
			grip.Cursor(ui.CursorGrabbing).Opacity(0.55)
		}
		grip.Children(func() {
			ui.Icon(c, icon("grip-vertical")).Size(13, 13).TextColor(k.iconMuted)
		})
		iconColor := k.text
		if p.empty {
			iconColor = prog.TileFg
		}
		ui.Icon(c, programIcon(prog.Glyph)).Size(14.5, 14.5).TextColor(iconColor)
		ui.Row(c).Grow(1).MinWidth(0).Gap(5).AlignItems(ui.Center).ClipX().Children(func() {
			ui.Text(c, name).FontSize(12.5).FontWeight(600).TextColor(k.text).SingleLine().Ellipsis("…").Shrink(0).MaxWidthPercent(80)
			if detail != "" {
				ui.Text(c, detail).FontSize(12.5).FontWeight(500).TextColor(k.text.Alpha(0.86)).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			}
			a.activityBadge(c, k, p)
		})
		show := hovered
		ui.Row(c).Gap(1).AlignItems(ui.Center).Opacity(map[bool]float32{true: 1, false: 0}[show]).Children(func() {
			if !show {
				return
			}
			if iconButton(c, k, "columns-2", "Split Right", 26, 16).Tooltip(tip("Split Right", &cmdSplitRight)).Clicked() {
				t.setFocus(p)
				a.split(false)
			}
			if iconButton(c, k, "rows-2", "Split Down", 26, 16).Tooltip(tip("Split Down", &cmdSplitDown)).Clicked() {
				t.setFocus(p)
				a.split(true)
			}
			zoom, label := "maximize-2", "Zoom"
			if t.Zoom == p {
				zoom, label = "minimize-2", "Unzoom"
			}
			if iconButton(c, k, zoom, "Zoom", 26, 16).Tooltip(tip(label, &cmdZoom)).Clicked() {
				t.setFocus(p)
				a.toggleZoom()
			}
			if iconButton(c, k, "x", "Close Pane", 26, 17).Tooltip(tip("Close Pane", &cmdClosePane)).Clicked() {
				a.later(c, func() { a.requestClosePane(p) })
			}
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

func (a *App) statusOf(c *ui.Context, p *Pane) status {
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
		c.After(activeFor - since)
		return statusRunning
	}
	return statusQuiet
}

// activityBadge shows what a pane does: a pulse while its program
// prints, a dot when it asks for attention.
func (a *App) activityBadge(c *ui.Context, k *colors, p *Pane) {
	switch a.statusOf(c, p) {
	case statusRunning:
		activityDot(c, k.busy, 6)
	case statusBlocked:
		ui.Box(c).Size(8, 8).Radius(4).Background(k.attention).Margin(0, 0, 0, 2).Tooltip(strings.TrimSpace("Needs you: " + p.waitingText()))
	case statusAttention:
		ui.Box(c).Size(7, 7).Radius(4).Background(k.attention).Margin(0, 0, 0, 2).Tooltip("Needs attention")
	}
}

// activityDot is the dot of a program printing: a solid dot in a soft
// halo. It does not animate, as drawing frames all along would cost more
// than it tells.
func activityDot(c *ui.Context, col ui.Color, size float32) ui.Element {
	e := ui.Box(c).Size(size+6, size+6).Margin(0, 0, 0, 1).Tooltip("Printing")
	e.Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		halo := size/2 + 2.5
		p.Fill(ui.Rect{X: cx - halo, Y: cy - halo, W: 2 * halo, H: 2 * halo}, col.Alpha(0.22), halo)
		p.Fill(ui.Rect{X: cx - size/2, Y: cy - size/2, W: size, H: size}, col, size/2)
	})
	return e
}

// errorBanner shows what went wrong with the server.
func (a *App) errorBanner(c *ui.Context, k *colors) {
	ui.Overlay(c, func() {
		ui.Row(c).Absolute().Bottom(18).Left(0).Right(0).Justify(ui.Center).PassThrough().Children(func() {
			ui.Row(c).Gap(10).Padding(8, 10, 8, 14).Radius(12).Background(k.panel).Border(1, k.panelBorder).
				Shadow(0, 8, 24, 0, k.shadowFocused).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Background(ui.Hex("#ef4444"))
				ui.Text(c, a.err).FontSize(12.5).TextColor(k.text).MaxWidth(520)
				if state, _ := a.hostState(a.current); a.lost != "" || state == connLost || state == connFailed && a.switching == "" {
					if ui.Button(c.Key("reconnect"), "Reconnect").Clicked() {
						a.reconnect()
					}
				}
				if iconButton(c, k, "x", "Dismiss", 22, 14).Clicked() {
					a.err, a.lost = "", ""
				}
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
