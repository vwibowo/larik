package desktop

import (
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
	terminalplugin "larik/internal/desktop/plugins/terminal"
)

const (
	gap       = 8  // between panes, and around them
	titleH    = 44 // the title bar
	cardR     = 12 // the panes' corners
	headerH   = 33 // the panes' headers
	activeFor = 1500 * time.Millisecond
)

// revision is the signal the window's bindings follow for Desktop's plain
// state: a change to the tabs, panes or preferences shows once it bumps.
func (a *App) revision() *pane.Rev {
	if a.rev == nil {
		a.rev = pane.NewRev()
	}
	if a.postTo == nil {
		// The first view made of the App runs what goroutines post, as
		// the main window does.
		if c := runningContext(); c != nil {
			a.runPostedIn(c)
		}
	}
	return a.rev
}

// runPostedIn has the window of c run what goroutines post.
func (a *App) runPostedIn(c *ui.Context) {
	a.postMu.Lock()
	a.postTo = c
	a.postMu.Unlock()
	if frameBumps {
		// Made outside the view, the loop lasts as long as the window.
		c.Post(func() {
			ui.OnFrame(func(ui.Frame) bool {
				a.runPosted()
				a.revision().Bump()
				return true
			})
		})
	}
}

// frameBumps bumps the revision in every frame, for tests that change
// Desktop's state directly, as the app's handlers and watchers would
// with a bump.
var frameBumps bool

// bump has the window show the state as it is now, once the event being
// handled is done: it is safe to call anywhere on the main thread, as
// while a view is made, and calls coming together bump once.
func (a *App) bump() {
	if a.bumpDue {
		return
	}
	a.bumpDue = true
	a.postNext(func() {
		a.bumpDue = false
		a.revision().Bump()
	})
}

// postNext runs fn on the window's thread after what runs now: in the
// window whose handler, effect or view runs, else the main window, else
// with the changes posted for the next view.
func (a *App) postNext(fn func()) {
	if c := runningContext(); c != nil {
		c.Post(fn)
	} else if a.ctx != nil {
		a.ctx.Post(fn)
	} else {
		a.post(fn)
	}
}

// runningContext is the context of the window whose code runs now, or nil
// outside any window.
func runningContext() (c *ui.Context) {
	defer func() {
		if recover() != nil {
			c = nil
		}
	}()
	return ui.Current()
}

// windowLook is what the window's elements are made for: the theme and its
// appearance. Changing it makes them anew, in its colors.
type windowLook struct {
	name string
	dark bool
}

func (a *App) view() {
	c := ui.Current()
	a.ctx = c
	a.runPostedIn(c)
	a.bumpDue = false
	rev := a.revision()
	// Every key and press the window takes may change Desktop's plain
	// state: what reads it follows once the event is handled.
	c.Root().ObserveInput(func(ui.InputEvent) { a.bump() })
	a.runPosted()
	ui.Watch(pane.Live(rev, func() string { return activeTheme().id }), func(string, string) { applyDesktopTheme() })
	c.Root().Style(s.Background(func() s.Color {
		rev.Track()
		k := colorsOf()
		switch {
		case k.themed:
			return k.window
		case c.Vibrancy().Get():
			return s.Transparent
		case c.Theme().Dark:
			return ui.DarkTheme().Background
		}
		return s.Hex("#f5f5f7")
	}))
	size := c.Size()
	ui.Watch(func() float32 { return size.Get().Width }, func(w, _ float32) {
		a.windowWidth = w
		rev.Bump()
	})
	ui.Watch(func() bool { return a.win == nil || c.WindowActive().Get() }, func(on, _ bool) {
		a.focusedWin = on
		rev.Bump()
	})
	ui.DynamicOn(func() windowLook { rev.Track(); return windowLook{activeTheme().id, c.Theme().Dark} }, func(windowLook) {
		k := colorsOf()
		// The title bar runs the window's width; under it the sidebar, a
		// card like the panes', sits left of them, the divider in the gap
		// between.
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(func() {
			a.titleBar(k)
			ui.Row().Key("sidebar-split").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Align(s.Stretch), s.Padding(0, gap, gap, gap)).Children(func() {
				ui.Show(pane.Bool(rev, func() bool { return a.sidebarVisible(a.windowWidth) }), func() {
					a.sidebarSplit(k)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Height(s.Fill)).Children(func() {
					ui.DynamicOn(pane.Live(rev, a.tab), func(t *Tab) {
						if t != nil {
							a.tabContent(k, t)
						}
					})
				})
			})
		})
		ui.Show(pane.Bool(rev, func() bool { return a.err != "" }), func() { a.errorBanner(k) })
		a.palette(k)
		a.cheatSheet(k)
	})
	a.shortcuts()
	a.filesDialogs()
	// What the window does as the state changes: the sidebar's width and
	// the layout saved a moment after the last change, the browser's menu,
	// and the window's title.
	ui.Watch(rev.Get, func(uint64, uint64) {
		a.updateBrowserMenu()
		if !a.sidebarWidthDue.IsZero() {
			if wait := a.sidebarWidthDue.Sub(c.Now()); wait > 0 {
				c.After(wait, a.bump)
			} else {
				a.sidebarWidthDue = time.Time{}
				a.savePreferences()
			}
		}
		if a.saveDue {
			if wait := time.Second - time.Since(a.lastSave); wait > 0 {
				c.After(wait, a.bump)
			} else {
				a.save()
			}
		}
	})
	// The window's title, which the Window menu and Mission Control show,
	// is the active tab's.
	ui.Watch(pane.Live(rev, func() string {
		if t := a.tab(); t != nil {
			name, detail := t.label()
			return strings.TrimSpace(name + " " + detail)
		}
		return ""
	}), func(title, _ string) {
		if title != "" && title != a.title && a.win != nil {
			a.title = title
			a.win.SetTitle(title)
		}
	})
}

// sidebarSplit lays out the sidebar card left of the panes, with a divider
// in the gap between them drawn as the panes' own: unseen until hovered,
// then a short grip at its middle. Dragging it, or the arrows once it has
// the focus, resizes the sidebar; a double click puts back the default.
func (a *App) sidebarSplit(k *colors) {
	c := ui.Current()
	rev := a.revision()
	width := func() float32 {
		rev.Track()
		return min(prefs.SidebarWidth, sidebarWidthLimit(a.windowWidth))
	}
	set := func(w float32) {
		limit := sidebarWidthLimit(a.windowWidth)
		w = min(max(w, sidebarMinWidth), limit)
		if w == min(prefs.SidebarWidth, limit) {
			return
		}
		prefs.SidebarWidth = w
		a.sidebarWidthDue = c.Now().Add(350 * time.Millisecond)
		rev.Bump()
	}
	ui.Box().Key("sidebar-slot").Style(s.Width(width), s.NoShrink(true), s.MinHeight(0)).Children(func() {
		a.sidebarView(k)
	})
	div := splitHandle(k, "sidebar-divider", false, func(d float32) {
		set(min(prefs.SidebarWidth, sidebarWidthLimit(a.windowWidth)) + d)
	}, func() { set(defaultSidebarWidth) })
	div.Focusable().FocusRing(false).
		OnShortcut(0, ui.KeyLeft, func() { set(width() - 10) }).
		OnShortcut(0, ui.KeyRight, func() { set(width() + 10) })
}

// splitHandle is a divider in the gap between two parts: unseen until
// hovered, pressed or focused, then a short grip at its middle. drag gets
// the pointer's moves across it, in DIPs, and a double click runs reset.
func splitHandle(k *colors, key string, vertical bool, drag func(d float32), reset func()) ui.Element {
	hover, held, focused := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	var last float32
	div := ui.Box().Key(key).Role(ui.RoleSplitter).Label("Divider")
	if vertical {
		div.Style(s.Height(gap), s.Width(s.Fill), s.Cursor(s.CursorResizeRow))
	} else {
		div.Style(s.Width(gap), s.Height(s.Fill), s.Cursor(s.CursorResizeColumn))
	}
	div.Style(s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))
	div.OnHover(hover.Set).OnFocus(focused.Set).OnPointer(func(ev ui.PointerEvent) {
		pos := ev.Window.X
		if vertical {
			pos = ev.Window.Y
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks == 2 {
				reset()
				return
			}
			held.Set(true)
			last = pos
		case ui.PointerMove:
			if held.Peek() && pos != last {
				drag(pos - last)
				last = pos
			}
		case ui.PointerRelease, ui.PointerCancel:
			held.Set(false)
		}
	})
	div.Children(func() {
		grip := ui.Box().Style(s.Radius(1.5), s.Background(k.iconMuted.Alpha(0.6)), s.Opacity(func() float32 {
			if hover.Get() || held.Get() || focused.Get() {
				return 1
			}
			return 0
		}))
		if vertical {
			grip.Style(s.Width(36), s.Height(3))
		} else {
			grip.Style(s.Width(3), s.Height(36))
		}
	})
	return div
}

// titleBar draws the title bar under the window's controls: the host,
// the tabs, and the buttons of the command palette and a new tab.
func (a *App) titleBar(k *colors) {
	c := ui.Current()
	rev := a.revision()
	bar := c.TitleBar()
	padding := s.Dynamic(func() s.Attr {
		b := bar.Get()
		left := float32(12)
		if b.Left > 0 {
			left = b.Left + 14 // past the window's controls
		}
		return s.Padding(0, max(b.Right, 10), 0, left)
	})
	ui.Row().Style(s.Height(titleH), padding, s.Gap(14), s.Align(s.Center)).DragWindow().Children(func() {
		a.sidebarToggle(k)
		a.hostChip(k)
		ui.Show(pane.Bool(rev, func() bool { return !a.tabStripHidden() }), func() { a.tabStrip(k) })
		// The title bar between the tabs and the buttons, which drags the
		// window, and a double click on which zooms it.
		ui.Spacer().Style(s.MinWidth(titleFree - 14))
		ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			iconButton(k, "command", "Command Palette", 30, 17).Tooltip(pane.Live(rev, func() string { return tip("Command Palette", &cmdPalette) })).
				OnClick(a.openPalette)
			ui.Show(pane.Bool(rev, func() bool { return !a.isRemote() }), func() {
				iconButton(k, "users", "Workspace", 30, 17).Tooltip(pane.Live(rev, func() string { return tip("Workspace: your AI team's task board", &cmdWorkspace) })).
					OnClick(a.openWorkspace)
			})
			iconButton(k, "plus", "New Tab", 30, 19).Tooltip(pane.Live(rev, func() string { return tip("New Tab", &cmdNewTab) })).OnClick(func() {
				a.newTab(a.currentDir())
			})
		})
	})
}

func (a *App) sidebarToggle(k *colors) {
	rev := a.revision()
	narrow := func() bool { return a.windowWidth > 0 && a.windowWidth < sidebarMinRoom }
	label := pane.Live(rev, func() string {
		switch {
		case narrow():
			return "Widen window to show Sidebar"
		case a.sidebarVisible(a.windowWidth):
			return "Hide Sidebar"
		}
		return "Show Sidebar"
	})
	b := ui.ButtonBase().Key("sidebar-toggle").Style(s.Width(30), s.Height(30), s.Align(s.Center), s.Justify(s.Center), s.Radius(7), s.Hover(s.Background(k.hover))).
		Role(ui.RoleButton).Label(label).Tooltip(pane.Live(rev, func() string {
		tip := label()
		if keys := effectiveKeys(&cmdSidebar); keys != "" && !narrow() {
			tip += "  " + keys
		}
		return tip
	})).Disabled(pane.Bool(rev, narrow))
	b.Children(func() {
		ui.Icon(icon("columns-2")).Style(s.Width(16), s.Height(16), s.TextColor(k.iconMuted))
	})
	b.OnClick(a.toggleSidebar)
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
	b := ui.Box().Style(s.Width(size), s.Height(size), s.Align(s.Center), s.Justify(s.Center), s.Radius(size/2.6), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(k.hover)), s.Pressed(s.Background(k.pressed)),
		ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}})).
		Role(ui.RoleButton).Label(label)
	hovered := ui.NewSignal(false)
	b.OnHover(hovered.Set)
	b.Children(func() {
		glyph(name, iconSize, func() s.Color {
			if hovered.Get() {
				return k.text
			}
			return k.iconMuted
		})
	})
	return b
}

// placed is where a pane or a divider of a tab goes, in the tab's box.
type placed struct {
	x, y, w, h float32
}

// layoutTab places the panes and dividers of a tab's tree of splits in a
// box w×h: each split gives its first part ratio of the room left by the
// gap between them.
func layoutTab(t *Tab, w, h float32) (panes map[*Pane]placed, dividers map[*Node]placed) {
	panes, dividers = map[*Pane]placed{}, map[*Node]placed{}
	var place func(n *Node, r placed)
	place = func(n *Node, r placed) {
		if n == nil {
			return
		}
		if n.Pane != nil {
			panes[n.Pane] = r
			return
		}
		if n.Vertical {
			first := max(0, (r.h-gap)*n.Ratio)
			place(n.A, placed{r.x, r.y, r.w, first})
			dividers[n] = placed{r.x, r.y + first, r.w, gap}
			place(n.B, placed{r.x, r.y + first + gap, r.w, max(0, r.h-first-gap)})
			return
		}
		first := max(0, (r.w-gap)*n.Ratio)
		place(n.A, placed{r.x, r.y, first, r.h})
		dividers[n] = placed{r.x + first, r.y, gap, r.h}
		place(n.B, placed{r.x + first + gap, r.y, max(0, r.w-first-gap), r.h})
	}
	place(t.Root, placed{0, 0, w, h})
	return panes, dividers
}

// tabPanes are the panes of a tab's tree, in order.
func tabPanes(t *Tab) []*Pane {
	var out []*Pane
	var walk func(n *Node)
	walk = func(n *Node) {
		switch {
		case n == nil:
		case n.Pane != nil:
			out = append(out, n.Pane)
		default:
			walk(n.A)
			walk(n.B)
		}
	}
	walk(t.Root)
	return out
}

// tabSplits are the splits of a tab's tree.
func tabSplits(t *Tab) []*Node {
	var out []*Node
	var walk func(n *Node)
	walk = func(n *Node) {
		if n == nil || n.Pane != nil {
			return
		}
		out = append(out, n)
		walk(n.A)
		walk(n.B)
	}
	walk(t.Root)
	return out
}

// tabContent lays out the panes of a tab, or the one zoomed. Each pane's
// card is made once and placed where the tree of splits puts it, so that
// splitting, moving or zooming leaves its terminal or page as it is.
func (a *App) tabContent(k *colors, t *Tab) {
	rev := a.revision()
	c := ui.Current()
	box := ui.Box().Key(t.ID).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))
	measured := box.Size()
	// The box's size is the last frame's: before its first, it is what
	// the window leaves it, so that no pane, nor its terminal, starts at
	// nothing.
	size := func() ui.Size {
		if sz := measured.Get(); sz.Width > 0 || sz.Height > 0 {
			return sz
		}
		win := c.Size().Get()
		w := win.Width - 2*gap
		if a.sidebarVisible(win.Width) {
			w -= min(prefs.SidebarWidth, sidebarWidthLimit(win.Width)) + gap
		}
		return ui.Size{Width: max(w, 0), Height: max(win.Height-titleH-gap, 0)}
	}
	layout := func() (map[*Pane]placed, map[*Node]placed) {
		rev.Track()
		sz := size()
		return layoutTab(t, sz.Width, sz.Height)
	}
	box.Children(func() {
		ui.For(pane.Live(rev, func() []*Node { return tabSplits(t) }), func(n *Node) *Node { return n }, func(n *Node) {
			at := func() placed { _, d := layout(); return d[n] }
			div := splitHandle(k, "divider", n.Vertical, func(d float32) {
				total := measured.Peek().Width - gap
				if n.Vertical {
					total = measured.Peek().Height - gap
				}
				if t.Zoom == nil && total > 0 {
					n.Ratio = min(max(n.Ratio+d/total, 0.08), 0.92)
					a.changed()
					rev.Bump()
				}
			}, func() {
				n.Ratio = 0.5
				a.changed()
				rev.Bump()
			})
			div.Style(s.Position(s.Absolute),
				s.Left(func() float32 { return at().x }), s.Top(func() float32 { return at().y }),
				s.Width(func() float32 { return at().w }), s.Height(func() float32 { return at().h }),
				s.Invisible(pane.Bool(rev, func() bool { return t.Zoom != nil })))
		})
		ui.For(pane.Live(rev, func() []*Pane { return tabPanes(t) }), func(p *Pane) *Pane { return p }, func(p *Pane) {
			at := func() placed {
				// Tracked before the zoomed case returns, so that unzooming
				// places the pane again: that path reads no other state
				// the revision follows.
				rev.Track()
				if t.Zoom == p {
					sz := size()
					return placed{0, 0, sz.Width, sz.Height}
				}
				panes, _ := layout()
				return panes[p]
			}
			a.paneCard(k, t, p).Style(s.Position(s.Absolute),
				s.Left(func() float32 { return at().x }), s.Top(func() float32 { return at().y }),
				s.Width(func() float32 { return at().w }), s.Height(func() float32 { return at().h }),
				s.Invisible(pane.Bool(rev, func() bool { return t.Zoom != nil && t.Zoom != p })))
		})
	})
}

// cardFace is the panes' face: their fill, border, corners and shadow.
// border is its own, except a plain one in light opaque windows, which
// takes the theme's. opacity is that of the card's fill, for content that
// paints its own background.
func cardFace(k *colors, border s.Color) (attrs s.Attr, opacity float32) {
	c := ui.Current()
	fill := k.card
	opacity = float32(fill.A) / 255
	switch {
	case k.themed:
		// A theme's cards are its own opaque face, light or dark.
	case c.Vibrancy().Get():
		fill = s.Transparent
	case !c.Theme().Dark:
		fill, opacity = s.Hex("#ffffff"), 1
		if border != k.focusBorder && border != k.attention {
			border = s.Palette.Border
		}
	}
	return s.Of(s.Radius(cardR), s.Overflow(s.Clip), s.Background(fill), s.BorderWidth(1.5), s.BorderColor(border),
		s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: k.shadow}, s.BoxShadow{X: 0, Y: 6, Blur: 22, Spread: -2, Color: k.shadow})), opacity
}

// styleCard gives a card the panes' face, following border as the state
// changes, and returns the opacity of its fill.
func styleCard(k *colors, card ui.Element, border func() s.Color) float32 {
	_, opacity := cardFace(k, k.cardBorder)
	card.Style(s.Dynamic(func() s.Attr {
		attrs, _ := cardFace(k, border())
		return attrs
	}))
	return opacity
}

// paneBody is what a pane's card shows, made anew as it changes kind.
type paneBody struct {
	empty       bool
	unavailable string
	instance    any
}

// paneCard draws a pane: a card with a header over its picker or terminal.
func (a *App) paneCard(k *colors, t *Tab, p *Pane) ui.Element {
	c := ui.Current()
	rev := a.revision()
	card := ui.Column().Key(p.ID).Style(s.MinWidth(0), s.MinHeight(0))
	contentOpacity := styleCard(k, card, func() s.Color { rev.Track(); return a.paneBorder(k, t, p) })
	hovered := ui.NewSignal(false)
	card.OnHover(hovered.Set)
	// The whole card accepts pane moves, so native and plugin content does
	// not need to know about the host's split tree.
	dropAt := ui.NewSignal(paneDropNone)
	// Drags report where they are in the window; the drop targets are laid
	// out in the card.
	placeAt := func(at ui.Point) paneDropPlace {
		b := card.Bounds()
		return paneDropAt(at.X-b.X, at.Y-b.Y, b.W, b.H)
	}
	takes := func(dragged *Pane) bool { return dragged != p && dragged.Tab == t && t.Zoom == nil }
	card.OnDragOver(func(dragged *Pane, over bool) {
		if !over || !takes(dragged) {
			dropAt.Set(paneDropNone)
		}
	})
	card.OnDragMove(func(dragged *Pane, at ui.Point) {
		if takes(dragged) {
			dropAt.Set(placeAt(at))
		}
	})
	card.OnDrop(func(dragged *Pane, at ui.Point) {
		dropAt.Set(paneDropNone)
		place := placeAt(at)
		a.later(func() { a.movePane(dragged, p, place) })
	})
	card.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		if place := dropAt.Peek(); place != paneDropNone {
			drawPaneDropTargets(painter, r, place, c.Theme().Dark, k)
		}
	})
	ui.Watch(dropAt.Get, func(paneDropPlace, paneDropPlace) { card.Repaint() })
	ui.Watch(card.FocusWithin, func(in, _ bool) {
		if in && t.Focus != p && a.focusReq == nil {
			t.setFocus(p)
			a.changed()
			a.bump()
		}
	})
	card.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && t.Focus != p {
			t.setFocus(p)
			a.focusReq = p
			a.bump()
		}
	})
	ui.Watch(func() ui.Size { return card.Size().Get() }, func(sz, _ ui.Size) {
		b := card.Bounds()
		p.bounds = b
	})
	card.Children(func() {
		a.paneHeader(k, t, p, hovered)
		ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Padding(0, 5, 6, 5)).Children(func() {
			ui.DynamicOn(pane.Live(rev, func() paneBody { return paneBody{p.empty, p.unavailableKind, p.instance} }), func(b paneBody) {
				switch {
				case b.empty:
					a.emptyPaneView(k, t, p)
				case b.unavailable != "":
					ui.Text("Pane plugin unavailable: " + b.unavailable).Style(s.TextColor(k.textMuted))
				case p.instance != nil:
					if binding, ok := paneBindings[p.instance.Kind()]; ok {
						binding.render(a, k, t, p, contentOpacity)
					}
				}
			})
		})
		// The zone a dragged pane would land in is a pane of glass over
		// the card, gliding from zone to zone; drawPaneDropTargets
		// outlines the others.
		ui.Show(func() bool { return dropAt.Get() != paneDropNone }, func() {
			size := card.Size()
			zone := func() ui.Rect {
				sz := size.Get()
				return paneDropZone(ui.Rect{W: sz.Width, H: sz.Height}, dropAt.Get())
			}
			_, border := paneDropColors(c.Theme().Dark, k)
			ui.Box().Style(s.Position(s.Absolute), s.Radius(10), s.BorderWidth(1.5), s.BorderColor(border.Alpha(0.7)),
				s.Dynamic(func() s.Attr {
					z := zone()
					return s.Of(s.Left(z.X), s.Top(z.Y), s.Width(z.W), s.Height(z.H))
				}),
				ui.Animate(&ui.Transition{Position: true, Size: true, Animation: ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut}})).
				Role(ui.RoleNone).
				MaterialFunc(func() ui.Material {
					fill, _ := paneDropColors(c.Theme().Dark, k)
					return glass.Glass{Tint: fill.Alpha(0.3)}
				})
		})
	})
	return card
}

func (a *App) renderTerminal(t *Tab, p *Pane) {
	if p.terminal() == nil {
		return
	}
	rev := a.revision()
	tv := terminalplugin.View(p.terminal())
	ui.Watch(pane.Live(rev, func() bool { return a.focusReq == p && a.tab() == t }), func(want, _ bool) {
		if want {
			tv.Focus()
			a.focusReq = nil
		}
	})
	tv.OnFocus(func(in bool) {
		if !in {
			return
		}
		p.attention = false
		if t.Focus != p && a.focusReq == nil {
			t.setFocus(p)
			a.changed()
		}
		a.bump()
	})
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
func (a *App) paneHeader(k *colors, t *Tab, p *Pane, hovered *ui.Signal[bool]) {
	rev := a.revision()
	h := ui.Row().Style(s.Height(headerH), s.Padding(0, 8, 0, 12), s.Gap(7), s.Align(s.Center), s.MinWidth(0))
	h.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
			t.setFocus(p)
			a.toggleZoom()
			a.bump()
		}
	})
	h.OnClick(func() {
		t.setFocus(p)
		a.focusReq = p
	})
	h.Children(func() {
		zoomed := pane.Bool(rev, func() bool { return t.Zoom != nil })
		dragging := ui.NewSignal(false)
		grip := ui.Box().Key("move-pane").Style(s.Width(14), s.Height(22), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(func() s.CursorShape {
				if dragging.Get() {
					return s.CursorGrabbing
				}
				return s.CursorGrab
			}), s.Opacity(func() float32 {
				if dragging.Get() {
					return 0.55
				}
				return 1
			})).
			Role(ui.RoleButton).Label("Move pane").Tooltip(pane.Live(rev, movePaneTip)).Disabled(zoomed)
		grip.Drag(p).OnDragging(dragging.Set)
		grip.Children(func() {
			ui.Icon(icon("grip-vertical")).Style(s.Width(13), s.Height(13), s.TextColor(k.iconMuted))
		})
		ui.DynamicOn(pane.Live(rev, func() string { return paneProgram(p).Glyph }), func(string) {
			prog := paneProgram(p)
			ui.Icon(programIcon(prog.Glyph)).Style(s.Width(14.5), s.Height(14.5), s.TextColor(func() s.Color {
				rev.Track()
				if p.empty {
					return paneProgram(p).TileFg
				}
				return k.text
			}))
		})
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(5), s.Align(s.Center), s.Overflow(s.ClipX)).Children(func() {
			ui.Text(pane.Live(rev, func() string { name, _ := p.label(); return name })).
				Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(k.text), s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true), s.MaxWidth(s.Percent(80)))
			detail := pane.Live(rev, func() string { _, detail := p.label(); return detail })
			ui.Show(func() bool { return detail() != "" }, func() {
				ui.Text(detail).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(k.text.Alpha(0.86)), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
			})
			a.activityBadge(k, p)
		})
		ui.Row().Style(s.Gap(1), s.Align(s.Center)).Children(func() {
			ui.Show(hovered.Get, func() {
				iconButton(k, "columns-2", "Split Right", 26, 16).Tooltip(pane.Live(rev, func() string { return tip("Split Right", &cmdSplitRight) })).OnClick(func() {
					t.setFocus(p)
					a.split(false)
				})
				iconButton(k, "rows-2", "Split Down", 26, 16).Tooltip(pane.Live(rev, func() string { return tip("Split Down", &cmdSplitDown) })).OnClick(func() {
					t.setFocus(p)
					a.split(true)
				})
				zoomTip := pane.Live(rev, func() string {
					if t.Zoom == p {
						return tip("Unzoom", &cmdZoom)
					}
					return tip("Zoom", &cmdZoom)
				})
				ui.DynamicOn(pane.Live(rev, func() bool { return t.Zoom == p }), func(on bool) {
					name := "maximize-2"
					if on {
						name = "minimize-2"
					}
					iconButton(k, name, "Zoom", 26, 16).Tooltip(zoomTip).OnClick(func() {
						t.setFocus(p)
						a.toggleZoom()
					})
				})
				iconButton(k, "x", "Close Pane", 26, 17).Tooltip(pane.Live(rev, func() string { return tip("Close Pane", &cmdClosePane) })).OnClick(func() {
					a.later(func() { a.requestClosePane(p) })
				})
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
	if since := time.Since(last); since < activeFor {
		// The pulse goes once the program has been quiet a while.
		if a.ctx != nil {
			a.ctx.After(activeFor-since, a.bump)
		}
		return statusRunning
	}
	return statusQuiet
}

// activityBadge shows what a pane does: a pulse while its program
// prints, a dot when it asks for attention.
func (a *App) activityBadge(k *colors, p *Pane) {
	rev := a.revision()
	ui.DynamicOn(pane.Live(rev, func() status { return a.statusOf(p) }), func(st status) {
		switch st {
		case statusRunning:
			activityDot(k.busy, 6)
		case statusBlocked:
			ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(k.attention), s.Margin(0, 0, 0, 2)).
				Tooltip(pane.Live(rev, func() string { return strings.TrimSpace("Needs you: " + p.waitingText()) }))
		case statusAttention:
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(k.attention), s.Margin(0, 0, 0, 2)).Tooltip("Needs attention")
		}
	})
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
	rev := a.revision()
	ui.Overlay(func() {
		ui.Row().Style(s.Position(s.Absolute), s.Bottom(18), s.Left(0), s.Right(0), s.Justify(s.Center)).PassThrough(true).Children(func() {
			ui.Row().Style(s.Gap(10), s.Padding(8, 10, 8, 14), s.Radius(12), s.Background(k.panel), s.BorderWidth(1), s.BorderColor(k.panelBorder), s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: k.shadowFocused}), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(s.Hex("#ef4444")))
				ui.Text(pane.Live(rev, func() string { return a.err })).Style(s.FontSize(12.5), s.TextColor(k.text), s.MaxWidth(520))
				ui.Show(pane.Bool(rev, func() bool {
					state, _ := a.hostState(a.current)
					return a.lost != "" || state == connLost || state == connFailed && a.switching == ""
				}), func() {
					ui.Button("Reconnect").Key("reconnect").OnClick(a.reconnect)
				})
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
