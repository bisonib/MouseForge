# MouseForge

A modern, simple mouse button remapper for Windows 11 — like X-Mouse Button Control, but with
unlimited extra buttons (great for Razer / MMO mice), per-app profiles, macros and a clean dark UI.
English and Português (Brasil).

**[⬇ Download the latest version](https://github.com/bisonib/MouseForge/releases/latest)** — get **MouseForge.exe** and run it. Nothing to install, and it updates itself from then on.

## Features

- Remap left, right, middle, back, forward, wheel up/down and wheel tilt
- **Unlimited extra buttons:** click *Learn a button* and press any button on your mouse
- Actions: key combos, type text, macros (keys + text + waits + clicks), act as another mouse button, open a program/file/URL, or disable
- **Tap** or **hold** mode (e.g. hold a side button to hold Space)
- **Per-app profiles** that switch automatically when you change apps
- Runs in the system tray, optional start with Windows
- Updates itself: when a new version is out it asks you, and one click downloads it and restarts
- Emergency pause anywhere: **Ctrl+Shift+Alt+P**

## Razer / MMO side buttons

Windows only knows 5 mouse buttons. Extra side buttons are sent as keyboard keys by Razer Synapse.
In Synapse, set each side button to a combo your keyboard never uses — like **Ctrl+Alt+F1**, **Ctrl+Alt+F2**… —
then click **Learn a button** in MouseForge and press it. If a side button just types "1", your keyboard's 1 key
(and games) will see it too.

## Windows Defender says it's dangerous?

MouseForge isn't code-signed, and to remap buttons it has to watch mouse and keyboard input and send key
presses — the same things malware does — so Defender may block it as "suspicious behavior". It's a false
alarm: all the code is here to read, and the only internet request it makes is asking GitHub for the newest version.
To allow it, keep MouseForge.exe in its own folder and add that folder as an exclusion:
**Windows Security → Virus & threat protection → Manage settings → Exclusions → Add an exclusion → Folder.**

---

## Português

Um remapeador de botões do mouse moderno e simples para Windows 11. **[⬇ Baixe a versão mais nova](https://github.com/bisonib/MouseForge/releases/latest)**,
extraia o **MouseForge.zip** e abra o **MouseForge.exe**. Para botões laterais Razer, configure cada um no Synapse com uma
combinação como **Ctrl+Alt+F1** e depois use **Aprender um botão** no MouseForge. Se o Windows Defender bloquear,
coloque o MouseForge.exe numa pasta própria e adicione essa pasta como exclusão em
**Segurança do Windows → Proteção contra vírus e ameaças → Gerenciar configurações → Exclusões**.

## Building from source

Pure Go (standard library only), no cgo. From Linux or Windows:

```
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui" -o MouseForge.exe .
```

The app icon is added with `windres` (`binutils-mingw-w64`); without it the exe still works, just with the default icon.
See [CLAUDE.md](CLAUDE.md) for how the code is organized.
