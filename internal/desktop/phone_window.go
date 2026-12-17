package desktop

import (
	"image"
	"image/color"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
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
		p.win.Update(func() {})
	}
}

func (a *App) pairView(c *ui.Context) {
	applyDesktopTheme(c)
	t := c.Theme()
	p := a.pairWin
	bg := ui.Hex("#f5f5f7")
	if t.Dark {
		bg = ui.Hex("#1c1c1e")
	}
	ui.Column(c).Fill().Background(bg).Padding(28, 24).Gap(14).Center().Children(func() {
		if p == nil {
			return
		}
		if p.paired != "" {
			ui.Icon(c, icon("check")).Size(44, 44).TextColor(t.Success)
			ui.Text(c, p.paired+" is paired").FontSize(17).Bold()
			ui.Text(c, "It can follow your sessions now. Unpair it any time with larik desktop phone revoke.").
				FontSize(12.5).TextColor(t.TextMuted).MaxWidth(300).LineHeight(1.4)
			if ui.Button(c.Key("pair-done"), "Done").Clicked() {
				p.win.Close()
			}
			return
		}
		if p.setup {
			a.pairSetupView(c, p)
			return
		}
		ui.Text(c, "Pair a Phone").FontSize(17).Bold()
		ui.Text(c, "Scan this with your phone’s camera. It opens Larik and pairs, with nothing to type.").
			FontSize(12.5).TextColor(t.TextMuted).MaxWidth(300).LineHeight(1.4)
		// White behind the code in both themes: scanners want dark on light.
		ui.Column(c).Background(ui.Hex("#ffffff")).Radius(14).Padding(10).Children(func() {
			ui.Image(c, p.qr).Size(236, 236)
		})
		ui.Text(c, "Can’t scan? Open "+p.info.URL+" and enter").FontSize(12).TextColor(t.TextMuted)
		ui.Text(c, p.info.Code).FontSize(22).Bold()
		ui.Text(c, "Same network only. Works once, until "+p.info.Expires.Format("15:04")+".").
			FontSize(11).TextColor(t.TextMuted).MaxWidth(300).LineHeight(1.35)
		if ui.Button(c.Key("pair-setup"), "First Time on This Phone?").Clicked() {
			p.setup = true
		}
		if p.err != "" {
			ui.Text(c, p.err).FontSize(11.5).TextColor(t.Danger)
		}
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c.Key("pair-new"), "New Code").Clicked() {
				if err := a.newPairing(p); err != nil {
					p.err = err.Error()
				}
			}
			if ui.Button(c.Key("pair-close"), "Close").Clicked() {
				p.win.Close()
			}
		})
		// Past its time the code no longer pairs: say so, and offer a new one.
		if time.Now().After(p.info.Expires) && p.err == "" {
			p.err = "This code has expired. Choose New Code."
		}
	})
}

// pairSetupView shows the setup page's QR code: a phone's first time, it
// installs Larik's certificate there, then scans the pairing code.
func (a *App) pairSetupView(c *ui.Context, p *pairWindow) {
	t := c.Theme()
	ui.Text(c, "Set Up a Phone").FontSize(17).Bold()
	ui.Text(c, "Once per phone: scan this to install Larik’s certificate, so the phone trusts Larik Desktop’s encrypted connection. Then come back and scan the pairing code.").
		FontSize(12.5).TextColor(t.TextMuted).MaxWidth(300).LineHeight(1.4)
	ui.Column(c).Background(ui.Hex("#ffffff")).Radius(14).Padding(10).Children(func() {
		ui.Image(c, p.setupQR).Size(200, 200)
	})
	ui.Text(c, "Or open "+p.info.Setup).FontSize(12).TextColor(t.TextMuted)
	ui.Text(c, "Certificate SHA-256, as the phone’s settings show it:").FontSize(11).TextColor(t.TextMuted)
	ui.Text(c, p.info.Fingerprint).FontSize(10).TextColor(t.TextMuted).MaxWidth(320).LineHeight(1.35)
	if ui.Button(c.Key("pair-setup-back"), "Back to Pairing").Clicked() {
		p.setup = false
	}
}
