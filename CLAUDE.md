# AGENTS.md

Global rules for all contributors (human or agent) working on **Kero** (`x1kero`). Include only durable rules here—keep feature designs, specs, and task cards out of this file.

- Cutting a release: follow [RELEASING.md](RELEASING.md).

## Hard Constraints

- Use the Go version specified in `go.mod`. Do not upgrade `github.com/egoist/mygo` without a separate review.
- Native UI only for the desktop app chrome (built with MyGo); do not introduce webview/HTML/JS UI frameworks for app views (`website/` and `docs/` are separate web documentation workspaces).
- Maintain the application version exclusively in `mygo.json`; do not hardcode it anywhere else.
- Never commit secrets, certificates, tokens, or local configuration files.
- Before modifying any MyGo-related code, read `.agents/skills/mygo-maintenance/SKILL.md` and verify APIs against the pinned source (`go list -m -f '{{.Dir}}' github.com/egoist/mygo`).

## Architecture & Layering

- **Desktop UI layer:** root `package main` (`app.go`, `view.go`, `side.go`, `panes.go`, `settings_view.go`, `controls.go`, `theme.go`, `icons.go`, `fileicons.go`, etc.), `icons/`, and `locales/`.
- **Core / logic layer:** packages under `internal/` (`actions`, `adblock`, `build`, `cli`, `client`, `clilink`, `daemon`, `detach`, `detect`, `git`, `heapdump`, `proto`, `remote`, `service`, `settings`, `shell`, `tailscale`, `update`) and `cmd/kero-server/`.
- Keep UI views, window lifecycle, and widget layout in root `package main`; keep daemon, CLI, protocol, remote host, Git, and settings logic in `internal/`.
- Keep `cmd/kero-server` headless and buildable with `CGO_ENABLED=0` (do not pull desktop UI dependencies into server-only paths).
- Dependencies between `internal/` packages must be unidirectional and acyclic.
- Run blocking or long-running operations off the UI thread in goroutines accepting a `context.Context`; dispatch UI state mutations back to the main thread (`Window.Update`). Guard async/stale work with cancellation or a monotonically increasing generation counter and discard stale results.
- Exported types in `internal/` must either be concurrency-safe or explicitly state in their doc comments that they are single-goroutine use only.

## Theme & Design System

- Use `palette` tokens in `theme.go` (`lightPalette` / `darkPalette`) for colors and visual styling; avoid scattering literal color values or magic numbers in views.
- Every view must support both light and dark appearances.

## Icons

- Follow `icons/README.md` for icon sets and licenses:
  - **UI / action icons:** Framework7 Icons (`f7-*.svg`), with Octicons (`octicon-*.svg`), Lucide (`lucide-*.svg`), and Meteor Icons (`meteor-*.svg`) where Framework7 has no match.
  - **Program & AI agent logos:** Simple Icons (`si-*.svg`) and `pi.svg`.
  - **File & folder icons:** Pierre Icons in `icons/files/` (light and dark variants), regenerated with `go run ./scripts/fileicons <checkout>` into `fileicons_gen.go`.
- Embed all icons verbatim in `icons/` and keep attributions/licenses updated in `icons/README.md`. Avoid icon fonts and runtime downloads.

## Keyboard Shortcuts & Actions

- Register all app actions and shortcuts in `actions.All` (`internal/actions/actions.go`); menus, the command palette, Settings keybindings, and `kero do` all read from it. Never hardcode keybindings at call sites.
- Use `CmdOrCtrl` (`⌘` on macOS, `Ctrl` on other platforms) for cross-platform accelerators.
- When a terminal pane has focus, route key events to the terminal first and avoid overriding standard platform editing shortcuts (Select All, Copy, Paste, Cut, Undo, Redo).

## Internationalization (i18n)

- All user-visible strings (menus, tooltips, labels, settings, error messages) live in `locales/*.json`, with `en.json`, `ja.json`, and `zh-Hans.json` updated together (`en.json` is the source locale configured in `mygo.json`).
- After modifying locale files, run `go tool mygo generate` to regenerate `locales/catalog_gen.go` and commit it alongside the changes.
- Adding a new language should require only adding its locale JSON file and regenerating the catalog.

## Dependencies

- Prefer the Go standard library. Adding any third-party dependency requires prior approval and a justification in the commit message.

## Testing

- Write logic tests for state, data, protocol, daemon, CLI, commands, errors, and edge cases. Do not write UI tests for pixels, colors, or screenshots; UI-only visual tweaks do not require new tests.
- Locally, run only tests relevant to your changes: `go test -race -count=1 ./internal/<pkg> -run '^(TestA|TestB)$'` (or `go test -race -count=1 . -run '^Test...'` for root package logic tests). Skip running tests for documentation-only changes.
- Leave the full test suite and cross-platform matrix to CI.
- **Test doubles:** Use `t.TempDir()` for filesystem operations; run real `git` against a temporary repository for Git logic; use a Go test helper process for external processes; inject fake implementations via small interfaces for platform capabilities.
- Run `gofmt -l` and `go vet ./...` on modified packages before committing. When changing platform-specific or server code, also verify `GOOS=linux|darwin|windows go build ./...` and `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /dev/null ./cmd/kero-server`.

## Build & CI

- **Development:** `go tool mygo dev`. **Desktop builds:** `go tool mygo build` exclusively. **Server builds:** `./cmd/kero-server` (`scripts/build-server.sh`).
- **UI verification:** Build with `go build -tags e2e` (the hook is `automation_e2e.go`), launch with `MYGO_AUTOMATION=<sock>` and an isolated `KERO_HOME`, and capture screenshots using `mygo-automation` into the git-ignored `.scratch/screenshots/`; inspect both light and dark themes. See [docs/agents/ui-verification.md](docs/agents/ui-verification.md).
- Keep `.github/workflows/ci.yml` green; Git tags must match the version in `mygo.json`.

## Commits & Git

- Write concise, clear commit messages matching the repository style (or Conventional Commits when preferred).
- Do not include `Co-Authored-By` or similar attribution trailers in commit messages.
- Agents must not push tags or force-push to `main`.

## Agent skills

### Issue tracker

GitHub issues in `xipeng-jin/x1kero` via the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Default five canonical labels (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context (`GLOSSARY.md` + `docs/adr/` at the repo root). See `docs/agents/domain.md`.
