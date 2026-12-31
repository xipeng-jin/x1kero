# UI verification

How to check a UI change in the running desktop app, and capture light and dark screenshots of it, as `AGENTS.md` asks. Unit tests cover state and logic; this covers what only the native window shows.

## The e2e hook

`automation_e2e.go` links MyGo's automation plugin (`github.com/egoist/mygo/plugins/automation`) into builds tagged `e2e`:

```go
//go:build e2e

package main

import _ "github.com/egoist/mygo/plugins/automation"
```

- Only `go build -tags e2e` links it. Releases (`go tool mygo build`, CI) never set the tag, and builds without MyGo's inspector (`-tags mygo_noinspector`) leave the plugin out anyway.
- When `MYGO_AUTOMATION` names a socket path, the plugin listens there; otherwise desktop `-tags e2e` builds auto-listen on a per-user discovery socket (`mygo-automation` discovers it automatically). Always set an isolated `MYGO_AUTOMATION` path when driving a test instance alongside a normal one. It speaks newline-delimited JSON; `mygo-automation` is its command line client.
- The plugin is part of the pinned MyGo module: it adds no dependency. Keep the file free of app code.

## Setup

Install the client at the MyGo version `go.mod` pins, from the repository root, and read its guide:

```sh
go install github.com/egoist/mygo/plugins/automation/cmd/mygo-automation
mygo-automation skills
```

Build the app with the hook:

```sh
go build -tags e2e -o /tmp/kshot/kero .
```

## Run an isolated app

Never point a test app at your own kero: give it a `KERO_HOME` and `KERO_CONFIG` of its own, so that it starts a kerod of its own, with no sessions of yours. The configuration chooses the appearance to start in.

```sh
mkdir -p /tmp/kshot/home
printf 'window-theme = light\nconfirm-close = false\n' > /tmp/kshot/home/config
KERO_HOME=/tmp/kshot/home KERO_CONFIG=/tmp/kshot/home/config \
  MYGO_AUTOMATION=/tmp/kshot/app.sock /tmp/kshot/kero &
```

The `kero` command line tool, run with the same `KERO_HOME`, sets up sessions in it (`kero new`, `kero split`, …). For what neither the UI nor the CLI does yet, a throwaway Go program under `.scratch/` can call kerod's RPCs through `kero/internal/client` (`client.Connect(true)`, then `Call`), as the app does.

## Drive it and take screenshots

Attach a session, then snapshot, act with `--settle`, and read the diff, as `mygo-automation skills` describes:

```sh
export MYGO_AUTOMATION_SESSION=kero
mygo-automation open --socket /tmp/kshot/app.sock
mygo-automation snapshot -i
mygo-automation press key=maximize --settle
mygo-automation focus 'key=text-/path/to/file.go' --settle
```

Elements carry the keys the views give them (`.Key`), which last across runs: prefer them to refs and coordinates.

Save screenshots to `.scratch/screenshots/`, which git ignores:

```sh
mkdir -p .scratch/screenshots
mygo-automation pointer move 150 600   # off the panes, so no hover-only buttons show
mygo-automation wait
mygo-automation screenshot .scratch/screenshots/light-focused.png
mygo-automation menu View "Toggle Dark Mode"
mygo-automation wait
mygo-automation screenshot .scratch/screenshots/dark-focused.png
```

Check every view in both appearances, and each state the change touches: focused and unfocused panes (with **Dim unfocused panes** on), hover, unsaved edits, empty and error states.

## Clean up

`mygo-automation close` ends the session, not the app. Quit the app, then its kerod, which outlives it by design:

```sh
mygo-automation close
pkill -f /tmp/kshot/kero
```

Delete throwaway programs under `.scratch/` once done; never commit them.
