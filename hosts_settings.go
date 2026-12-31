package main

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/remote"
	"kero/internal/settings"
	"kero/internal/tailscale"

	"kero/locales"
)

// hostDraft is the Hosts page's form, which adds a host, or a host's,
// which edits it.
type hostDraft struct {
	name, addr string
	err        string
	// editing is the name of the host edited, "" for none.
	editing string
}

// hostsPage is Settings › Hosts: the machines whose sessions the app
// shows beside this one's, which the configuration's host keys keep, as
// `kero hosts` does.
func (a *App) hostsPage() {
	a.settingsGroup(locales.SetHosts(), locales.SetHostsDetail(), func() {
		ui.DynamicOn(func() string {
			a.stateRev.Get()
			a.settingsRev.Get()
			var b strings.Builder
			b.WriteString(a.ss.hostEdit.editing)
			for _, h := range a.hosts[1:] {
				b.WriteByte(0)
				b.WriteString(h.name)
			}
			return b.String()
		}, func(string) {
			if len(a.hosts) == 1 {
				a.settingRow(locales.SetHostsNone(), locales.SetHostsNoneDetail(), func() {})
				return
			}
			for i, h := range a.hosts[1:] {
				a.hostRow(h, i > 0)
			}
		})
	})
	docLink("hosts-docs", locales.SetHostsDocs(), "https://kero.sh/docs/remote")
	a.settingsGroup(locales.SetHostAdd(), locales.SetHostAddDetail(), func() {
		d := &a.ss.host
		addrSig := ui.NewSignal(d.addr)
		nameSig := ui.NewSignal(d.name)
		ui.Watch(func() [2]string {
			a.settingsRev.Get()
			return [2]string{d.addr, d.name}
		}, func(v, _ [2]string) {
			addrSig.Set(v[0])
			nameSig.Set(v[1])
		})
		ui.Row().Style(style.Padding(10, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
			add := func() {
				d.addr = addrSig.Peek()
				d.name = nameSig.Peek()
				a.addHost()
			}
			inAddr := textField("host-addr", addrSig, locales.SetHostAddressPlaceholder(), 0)
			inAddr.OnChange(func() { d.addr = addrSig.Peek() })
			inAddr.OnSubmit(add)
			inAddr.Style(style.Font("monospace"))

			inName := textField("host-name", nameSig, locales.SetHostNamePlaceholder(defaultHostName(d.addr)), 130)
			inName.Placeholder(func() string {
				return locales.SetHostNamePlaceholder(defaultHostName(addrSig.Get()))
			})
			inName.OnChange(func() { d.name = nameSig.Peek() })
			inName.OnSubmit(add)

			fieldButton("host-add", locales.CommonAdd(), true, add)
		})
		ui.Show(func() bool {
			a.settingsRev.Get()
			return d.err != ""
		}, func() {
			ui.Text(func() string {
				a.settingsRev.Get()
				return d.err
			}).Style(style.FontSize(12), style.TextColor(cDanger), style.Padding(0, 0, 10, 0))
		})
	})
	a.listenGroup()
	a.settingsGroup(locales.SetHostSettingsSplit(), locales.SetHostSettingsSplitDetail(), nil)
}

// tailnetLook is this machine on the tailnet, as tailscaled last told
// the Hosts page, and when.
type tailnetLook struct {
	self    tailscale.Self
	err     error
	at      time.Time
	looking bool
	copied  time.Time // when the address was copied, for a check mark
}

// listenGroup turns this machine into a host for Kero elsewhere: kerod's
// listener on the tailnet, the configuration's tailnet:// listen, which
// kerod follows as it changes.
func (a *App) listenGroup() {
	listenIdx := func() int {
		return slices.IndexFunc(a.set.Listen, func(l string) bool {
			spec, err := remote.ParseListen(l)
			return err == nil && spec.Kind == "tailnet"
		})
	}
	listenInfo := func() (on bool, detail, addr string) {
		i := listenIdx()
		if i < 0 {
			return false, locales.SetListenDetail(), ""
		}
		spec, _ := remote.ParseListen(a.set.Listen[i])
		detail, addr = a.listenAddress(spec.Port)
		return true, detail, addr
	}

	onSig := ui.NewSignal(listenIdx() >= 0)
	ui.Watch(func() bool {
		a.settingsRev.Get()
		return listenIdx() >= 0
	}, func(v, _ bool) {
		onSig.Set(v)
		if v {
			a.refreshTailnet()
		}
	})

	a.settingsGroup(locales.SetListenTitle(), "", func() {
		a.settingRowFunc(locales.SetListen(), func() string {
			a.settingsRev.Get()
			a.stateRev.Get()
			_, detail, _ := listenInfo()
			return detail
		}, func() {
			toggle(onSig).Key("listen").OnChange(func() {
				on := onSig.Peek()
				s := a.set.Clone()
				s.Listen = slices.DeleteFunc(s.Listen, func(l string) bool {
					spec, err := remote.ParseListen(l)
					return err == nil && spec.Kind == "tailnet"
				})
				if on {
					s.Listen = append(s.Listen, "tailnet://:"+remote.ListenPort())
				}
				a.set = s
				a.commitSettings()
			})
		})
		// Only the desktop app updates itself so: a development build, or
		// a package manager's install, can't.
		if mygo.Updater.Enabled() {
			a.settingRow(locales.SetRemoteUpdates(), locales.SetRemoteUpdatesDetail(), func() {
				toggleBound("remote-updates", &a.set.RemoteUpdates, &a.settingsRev, a.commitSettings)
			})
		}
		ui.Show(func() bool {
			a.settingsRev.Get()
			a.stateRev.Get()
			_, _, addr := listenInfo()
			return addr != ""
		}, func() {
			c := ui.Current()
			copied := ui.NewSignal(false)
			var cancelCopied func()
			ui.OnCleanup(func() {
				if cancelCopied != nil {
					cancelCopied()
				}
			})
			// The address to add elsewhere, in a field of its own to copy.
			ui.Row().Style(style.Margin(0, 0, 12, 0), style.Height(controlH+6), style.Padding(0, 3, 0, 10), style.Gap(8), style.Align(style.Center), style.Radius(7), style.Background(cControl)).Children(func() {
				ui.Text(func() string {
					a.settingsRev.Get()
					a.stateRev.Get()
					_, _, addr := listenInfo()
					return addr
				}).Style(style.Font("monospace"), style.FontSize(12.5), style.TextColor(cText), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1)).Selectable()
				iconButtonFunc("copy-listen", func() *ui.SVG {
					if copied.Get() {
						return checkIcon
					}
					return copyIcon
				}, func() string {
					if copied.Get() {
						return locales.ToastCopied()
					}
					return locales.HostCopyAddress()
				}, func() {
					_, _, addr := listenInfo()
					c.WriteClipboard(addr)
					c.Toast(locales.ToastCopied())
					copied.Set(true)
					if cancelCopied != nil {
						cancelCopied()
					}
					cancelCopied = c.After(1500*time.Millisecond, func() {
						copied.Set(false)
					})
				})
			})
		})
	})
}

// refreshTailnet asks tailscaled for this machine's DNS name if the last
// lookup is stale.
func (a *App) refreshTailnet() {
	t := &a.ss.tailnet
	if !t.looking && time.Since(t.at) > 30*time.Second {
		t.looking = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			self, err := tailscale.Status(ctx)
			cancel()
			a.update(func() { t.self, t.err, t.at, t.looking = self, err, time.Now(), false })
		}()
	}
}

// listenAddress says where Kero elsewhere finds this machine's listener,
// as tailscaled last reported it.
func (a *App) listenAddress(port string) (detail, addr string) {
	t := &a.ss.tailnet
	switch name := strings.TrimSuffix(t.self.DNSName, "."); {
	case name != "":
		return locales.SetListenOn(), "http://" + net.JoinHostPort(name, port)
	case t.err != nil:
		return locales.SetListenNoTailscale(), ""
	}
	return locales.SetListenDetail(), ""
}

// hostRow is a host in Settings › Hosts: how the app stands with it, and
// what the user may do about it.
func (a *App) hostRow(h *host, sep bool) {
	if sep {
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(palColor(func(pal *palette) style.Color {
			return pal.text.Alpha(0.07)
		})))
	}
	if d := &a.ss.hostEdit; d.editing == h.name {
		a.hostEditor(h)
		return
	}
	name := h.name
	onSig := ui.NewSignal(h.cfg.RemoteControl)
	ui.Watch(func() bool {
		a.settingsRev.Get()
		a.stateRev.Get()
		return h.cfg.RemoteControl
	}, func(v, _ bool) {
		onSig.Set(v)
	})
	ui.Column().Key("host-"+h.name).Style(style.Padding(11, 0), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Icon(hostIcon).Style(style.Width(16), style.Height(16), style.TextColor(cTextMuted), style.NoShrink(true))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(func() string {
						a.stateRev.Get()
						return h.name
					}).Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(cText), style.SingleLine(true))
					ui.Text(func() string {
						a.stateRev.Get()
						return h.addr.String()
					}).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(cTextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).Selectable()
				})
				ui.Text(func() string {
					a.stateRev.Get()
					return a.hostStatus(h)
				}).Style(style.FontSize(12), style.TextColor(func() style.Color {
					a.stateRev.Get()
					pal := paletteFor()
					if h.conn == connFailed {
						return pal.danger
					}
					return pal.textMuted
				}), style.LineHeight(1.35)).Selectable()
			})
			iconButton("edit", editIcon, locales.HostEdit(), func() {
				a.ss.hostEdit = hostDraft{name: h.name, addr: h.cfg.Addr, editing: h.name}
				a.markSettings()
			})
			iconButton("reconnect", reloadIcon, locales.HostReconnect(), func() { a.reconnectHost(h) })
			iconButton("remove", closeIcon, locales.HostRemove(), func() {
				a.ss.confirm = a.removeHostConfirmation(h)
				a.markSettings()
			})
		})
		ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(0, 0, 0, 26)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(locales.SetHostRemoteControl()).Style(style.FontSize(12.5), style.TextColor(cText))
				ui.Text(locales.SetHostRemoteControlDetail(h.name)).Style(style.FontSize(12), style.TextColor(cTextMuted), style.LineHeight(1.35))
			})
			// The switch shows the host's setting, which a click writes back.
			toggle(onSig).Key("rc").OnChange(func() {
				s := a.set.Clone()
				if cfg := s.Host(name); cfg != nil {
					cfg.RemoteControl = onSig.Peek()
				}
				a.set = s
				a.commitSettings()
			})
		})
		// What fixes it, a button of its own size, under the host.
		ui.Row().Style(style.Padding(0, 0, 0, 26)).Children(func() {
			ui.DynamicOn(func() string {
				a.stateRev.Get()
				switch {
				case h.busy != "":
					return ""
				case errorsIsNotInstalled(h):
					return "install"
				case h.conn == connVersion || h.behind():
					return "update"
				}
				return ""
			}, func(kind string) {
				switch kind {
				case "install":
					button("install", locales.HostInstall(), "", true, func() { a.installOnHost(h) })
				case "update":
					button("update", locales.HostUpdateAction(h.name), "", true, func() { a.offerHostUpdate(h) })
				}
			})
		})
	})
}

// hostEditor is a host's row as the user edits its address and name.
func (a *App) hostEditor(h *host) {
	d := &a.ss.hostEdit
	addrSig := ui.NewSignal(d.addr)
	nameSig := ui.NewSignal(d.name)
	ui.Watch(func() [2]string {
		a.settingsRev.Get()
		return [2]string{d.addr, d.name}
	}, func(v, _ [2]string) {
		addrSig.Set(v[0])
		nameSig.Set(v[1])
	})
	ui.Column().Key("edit-"+h.name).Style(style.Padding(10, 0), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			save := func() {
				d.addr = addrSig.Peek()
				d.name = nameSig.Peek()
				a.saveHost(h)
			}
			inAddr := textField("edit-addr", addrSig, locales.SetHostAddressPlaceholder(), 0)
			inAddr.OnChange(func() { d.addr = addrSig.Peek() })
			inAddr.OnSubmit(save)
			inAddr.Style(style.Font("monospace"))

			inName := textField("edit-name", nameSig, locales.SetHostNamePlaceholder(defaultHostName(d.addr)), 130)
			inName.Placeholder(func() string {
				return locales.SetHostNamePlaceholder(defaultHostName(addrSig.Get()))
			})
			inName.OnChange(func() { d.name = nameSig.Peek() })
			inName.OnSubmit(save)

			fieldButton("edit-cancel", locales.CommonCancel(), false, func() {
				*d = hostDraft{}
				a.markSettings()
			})
			fieldButton("edit-save", locales.CommonSave(), true, save)
		})
		ui.Show(func() bool {
			a.settingsRev.Get()
			return d.err != ""
		}, func() {
			ui.Text(func() string {
				a.settingsRev.Get()
				return d.err
			}).Style(style.FontSize(12), style.TextColor(cDanger))
		})
	})
}

// saveHost gives a host the address and name the user edited. A host
// renamed keeps its connection; one of another address connects again.
func (a *App) saveHost(h *host) {
	d := &a.ss.hostEdit
	addr := strings.TrimSpace(d.addr)
	name := strings.TrimSpace(d.name)
	if addr == "" {
		d.err = locales.SetHostNeedsAddress()
		a.markSettings()
		return
	}
	if name == "" {
		name = defaultHostName(addr)
	}
	parsed, err := settings.ParseHost(name + "=" + addr)
	if err != nil {
		d.err = err.Error()
		a.markSettings()
		return
	}
	if o := a.set.Host(parsed.Name); o != nil && !strings.EqualFold(o.Name, h.name) {
		d.err = locales.SetHostNameTaken(parsed.Name)
		a.markSettings()
		return
	}
	s := a.set.Clone()
	cfg := s.Host(h.name)
	if cfg == nil { // removed meanwhile
		*d = hostDraft{}
		a.markSettings()
		return
	}
	cfg.Name, cfg.Addr = parsed.Name, parsed.Addr
	// syncHosts finds the host by its new name, and keeps it while its
	// address stays.
	h.name = parsed.Name
	a.set = s
	*d = hostDraft{}
	a.commitSettings()
}

func errorsIsNotInstalled(h *host) bool { return errors.Is(h.errKind, remote.ErrNotInstalled) }

// hostStatus says how the app stands with a host.
func (a *App) hostStatus(h *host) string {
	switch {
	case h.busy == "install":
		return locales.HostInstalling(h.name)
	case h.busy == "update":
		return locales.HostUpdating(h.name)
	case h.busy == "restart":
		return locales.HostRestarting(h.name)
	case h.conn == connConnecting && h.loaded:
		return locales.HostReconnecting()
	case h.conn == connConnecting:
		return locales.StatusConnecting()
	case h.conn == connFailed && errors.Is(h.errKind, remote.ErrNotInstalled):
		return a.hostProblem(h)
	case h.conn == connFailed:
		return a.hostProblem(h) + ": " + h.err
	case h.conn == connVersion:
		return a.hostVersionDetail(h)
	}
	i := h.info
	s := locales.HostConnected(i.Kero, i.OS+"/"+i.Arch, i.Hostname, i.User)
	if n := len(a.sessionsOf(h)); n > 0 {
		s += " · " + locales.HostSessions(n)
	}
	return s
}

// defaultHostName is the name a host of an address takes when the user
// gives none.
func defaultHostName(addr string) string {
	a, err := remote.ParseAddr(addr)
	if err != nil {
		return "devbox"
	}
	return a.Label()
}

// addHost adds the host of the Hosts page's form.
func (a *App) addHost() {
	d := &a.ss.host
	addr := strings.TrimSpace(d.addr)
	name := strings.TrimSpace(d.name)
	if addr == "" {
		d.err = locales.SetHostNeedsAddress()
		a.markSettings()
		return
	}
	if name == "" {
		name = defaultHostName(addr)
	}
	h, err := settings.ParseHost(name + "=" + addr)
	if err != nil {
		d.err = err.Error()
		a.markSettings()
		return
	}
	if a.set.Host(h.Name) != nil {
		d.err = locales.SetHostNameTaken(h.Name)
		a.markSettings()
		return
	}
	s := a.set.Clone()
	s.Hosts = append(s.Hosts, h)
	a.set = s
	*d = hostDraft{}
	a.commitSettings()
}
