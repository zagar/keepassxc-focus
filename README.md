# KeePassXC Focus

KeePassXC 2.8.0 introduced a regression on Windows which caused the
unlock window to remain hidden behind browsers when you need to unlock.

This small Windows tray app watches for the KeePassXC unlock dialog and
forces it to the front with keyboard focus, so you can type your password
immediately instead of hunting for the window.

It looks for a visible top-level window whose title contains

**`Unlock Database - KeePassXC`**.

and brings it forward.

> **Disclaimer:** KeePassXC Focus is an independent project. It is not
> affiliated with, endorsed by, or sponsored by the KeePassXC project or its
> developers. The name "KeePassXC" is used only to describe the application
> this tool works with.

## Installation

To install, download the latest release version, expand the zip, place the
keepassxc-focus.exe program somewhere permanent on your system and then
double-click to launch. You will be asked if you want to have it start
when you log in to Windows and launch it now. Choose Yes and it's all set.

The login entry stores the exe's full path. If you move or rename the file
later, starting at login will silently stop working. Run the exe again from its
new location and choose to install.

The program is not code-signed, so Windows SmartScreen or antivirus software may
warn about it when you download or first run it.

A system tray icon is created. You can use it to uninstall from starting at log in or
to exit.

## Updating

To update, choose **Exit** from the system tray menu to stop the program,
replace the old keepassxc-focus.exe with the new one, double-click the new one,
and choose the option to start.

## How it works

The program runs as a per-user **agent** with a system tray icon.

- **Watching:** every 200 ms the agent enumerates top-level windows. When a
  matching window appears that it hasn't already handled, it brings it forward.
  Each window is handled once; if it closes and a new one opens, it is handled
  again.
- **Forcing focus:** Windows normally blocks background programs from stealing
  focus, so the agent restores the window if minimized, sends a synthetic Alt
  keypress, attaches its input to the foreground and target threads, toggles
  the window topmost and back, then calls `SetForegroundWindow`,
  `SetActiveWindow` and `SetFocus`. This is retried three times, 100 ms apart,
  in case the dialog isn't ready on the first attempt.
- **Single instance:** a named mutex (`Local\KeePassXCFocusAgent`) ensures only
  one agent runs per login session.
- **Start at login:** installing adds a value to
  `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` that runs
  `"<path>\keepassxc-focus.exe" --agent`. It is per-user and needs no admin
  rights. It appears in Task Manager's Startup apps tab, where it can be
  disabled; installing again clears that disabled flag.
- **Stopping:** the agent also listens on a named event
  (`Local\KeePassXCFocusStop`) that `--uninstall` signals to make a running
  agent exit.

It is deliberately not a Windows service: services run in Session 0 and cannot
see or focus windows on your desktop or show a tray icon.

## Usage

```
keepassxc-focus.exe <option>
```

| Option         | Description                                                                                      |
| -------------- | ------------------------------------------------------------------------------------------------ |
| `--install`    | Add the login entry, then start the agent immediately.                                           |
| `--uninstall`  | Remove the login entry and stop the running agent.                                               |
| `--agent`      | Run the tray agent. The login entry uses this; you can also use it to launch the agent manually. |
| `-h`, `--help` | Show help.                                                                                       |

All options are plain switches that take no value, and only one may be used at
a time. Any unrecognized option or argument shows an error followed by the help
text. All feedback appears in message boxes, so it is visible whether the
program is run from a terminal or double-clicked in Explorer.

### Running with no options

Double-clicking the exe (or running it without options) reports whether the
agent is currently running and offers the relevant action:

- **Not installed:** asks whether to install it to start at login (the agent is
  also started now if it isn't already running).
- **Installed but not running:** asks whether to start the agent now, which
  covers the case where it crashed or was stopped manually. If you decline, it
  asks whether to uninstall.
- **Installed and running:** asks whether to uninstall.

All Yes/No prompts default to **No**.

## Tray menu

| Item          | Description                                                                                              |
| ------------- | -------------------------------------------------------------------------------------------------------- |
| **About**     | Shows the program name and version.                                                                      |
| **Uninstall** | Only shown if the login entry exists. Asks for confirmation, then removes the entry and exits the agent. |
| **Exit**      | Stops the agent for this session. If installed, it starts again at your next login.                      |

## Building

Requirements: Go 1.21+, Git, and at least one version tag in the repository.
An internet connection is needed on the first build, because go-winres is
downloaded and run through `go run`.

```
git tag v0.1.0
build.cmd
```

`build.cmd` does the following:

1. Fails with a message if the repository has no git tag.
2. Reads the version with `git describe --tags --always --dirty`.
3. Runs [go-winres](https://github.com/tc-hib/go-winres) to generate a Windows
   resource file (`rsrc_windows_amd64.syso`) from `winres/winres.json`, with the
   file and product versions taken from the git tag. `go build` links it in
   automatically, so Explorer and Task Manager show the product name and
   version.
4. Runs `go mod tidy`.
5. Builds with `-ldflags "-H=windowsgui -X main.version=<version>"`. The
   `windowsgui` flag avoids a console window at login, and `-X` sets the
   version shown by the tray **About** item.

The git tag is the single source of truth for the version. Commits made after a
tag produce versions like `v0.1.0-3-gabc1234`, and uncommitted changes add
`-dirty`. To change the
company, copyright or description shown in file properties, edit
`winres/winres.json`.

## Files

| File                            | Purpose                                                                                |
| ------------------------------- | -------------------------------------------------------------------------------------- |
| `main.go`                       | The whole program.                                                                     |
| `go.mod`, `go.sum`              | Go module, dependencies and checksums (`systray`, `pflag`, `x/sys`).                   |
| `build.cmd`                     | Build script described above.                                                          |
| `winres/winres.json`            | Static Windows resource metadata.                                                      |
| `.github/workflows/release.yml` | GitHub Actions workflow that builds and publishes a release when a `v*` tag is pushed. |
| `LICENSE`                       | CC0 1.0 Universal license text.                                                        |
| `THIRD_PARTY_NOTICES.md`        | Licenses of the third-party code included in the program.                              |
| `README.md`                     | This file.                                                                             |

## Limitations

- The agent only affects application windows in its own login session.
- If KeePassXC runs elevated (as administrator), the non-elevated agent may be
  unable to focus its windows, because Windows blocks focus changes across
  integrity levels.
- Matching is by window title, so a different language or a future title change
  in KeePassXC would require updating the `targetTitle` constant.
- There is no automatic restart if the agent crashes. Run the program with no
  options and choose to start it, or sign out and back in.

## License

This program is licensed under the CC0 1.0 Universal license. See [LICENSE](LICENSE)
and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for details.
