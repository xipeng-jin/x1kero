package main

import (
	"math"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"
)

// peek is the image a path printed in a pane shows while Command hovers
// it, in a flyout beside the path: the file, as of its modification time,
// decoded on a goroutine.
type peek struct {
	path string // the file, or for a host's, what finds it there
	name string // the file's name, as the caption says it
	mod  time.Time
	bm   *ui.Bitmap // nil while it decodes, or when it is no image
	// shown tells that a pane still hovers it; cleared when hover ends.
	shown  bool
	paneID string

	win           *mygo.Window // the flyout, once the bitmap is
	anchor        mygo.Rectangle
	pendingAnchor mygo.Rectangle
	w, h          int
}

// peekable are the extensions of the images ui.DecodeBitmap reads (PNG, JPEG, GIF).
var peekable = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true}

// filePeekPath returns the host path of a file:// hyperlink. URL.Path is
// already decoded once; decoding it again would corrupt literal percent
// escapes in a name. Windows conversion follows the pane's host, which may
// not be the machine showing it.
func filePeekPath(link string, windows bool) (string, bool) {
	if len(link) < len("file://") || !strings.EqualFold(link[:len("file://")], "file://") {
		return "", false
	}
	u, err := url.Parse(link)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || u.Opaque != "" || u.User != nil {
		return "", false
	}
	p, local := u.Path, strings.EqualFold(u.Host, "localhost")
	if u.Host != "" && !local {
		return "", false
	}
	if windows && len(p) >= 2 && (p[0] == '/' || p[0] == '\\') && (p[1] == '/' || p[1] == '\\') {
		// An empty or localhost authority can still leave a UNC path.
		return "", false
	}
	if windows && len(p) >= 3 && p[0] == '/' && p[2] == ':' &&
		('a' <= p[1] && p[1] <= 'z' || 'A' <= p[1] && p[1] <= 'Z') {
		// file:///C:/… has a URI slash, not part of the drive path.
		p = p[1:]
	}
	return p, p != ""
}

// maxPeekBytes keeps a huge file from being read whole for a glance.
const maxPeekBytes = 64 << 20

// The most a preview's picture takes, in DIPs; its padding, and the height
// of its caption.
const (
	peekW, peekH         = 360, 260
	peekPad, peekCaption = 6, 22
	// peekMinW leaves a small picture's caption room.
	peekMinW = 150
)

// imagePeek shows the image a path names, which Command hovers in a pane's
// terminal at at, in the terminal's coordinates, in a flyout below the
// path, or above it where the screen has no room below. term is the
// terminal's box in the window. A remote pane's image is its host's,
// which kerod there reads.
func (a *App) imagePeek(paneID, link string, at, term ui.Rect) {
	if !peekable[strings.ToLower(filepath.Ext(lineSuffix.ReplaceAllString(link, "")))] {
		a.clearPeek(paneID)
		return
	}
	if h := a.hostOf(paneID); h.remote() {
		a.remotePeek(h, paneID, link)
	} else if !a.localPeek(paneID, link) {
		a.clearPeek(paneID)
		return
	}
	a.peek.shown = true
	a.peek.paneID = paneID
	r := func(v float32) int { return int(math.Round(float64(v))) }
	anchor := mygo.Rectangle{X: r(term.X + at.X), Y: r(term.Y + at.Y), Width: r(at.W), Height: r(at.H)}
	a.peek.pendingAnchor = anchor
	if a.peek.bm == nil {
		return
	}
	a.showPeekBitmap()
}

func (a *App) showPeekBitmap() {
	if a.peek.bm == nil || !a.peek.shown || a.peek.pendingAnchor == (mygo.Rectangle{}) {
		return
	}
	w, h := peekSize(a.peek.bm)
	r := func(v float32) int { return int(math.Round(float64(v))) }
	a.showPeek(a.peek.pendingAnchor, r(max(w+2*peekPad, peekMinW)), r(h+peekPad+peekCaption))
}

// clearPeek closes the flyout when paneID no longer hovers a peekable image.
func (a *App) clearPeek(paneID string) {
	if a.peek.path == "" && a.peek.win == nil {
		return
	}
	if paneID != "" && a.peek.paneID != "" && a.peek.paneID != paneID {
		return
	}
	a.closePeek()
	a.peek = peek{}
	a.syncPeek()
}

// localPeek decodes the image of a path of this machine, as of its
// modification time, reporting whether there is one.
func (a *App) localPeek(paneID, link string) bool {
	path := a.resolvePath(paneID, link)
	if path == "" {
		return false
	}
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() || fi.Size() > maxPeekBytes {
		return false
	}
	if a.peek.path != path || !a.peek.mod.Equal(fi.ModTime()) {
		a.closePeek()
		a.peek = peek{path: path, name: filepath.Base(path), mod: fi.ModTime(), paneID: paneID}
		mod := fi.ModTime()
		go func() {
			data, err := os.ReadFile(path)
			if err != nil {
				return
			}
			bm, err := ui.DecodeBitmap(data)
			if err != nil {
				return
			}
			a.update(func() {
				if a.peek.path == path && a.peek.mod.Equal(mod) {
					a.peek.bm = bm
					a.showPeekBitmap()
					a.syncPeek()
				}
			})
		}()
	}
	return true
}

// remotePeek decodes the image of a path of a host, which its kerod
// finds (fs.stat) and reads (fs.read), once as long as it is hovered.
func (a *App) remotePeek(h *host, paneID, link string) {
	path, base := lineSuffix.ReplaceAllString(link, ""), a.workDir(paneID)
	key := h.name + "\x00" + base + "\x00" + path
	if a.peek.path == key {
		return
	}
	a.closePeek()
	a.peek = peek{path: key, name: pathpkg.Base(path), paneID: paneID}
	cl := h.cl
	if cl == nil {
		return
	}
	go func() {
		var st proto.FSStat
		if err := cl.Call("fs.stat", proto.FSStatParams{Path: path, Base: base}, &st); err != nil || !st.Exists || st.Dir || st.Size > maxPeekBytes {
			return
		}
		var r proto.FSRead
		if err := cl.Call("fs.read", proto.FSReadParams{Path: st.Path, Max: maxPeekBytes}, &r); err != nil {
			return
		}
		bm, err := ui.DecodeBitmap(r.Data)
		if err != nil {
			return
		}
		a.update(func() {
			if a.peek.path == key {
				a.peek.bm = bm
				a.showPeekBitmap()
				a.syncPeek()
			}
		})
	}()
}

// peekSize is the size the picture shows at: its own, up to peekW by
// peekH.
func peekSize(bm *ui.Bitmap) (w, h float32) {
	pw, ph := bm.Size()
	if pw == 0 || ph == 0 {
		return 1, 1
	}
	s := min(1, peekW/float32(pw), peekH/float32(ph))
	return max(float32(pw)*s, 1), max(float32(ph)*s, 1)
}

// showPeek opens the flyout of the image, w by h, against anchor, or
// moves it there.
func (a *App) showPeek(anchor mygo.Rectangle, w, h int) {
	p := &a.peek
	if a.win == nil || p.bm == nil {
		return
	}
	if p.win == nil {
		win := mygo.NewFlyout(mygo.FlyoutOptions{
			Parent:       a.win,
			Anchor:       anchor,
			Gap:          6,
			Width:        w,
			Height:       h,
			Shadow:       true,
			CornerRadius: 10,
			Content:      ui.View(a.peekView),
		})
		win.OnClosed(func() {
			if a.peek.win == win {
				a.peek.win = nil
			}
		})
		p.win, p.anchor, p.w, p.h = win, anchor, w, h
		return
	}
	if anchor != p.anchor {
		p.anchor = anchor
		p.win.SetAnchor(anchor)
	}
	if w != p.w || h != p.h {
		p.w, p.h = w, h
		p.win.SetContentSize(w, h)
	}
}

// closePeek closes the flyout of the image, if open.
func (a *App) closePeek() {
	if a.peek.win != nil {
		a.peek.win.Close()
		a.peek.win = nil
	}
}

// peekView is the flyout's: the picture, with the file's name and the
// picture's size in pixels under it. The system draws its shadow and edge.
func (a *App) peekView() {
	c := ui.Current()
	a.watchWindowThemes()
	c.Root().Style(style.Background(style.Transparent))
	bmSig := a.peekBmSignal()
	nameSig := a.peekNameSignal()
	ui.Show(func() bool { return bmSig.Get() != nil }, func() {
		ui.Column().Style(
			style.Width(style.Fill),
			style.Height(style.Fill),
			style.Padding(peekPad, peekPad, 0, peekPad),
			style.Align(style.Center),
			style.Radius(10),
			style.Background(cPopover),
		).Children(func() {
			ui.Image(func() ui.ImageSource { return bmSig.Get() }).Fit(ui.Contain).Style(
				style.Width(func() style.Length {
					if bm := bmSig.Get(); bm != nil {
						w, _ := peekSize(bm)
						return style.Px(w)
					}
					return style.Px(1)
				}),
				style.Height(func() style.Length {
					if bm := bmSig.Get(); bm != nil {
						_, h := peekSize(bm)
						return style.Px(h)
					}
					return style.Px(1)
				}),
				style.Radius(5),
			)
			ui.Row().Style(style.Height(peekCaption), style.AlignSelf(style.Stretch), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(nameSig).Style(style.FontSize(11.5), style.TextColor(cTextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				ui.Text(func() string {
					if bm := bmSig.Get(); bm != nil {
						pw, ph := bm.Size()
						return itoa(pw) + " × " + itoa(ph)
					}
					return ""
				}).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(cTextFaint), style.SingleLine(true), style.NoShrink(true))
			})
		})
	})
}
