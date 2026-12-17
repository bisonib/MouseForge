# MouseForge — notes for Claude Code

MouseForge is a Windows 11 mouse button remapper (an X-Mouse Button Control replacement) written in
**pure Go, standard library only** (no cgo, no third-party modules). It was first called ButtonForge.

## Who it's for / how to work with the owner

- The owner is not a programmer. Explain things in plain words, step by step, no jargon. Don't ask them to
  run terminal commands unless there's no other way, and then give exact steps.
- They use a Razer mouse whose side buttons are mapped in Razer Synapse to key combos (e.g. Ctrl+Alt+F1).
- The UI must stay **bilingual (English + Brazilian Portuguese)**. Every user-visible string goes through `t()`
  in `ui/index.html` and needs an entry in the `PT` dictionary. Tray menu / message boxes use `tr(en, pt)` in Go.

## Layout

| File | What it does |
|---|---|
| `main.go` | Startup: single-instance mutex, loads config, starts the HTTP UI server, installs hooks, tray, message loop |
| `win32.go` | Win32 DLL procs, structs (sized for 64-bit), constants |
| `hooks.go` | Low-level mouse + keyboard hooks (`WH_MOUSE_LL`/`WH_KEYBOARD_LL`), "Learn" mode, emergency pause Ctrl+Shift+Alt+P |
| `actions.go` | Executes actions on a worker goroutine: `SendInput` keys/text/mouse, macros, launching programs |
| `keys.go` | Key names ↔ virtual-key codes, combo parsing/normalizing ("Ctrl+Shift+T") |
| `config.go` | Config types, load/save to `%APPDATA%\MouseForge\config.json`, compiled lookup table for the hooks, foreground-exe detection |
| `activeapp.go` | Tracks which app is in front (for the "Now using…" bar), language helpers `tr()` |
| `server.go` | Local HTTP server on 127.0.0.1 (random port, random token in the URL path) serving the UI + JSON API; opens the UI as an Edge `--app` window; start-with-Windows registry entry |
| `update.go` | Asks the GitHub API for the latest release; asks the user "Update now?" and on Yes downloads MouseForge.exe from the release, swaps it in (running exe → `.old`) and restarts with `--updated` |
| `tray.go` | Hidden window + tray icon + right-click menu |
| `uiwindow.go` | Keeps the settings window from being resized narrower than the layout needs (1100 px with the full sidebar, 720 px with the compact one), by watching for the end of a resize |
| `icons.go` | App icons for the UI (`api/icon?exe=…`): extracts the exe's icon as PNG, using paths remembered in `exePaths` |
| `ui/index.html` | The whole settings UI (HTML/CSS/JS in one file, embedded with `go:embed`) |
| `assets/` | `app.ico` (exe icon), `icon.png` (window/favicon + in-app logo), `mouse-{top,side}.png` (mouse picture), `tray-{on,off}-{dark,light}.ico` (tray: light logo for a dark taskbar and vice versa, chosen from the registry's `SystemUsesLightTheme`) |
| `rsrc.rc` | Exe icon + version info, compiled with windres into a `.syso` |

Key design points:
- Hook callbacks must return fast: they only look up the mapping and queue a job; `actions.go` does the work.
- Our own injected input is tagged with `injectedMarker` in `dwExtraInfo` so the hooks ignore it.
- Physical modifier state is tracked in `physDown` (from real key events) because `GetAsyncKeyState`
  is wrong right after we inject releases.
- A profile's mappings override the Default profile only for the buttons it sets; an app belongs to the
  first enabled profile that lists it.
- The settings UI (redesigned Dec 2026) is a three-column workspace: sidebar (profiles) · center (interactive mouse
  picture + button table) · right inspector (edits the selected button in place, also the "Detect button" flow).
  Colours/sizes are CSS tokens at the top of `ui/index.html`; dark/light/system theme and accent colour live in
  `config.ui` (a raw JSON blob only the UI reads). Icons are inline Lucide SVGs (no downloads — the app works offline).
  The mouse picture lights up buttons as they're pressed by polling `api/pressed` (only while the window is focused;
  the hooks record presses with two atomic stores, and only while the UI is asking).
- UI refinement (Dec 2026, "simple by default, powerful when needed"): the editor is one searchable action picker
  (`ACTIONS` in `ui/index.html`: Popular / Keyboard / Mouse / More shortcuts / Advanced). Presets like Copy are saved as
  ordinary `keys`/`mouse` mappings and recognised again by `actionOf()`, so the config format is unchanged. Hold mode,
  on/off, Test and a learned button's key combo live under "Advanced settings"; "Apply changes" is enabled only when
  something changed. Detect button is a dialog (listen → detected → name it → action picker opens). First launch shows
  a short welcome only when there are no mappings at all (`ui.onboarded`); the "Click a mouse button…" hint hides once
  two buttons are set or when dismissed (`ui.hintHidden`). The editor's width can be dragged (`ui.inspW`), and so can the sidebar's (`ui.sideW`, 200–320 px, never squeezing the middle below ~540 px); double-click either edge to reset.
  `api/apps` also returns each exe's full `path` (for "Launch application → Choose an open app").
- The mouse picture (approved design, Dec 2026) is the supplied artwork in `MouseForge-v2/` (originals, overlay SVGs,
  `regions.json`, reference screenshot, `preview.html`). The app uses `assets/mouse-top.png` / `assets/mouse-side.png`, which are
  those PNGs with the baked purple lighting neutralised (the glow is drawn live in the accent colour). The overlay paths are
  copied into `MOUSE_VIEWS` in `ui/index.html` and mapped to trigger names (left_click→Left, side_forward→Forward = front
  side button, …); each view is a box with the image's exact aspect ratio so image and overlay stay aligned. Don't redraw
  the mouse with SVG shapes.
- Opening the settings window uses `findUIWindow()` (an Edge window, class `Chrome_WidgetWin_1`, titled "MouseForge") to focus
  an existing one, and a fresh start closes a leftover one from an earlier run, so the page
  `<title>` must stay exactly `MouseForge`.

## Building

From the Linux cloud environment (or Windows with Go installed):

```
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui" -o MouseForge.exe .
```

Optional icon: `x86_64-w64-mingw32-windres --preprocessor=cat -O coff -i rsrc.rc -o rsrc_windows_amd64.syso` before building.
Check the code compiles with `GOOS=windows go vet ./...` (warnings about `unsafe.Pointer` misuse in hook callbacks are expected).

To check UI changes without Windows: open `ui/index.html` directly as a file (`file://`). It switches to a mock
mode with sample data (`?lang=pt` for Portuguese, `&theme=light`, `&accent=blue|emerald|red|amber|mono`, `&upd` to show the
update bar), which works with a headless browser for screenshots. "Detect button" pretends to detect Ctrl+Alt+F2 in this mode.

## Releasing a new version

Publishing is automatic (the owner turned this on in Dec 2026): `.github/workflows/publish.yml` builds
`MouseForge.exe` and publishes a release with MouseForge.exe and MouseForge.zip whenever the **`VERSION`** file
changes on `main`. To release:

1. Put the new version number in `VERSION` (e.g. `1.7.2`, always higher than the last release; just the number).
2. Replace `RELEASE_NOTES.md` with what changed for the user, in plain words, English and Portuguese.
3. Commit and push to `main`. A minute later the release is live, and everyone on 1.6.0 or newer gets an
   "Update now?" popup (1.5.0 and older only see the banner and download by hand).

Only bump `VERSION` when the owner asks to publish. (`release.yml` still builds releases made by hand on the GitHub website.)

## Lessons learned — don't repeat these

- **Windows Defender** already quarantined the app once as "Suspicious Behavior" (keyboard hook + input injection +
  local server + launching programs + an unsigned exe). Avoid adding features that make it look more like malware:
  - no hiding/replacing the system cursor (a removed "Force cursor" feature that used `MagShowSystemCursor` was a likely trigger),
  - self-updating: the owner chose (Dec 2026) automatic update despite the Defender risk. Keep it limited: only after the
    user clicks Yes, only from this repo's release assets, checked against GitHub's sha256 digest. If Defender flags the app
    again, the fallback is the old behaviour (Download button only opens the release page),
  - keep the server bound to 127.0.0.1 with the token, and don't strip the binary (`-s -w` made detection more likely).
- **Plain-key side buttons**: if a side button sends a plain key like "3", games still see it even though the hook blocks it.
  The UI warns about this; the fix is a Synapse combo like Ctrl+Alt+F3.
- Programs running as administrator don't receive remapped input unless MouseForge also runs as admin.
- Write release notes in plain words, English and Portuguese, saying what changed for the user.
- Removed features (on request): custom mouse cursor, Naga-style mouse picture with side-button views.
