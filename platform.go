package main

import (
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/locales"
)

// fileManager is the system's file manager, as buttons that show a file
// in it name it.
func fileManager() string {
	switch runtime.GOOS {
	case "darwin":
		return locales.FileManagerFinder()
	case "windows":
		return locales.FileManagerExplorer()
	}
	return locales.FileManagerFiles()
}

// openPath opens a file or folder in the app that opens it.
func openPath(path string) { mygo.Shell.OpenPath(path) }

// revealPath shows a file in the file manager.
func revealPath(path string) { mygo.Shell.ShowItemInFolder(path) }

// openTextFile opens a text file, as the configuration, which has no
// extension to tell its app by, in the text editor. It says when the
// editor could not be started.
func openTextFile(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/open", "-t", path)
	case "windows":
		cmd = exec.Command("notepad.exe", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// The editor is the user's to keep: wait for it aside, so that the
	// process is reaped and its resources are released when it exits.
	go cmd.Wait()
	return nil
}

// ownControls tells that Kero draws the window controls itself: on
// Windows and Linux the top-right card's header holds minimize, maximize
// and close, beside Kero's own buttons, where the system's, at the
// window's edge, would straddle the card. macOS keeps its traffic lights.
var ownControls = runtime.GOOS != "darwin"

// showControls tells that the window controls show (ownControls): where
// the desktop's title bars have buttons (mygo.Theme.WindowButtons), not
// under a tiling compositor, as Hyprland or Sway, which gives windows none,
// or where the user emptied the button layout, as users of tiling window
// managers on X11 do; nor under KWin on Wayland, whose own title bar has
// them. KERO_WINDOW_CONTROLS=1 or 0 shows or hides them all the same.
// followWindowButtons keeps it in step. Main thread only.
var showControlsSig = ui.NewSignal(ownControls)

// followWindowButtons sets showControlsSig, and again as the desktop's button
// layout changes. Once the app is ready.
func followWindowButtons() {
	if !ownControls {
		return
	}
	update := func() {
		showControlsSig.Set(controlsWanted(os.Getenv, mygo.Theme.WindowButtons()))
	}
	update()
	mygo.Theme.OnUpdated(update)
}

// controlsWanted tells that Kero should draw the window controls, where
// the desktop's title bars have buttons, unless KERO_WINDOW_CONTROLS says
// otherwise.
func controlsWanted(getenv func(string) string, buttons mygo.WindowButtons) bool {
	switch strings.ToLower(strings.TrimSpace(getenv("KERO_WINDOW_CONTROLS"))) {
	case "1", "true", "yes", "on", "show":
		return true
	case "0", "false", "no", "off", "hide":
		return false
	}
	return !buttons.Empty()
}

// framed sets a window's frame: the title bar hidden, under the traffic
// lights on macOS and without its buttons elsewhere (ownControls), which
// keeps the edges that resize the window.
func framed(o mygo.WindowOptions) mygo.WindowOptions {
	if ownControls {
		o.TitleBarStyle = mygo.TitleBarHidden
		o.HideWindowButtons = true
		// No menu bar over the sidebar and the cards: Alt and F10 show the
		// menus, whose shortcuts work all the same.
		o.AutoHideMenuBar = true
		return o
	}
	o.TitleBarStyle = mygo.TitleBarHiddenInset
	o.TitleBarHeight = topBar
	// The lights' buttons are 16 tall, and MyGo puts them a DIP above the
	// position: centered on barMid, as the sidebar's buttons and the
	// panes' headers are.
	o.TrafficLightPosition = &mygo.Point{X: 18, Y: barMid - 7}
	return o
}

var (
	minimizeIcon = icon(`<path d="M3.5 8h9"/>`)
	maximizeIcon = icon(`<rect x="3.5" y="3.5" width="9" height="9" rx="1.5"/>`)
	restoreIcon  = icon(`<rect x="3.5" y="5.5" width="7" height="7" rx="1.2"/><path d="M5.5 3.5h5.5a1.5 1.5 0 0 1 1.5 1.5v5.5"/>`)
)

// controlsW is the window controls' width: three buttons, two apart.
const controlsW = 3*28 + 2*2

// windowControls are a window's minimize, maximize and close buttons, as
// Kero draws them (ownControls), at the right of a header: the Settings
// window's. The main window's are over its corner (mainControls).
func windowControls(w *mygo.Window) {
	if w == nil {
		return
	}
	ui.Show(showControlsSig.Get, func() {
		ui.Row().Key("window-controls").Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true), s.Margin(0, 0, 0, 6)).Children(func() {
			controlButtons(w)
		})
	})
}

// mainControls are the main window's controls, over its top right corner,
// where they stay as the right sidebar slides in and out under them: in a
// header of the sidebar or of a card, they would slide with it, out of the
// window. edge is the right padding of the cards' column, which comes to
// nothing as the sidebar shows, the controls moving with it; the headers
// under them keep room for them (controlsRoom, rightSidebar).
func (a *App) mainControls(edge func() float32) {
	if a.win == nil {
		return
	}
	ui.Show(showControlsSig.Get, func() {
		ui.Row().Key("main-controls").Style(
			s.Position(s.Absolute),
			s.Right(func() s.Length { return s.Px(edge() + 10) }),
			s.Top(barMid-13),
			s.Gap(2),
			s.Align(s.Center),
		).DragWindow().Children(func() {
			controlButtons(a.win)
		})
	})
}

// hasMainControls reports whether the main window reserves top-right room
// for Kero's own window controls.
func (a *App) hasMainControls() bool {
	return showControlsSig.Get() && (a.win != nil || a.testControls)
}

// controlsRoom keeps room at the right of the header at the window's top
// right, whose gap is gap, for the window controls over it (mainControls),
// as far as they come over the header: less as the right sidebar comes
// in beside the card, and none once the sidebar is wider than they are.
func (a *App) controlsRoom(gap float32) {
	if a.win == nil {
		return
	}
	ui.Show(showControlsSig.Get, func() {
		// The gap before the room is in it: it narrows to nothing too.
		ui.Box().Key("controls-room").Style(
			s.Width(func() s.Length { return s.Px(max(controlsW+6+gap-a.side.barWSignal().Get(), 0)) }),
			s.NoShrink(true),
			s.Margin(0, 0, 0, -gap),
		)
	})
}

// controlButtons are the window controls' buttons.
func controlButtons(w *mygo.Window) {
	c := ui.Current()
	size := c.Size()
	iconButton("minimize", minimizeIcon, locales.WindowMinimize(), w.Minimize)
	// The system's maximize button for the pointer, which brings
	// Windows 11's snap layouts as it rests there: no tooltip over them.
	maximized := ui.NewMemo(func() bool {
		size.Get() // re-check when window resizes/maximizes
		return w.IsMaximized()
	})
	m := ui.ButtonBase().Key("maximize").Style(
		s.Width(28),
		s.Height(26),
		s.Radius(6),
		s.Align(s.Center),
		s.Justify(s.Center),
		palAttr(func(pal *palette) s.Attr {
			return s.Of(
				s.TextColor(pal.textMuted),
				s.Hover(s.Background(pal.rowHover), s.TextColor(pal.text)),
				s.Pressed(s.Background(pal.rowHover.Alpha(0.12))),
			)
		}),
	).Label(func() string {
		if maximized.Get() {
			return locales.WindowRestore()
		}
		return locales.WindowMaximize()
	}).MaximizeButton()
	m.Children(func() {
		ui.Icon(func() *ui.SVG {
			if maximized.Get() {
				return restoreIcon
			}
			return maximizeIcon
		}).Style(s.Width(16), s.Height(16))
	})
	m.OnClick(func() {
		if w.IsMaximized() {
			w.Unmaximize()
		} else {
			w.Maximize()
		}
	})

	b := ui.ButtonBase().Key("close-window").Style(
		s.Width(28),
		s.Height(26),
		s.Radius(6),
		s.Align(s.Center),
		s.Justify(s.Center),
		palAttr(func(pal *palette) s.Attr {
			return s.Of(
				s.TextColor(pal.textMuted),
				s.Hover(s.Background(pal.danger), s.TextColor(pal.onDanger)),
				s.Pressed(s.Background(pal.danger), s.TextColor(pal.onDanger)),
			)
		}),
	).Label(locales.CommonClose()).Tooltip(locales.CommonClose())
	b.Children(func() { ui.Icon(closeIcon).Style(s.Width(16), s.Height(16)) })
	b.OnClick(func() {
		w.Close()
	})
}
