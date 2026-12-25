package desktop

import (
	"image"
	"image/color"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
	"rsc.io/qr"
)

// The pairing window shows a QR code a phone scans to pair at once, and the
// short code to type for one that can't scan. A phone's first time, it
// shows instead the QR code of the setup page, which installs Larik's
// certificate so that the phone trusts the server. It opens from the tray, the
// command palette and `larik desktop phone pair`, and says when a phone
// paired.

// pairWindow is the open pairing window and what it shows.
type pairWindow struct {
	win  *mygo.Window
	info pairing
	qr   *ui.Bitmap
	// setupQR is the setup page's QR code, shown while setup is on.
	setupQR *ui.Bitmap
	setup   bool
	paired  string // the name of the phone that paired, once one did
	err     string
}

// qrImage draws text as a QR code, one pixel a module, with the quiet zone
// of four modules around it that scanners need.
func qrImage(text string) (image.Image, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	const quiet = 4
	n := code.Size + 2*quiet
	img := image.NewGray(image.Rect(0, 0, n, n))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	for y := range code.Size {
		for x := range code.Size {
			if code.Black(x, y) {
				img.SetGray(x+quiet, y+quiet, color.Gray{})
			}
		}
	}
	return img, nil
}

// showPairWindow opens a pairing and shows it, or brings the window
// forward.
func (a *App) showPairWindow() error {
	if a.pairWin != nil && a.pairWin.paired == "" {
		a.pairWin.win.Show()
		a.pairWin.win.Focus()
		return nil
	}
	if a.pairWin != nil {
		a.pairWin.win.Close()
	}
	p := &pairWindow{}
	if err := a.newPairing(p); err != nil {
		return err
	}
	opts := mygo.WindowOptions{Title: "Pair a Phone", Width: 380, Height: 640,
		MinWidth: 380, MinHeight: 640, MaxWidth: 380, MaxHeight: 640,
		DisableFullScreen: true, Hidden: true, Content: ui.View(a.pairView)}
	w := mygo.NewWindow(opts)
	p.win = w
	a.pairWin = p
	w.OnClosed(func() {
		// A pairing nobody finished stops working with its window.
		if p.paired == "" {
			a.phone.closePairing()
		}
		if a.pairWin == p {
			a.pairWin = nil
		}
	})
	w.Show()
	w.Focus()
	return nil
}

// newPairing opens a fresh pairing in p, for a new window or New Code.
func (a *App) newPairing(p *pairWindow) error {
	info, err := a.phone.openPairing()
	if err != nil {
		return err
	}
	img, err := qrImage(info.Link)
	if err != nil {
		a.phone.closePairing()
		return err
	}
	setup, err := qrImage(info.Setup)
	if err != nil {
		a.phone.closePairing()
		return err
	}
	p.info, p.qr, p.setupQR, p.paired, p.err = info, ui.NewBitmap(img).Pixelated(), ui.NewBitmap(setup).Pixelated(), "", ""
	return nil
}

// phonePaired shows in the window that a phone paired.
func (a *App) phonePaired(name string) {
	if p := a.pairWin; p != nil {
		p.paired = name
		p.win.Update(a.bump)
	}
}

// pairLook is what the pairing window shows, made anew as it changes.
type pairLook struct {
	dark      bool
	paired    string
	setup     bool
	err, code string
	expired   bool
}

func (a *App) pairView() {
	c := ui.Current()
	rev := a.revision()
	c.Root().ObserveInput(func(ui.InputEvent) { a.bump() })
	ui.Watch(pane.Live(rev, func() string { return activeTheme().id }), func(string, string) { applyDesktopTheme() })
	p := a.pairWin
	look := func() pairLook {
		rev.Track()
		l := pairLook{dark: c.Theme().Dark}
		if p != nil {
			l.paired, l.setup, l.err, l.code = p.paired, p.setup, p.err, p.info.Code
			l.expired = time.Now().After(p.info.Expires)
		}
		return l
	}
	ui.DynamicOn(look, func(l pairLook) {
		bg := s.Hex("#f5f5f7")
		if l.dark {
			bg = s.Hex("#1c1c1e")
		}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg), s.Padding(28, 24), s.Gap(14), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			if p == nil {
				return
			}
			if p.paired != "" {
				ui.Icon(icon("check")).Style(s.Width(44), s.Height(44), s.TextColor(s.Palette.Success))
				ui.Text(p.paired+" is paired").Style(s.FontSize(17), s.FontWeight(s.Bold))
				ui.Text("It can follow your sessions now. Unpair it any time with larik desktop phone revoke.").
					Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.MaxWidth(300), s.LineHeight(1.4))
				ui.Button("Done").Key("pair-done").OnClick(func() {
					p.win.Close()
				})
				return
			}
			if p.setup {
				a.pairSetupView(p)
				return
			}
			// Past its time the code no longer pairs: say so, and offer a
			// new one.
			if l.expired && p.err == "" {
				p.err = "This code has expired. Choose New Code."
			} else if !l.expired {
				c.After(time.Until(p.info.Expires)+time.Second, a.bump)
			}
			ui.Text("Pair a Phone").Style(s.FontSize(17), s.FontWeight(s.Bold))
			ui.Text("Scan this with your phone’s camera. It opens Larik and pairs, with nothing to type.").
				Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.MaxWidth(300), s.LineHeight(1.4))
			// White behind the code in both themes: scanners want dark on light.
			ui.Column().Style(s.Background(s.Hex("#ffffff")), s.Radius(14), s.Padding(10)).Children(func() {
				ui.Image(p.qr).Style(s.Width(236), s.Height(236))
			})
			ui.Text("Can’t scan? Open "+p.info.URL+" and enter").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			ui.Text(p.info.Code).Style(s.FontSize(22), s.FontWeight(s.Bold))
			ui.Text("Same network only. Works once, until "+p.info.Expires.Format("15:04")+".").
				Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.MaxWidth(300), s.LineHeight(1.35))
			ui.Button("First Time on This Phone?").Key("pair-setup").OnClick(func() {
				p.setup = true
				a.bump()
			})
			if p.err != "" {
				ui.Text(p.err).Style(s.FontSize(11.5), s.TextColor(s.Palette.Danger))
			}
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("New Code").Key("pair-new").OnClick(func() {
					if err := a.newPairing(p); err != nil {
						p.err = err.Error()
					}
					a.bump()
				})
				ui.Button("Close").Key("pair-close").OnClick(func() {
					p.win.Close()
				})
			})
		})
	})
}

// pairSetupView shows the setup page's QR code: a phone's first time, it
// installs Larik's certificate there, then scans the pairing code.
func (a *App) pairSetupView(p *pairWindow) {
	ui.Text("Set Up a Phone").Style(s.FontSize(17), s.FontWeight(s.Bold))
	ui.Text("Once per phone: scan this to install Larik’s certificate, so the phone trusts Larik Desktop’s encrypted connection. Then come back and scan the pairing code.").
		Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.MaxWidth(300), s.LineHeight(1.4))
	ui.Column().Style(s.Background(s.Hex("#ffffff")), s.Radius(14), s.Padding(10)).Children(func() {
		ui.Image(p.setupQR).Style(s.Width(200), s.Height(200))
	})
	ui.Text("Or open "+p.info.Setup).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.Text("Certificate SHA-256, as the phone’s settings show it:").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	ui.Text(p.info.Fingerprint).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.MaxWidth(320), s.LineHeight(1.35))
	ui.Button("Back to Pairing").Key("pair-setup-back").OnClick(func() {
		p.setup = false
		a.bump()
	})
}
