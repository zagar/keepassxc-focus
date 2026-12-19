//go:build windows

// keepassxc-focus: forces the "Unlock Database - KeePassXC" window to the
// front and gives it focus. Runs as a per-user tray app started at login via
// HKCU\...\Run.
//
// Build:  build.cmd   (or: go build -ldflags "-H=windowsgui" -o keepassxc-focus.exe)
// Usage:  keepassxc-focus.exe --help   (or run with no options for an install/uninstall prompt)
package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/getlantern/systray"
	"github.com/spf13/pflag"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	runKeyPath      = `Software\Microsoft\Windows\CurrentVersion\Run`
	approvedKeyPath = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
	runValueName    = "KeePassXCFocus"
	mutexName       = `Local\KeePassXCFocusAgent`
	stopEventName   = `Local\KeePassXCFocusStop`
	targetTitle     = "Unlock Database - KeePassXC"
)

// version is set at build time from the git tag (-ldflags "-X main.version=...").
var version = "dev"

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	pEnumWindows        = user32.NewProc("EnumWindows")
	pGetWindowTextW     = user32.NewProc("GetWindowTextW")
	pGetWindowTextLenW  = user32.NewProc("GetWindowTextLengthW")
	pIsWindowVisible    = user32.NewProc("IsWindowVisible")
	pIsIconic           = user32.NewProc("IsIconic")
	pShowWindow         = user32.NewProc("ShowWindow")
	pSetForegroundWnd   = user32.NewProc("SetForegroundWindow")
	pBringWindowToTop   = user32.NewProc("BringWindowToTop")
	pSetActiveWindow    = user32.NewProc("SetActiveWindow")
	pSetFocus           = user32.NewProc("SetFocus")
	pSetWindowPos       = user32.NewProc("SetWindowPos")
	pGetForegroundWnd   = user32.NewProc("GetForegroundWindow")
	pGetWndThreadProcID = user32.NewProc("GetWindowThreadProcessId")
	pAttachThreadInput  = user32.NewProc("AttachThreadInput")
	pKeybdEvent         = user32.NewProc("keybd_event")
	pGetCurrentThreadID = kernel32.NewProc("GetCurrentThreadId")
)

// ---------------------------------------------------------------- main

func main() {
	fs := pflag.NewFlagSet(os.Args[0], pflag.ContinueOnError)
	fs.SetOutput(io.Discard) // we show our own errors and help
	fs.SortFlags = false
	install := fs.Bool("install", false, "add the login entry and start the app now")
	uninstall := fs.Bool("uninstall", false, "remove the login entry and stop the running app")
	agent := fs.Bool("agent", false, "run the tray app (what the login entry runs)")
	help := fs.BoolP("help", "h", false, "show this help")

	if err := fs.Parse(os.Args[1:]); err != nil {
		fail(fmt.Sprintf("Unrecognized option (%v).", err))
	}
	if fs.NArg() > 0 {
		fail(fmt.Sprintf("Unrecognized argument %q.", fs.Arg(0)))
	}
	if *help {
		msgBox(usageText(), mbOK|mbIconInfo)
		return
	}

	chosen := 0
	for _, b := range []bool{*install, *uninstall, *agent} {
		if b {
			chosen++
		}
	}
	switch {
	case chosen > 1:
		fail("Use only one of --install, --uninstall or --agent.")
	case *install:
		report(installEntry(), "Installed: the app will start at login and has been started now.")
	case *uninstall:
		report(uninstallEntry(), uninstalledMsg)
	case *agent:
		runAgent()
	default:
		interactive()
	}
}

// interactive handles running with no options (e.g. double-click in Explorer).
func interactive() {
	running := isRunning()
	status := "The agent is not currently running."
	if running {
		status = "The agent is currently running."
	}

	if !isInstalled() {
		prompt := "KeePassXC Focus is not set to start automatically.\n" + status +
			"\n\nInstall it to start when you log in?"
		if !running {
			prompt += " The agent will also be started now."
		}
		if msgBox(prompt, mbYesNo|mbIconQuestion) == idYes {
			report(installEntry(), "Installed: the app will start at login and has been started now.")
		}
		return
	}

	if !running {
		if msgBox("KeePassXC Focus is set to start when you log in.\n"+status+"\n\nStart the agent now?",
			mbYesNo|mbIconQuestion) == idYes {
			report(startAgent(), "The agent has been started.")
			return
		}
	}
	if msgBox(uninstallPrompt(running), mbYesNo|mbIconQuestion) == idYes {
		report(uninstallEntry(), uninstalledMsg)
	}
}

func usageText() string {
	exe := filepath.Base(os.Args[0])
	return fmt.Sprintf(`KeePassXC Focus - brings the "Unlock Database - KeePassXC" window to the front.

Usage:
  %[1]s <option>

Options:
  --install    Add a login entry (HKCU Run key) that starts "%[1]s --agent", then start the app right away. No admin rights needed.
  --uninstall  Remove the login entry and stop the running app.
  --agent      Run the tray app. The login entry uses this; you can also use it to launch the app manually.
  -h, --help   Show this help.

With no options, you are asked whether to install or uninstall the login entry.`, exe)
}

func uninstallPrompt(running bool) string {
	base := "KeePassXC Focus is set to start when you log in.\n"
	if running {
		return base + "The agent is currently running.\n\nUninstall it from starting at login? The running agent will also be stopped now."
	}
	return base + "The agent is not currently running.\n\nUninstall it from starting at login?"
}

const uninstalledMsg = "Uninstalled: the login entry was removed and the running app was stopped."

const (
	mbOK            = 0x00000000
	mbYesNo         = 0x00000004 | 0x00000100 // MB_YESNO | MB_DEFBUTTON2 (No is the default)
	mbIconError     = 0x00000010
	mbIconQuestion  = 0x00000020
	mbIconInfo      = 0x00000040
	mbSetForeground = 0x00010000
	idYes           = 6
)

func msgBox(text string, flags uint32) int32 {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString("KeePassXC Focus")
	r, _ := windows.MessageBox(0, t, c, flags|mbSetForeground)
	return r
}

func fail(msg string) {
	msgBox("Error: "+msg+"\n\n"+usageText(), mbOK|mbIconError)
	os.Exit(2)
}

func report(err error, ok string) {
	if err != nil {
		msgBox("Error: "+err.Error(), mbOK|mbIconError)
		os.Exit(1)
	}
	msgBox(ok, mbOK|mbIconInfo)
}

func isInstalled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(runValueName)
	return err == nil
}

// ------------------------------------------------------ install/uninstall

func installEntry() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue(runValueName, `"`+exe+`" --agent`); err != nil {
		return err
	}
	clearApprovedFlag() // re-enable if the user had disabled it in Task Manager

	return startAgent()
}

// startAgent launches a detached agent. If one is already running, the new
// process exits immediately (single-instance mutex).
func startAgent() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "--agent")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200} // DETACHED_PROCESS | NEW_PROCESS_GROUP
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// isRunning reports whether an agent in this session holds the single-instance mutex.
func isRunning() bool {
	name, _ := windows.UTF16PtrFromString(mutexName)
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}

func uninstallEntry() error {
	if err := removeEntry(); err != nil {
		return err
	}
	signalStop()
	return nil
}

// removeEntry deletes the login entry without stopping the running agent.
func removeEntry() error {
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE); err == nil {
		err = k.DeleteValue(runValueName)
		k.Close()
		if err != nil && err != registry.ErrNotExist {
			return err
		}
	}
	clearApprovedFlag()
	return nil
}

// signalStop tells the running agent (if any) to exit.
func signalStop() {
	if name, err := windows.UTF16PtrFromString(stopEventName); err == nil {
		if h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name); err == nil {
			windows.SetEvent(h)
			windows.CloseHandle(h)
		}
	}
}

func clearApprovedFlag() {
	if k, err := registry.OpenKey(registry.CURRENT_USER, approvedKeyPath, registry.SET_VALUE); err == nil {
		k.DeleteValue(runValueName)
		k.Close()
	}
}

// --------------------------------------------------------------- agent

func runAgent() {
	name, _ := windows.UTF16PtrFromString(mutexName)
	if _, err := windows.CreateMutex(nil, false, name); err == windows.ERROR_ALREADY_EXISTS {
		os.Exit(0)
	}

	// Manual-reset event that -uninstall signals to make this instance exit.
	evName, _ := windows.UTF16PtrFromString(stopEventName)
	stopEv, _ := windows.CreateEvent(nil, 1, 0, evName)
	go func() {
		windows.WaitForSingleObject(stopEv, windows.INFINITE)
		systray.Quit()
	}()

	go watchWindows()
	systray.Run(onReady, func() { os.Exit(0) })
}

func onReady() {
	systray.SetIcon(makeIcon())
	systray.SetTitle("KeePassXC Focus")
	systray.SetTooltip("KeePassXC Unlock Focus")
	about := systray.AddMenuItem("About", "About KeePassXC Focus")
	go func() {
		for range about.ClickedCh {
			msgBox("KeePassXC Focus\nVersion "+version, mbOK|mbIconInfo)
		}
	}()
	if isInstalled() {
		uninstall := systray.AddMenuItem("Uninstall", "Remove the login entry and stop the app")
		go func() {
			for range uninstall.ClickedCh {
				if msgBox(uninstallPrompt(true), mbYesNo|mbIconQuestion) != idYes {
					continue
				}
				// Remove the entry only; the app exits after the message is dismissed.
				if err := removeEntry(); err != nil {
					msgBox("Error: "+err.Error(), mbOK|mbIconError)
					continue
				}
				msgBox(uninstalledMsg, mbOK|mbIconInfo)
				systray.Quit()
				return
			}
		}()
	}
	quit := systray.AddMenuItem("Exit", "Stop watching and exit")
	go func() {
		<-quit.ClickedCh
		systray.Quit()
	}()
}

// watchWindows polls top-level windows and fires once per newly appeared match.
func watchWindows() {
	runtime.LockOSThread() // AttachThreadInput needs a stable thread
	seen := map[uintptr]bool{}
	for {
		current := findTargets()
		for h := range current {
			if !seen[h] {
				for i := 0; i < 3; i++ { // dialog may not be ready on first try
					forceForeground(h)
					time.Sleep(100 * time.Millisecond)
				}
			}
		}
		seen = current
		time.Sleep(200 * time.Millisecond)
	}
}

var (
	enumResult map[uintptr]bool
	enumCB     = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if v, _, _ := pIsWindowVisible.Call(hwnd); v == 0 {
			return 1
		}
		n, _, _ := pGetWindowTextLenW.Call(hwnd)
		if n == 0 {
			return 1
		}
		buf := make([]uint16, n+1)
		pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
		if strings.Contains(windows.UTF16ToString(buf), targetTitle) {
			enumResult[hwnd] = true
		}
		return 1
	})
)

func findTargets() map[uintptr]bool {
	enumResult = map[uintptr]bool{}
	pEnumWindows.Call(enumCB, 0)
	return enumResult
}

func forceForeground(hwnd uintptr) {
	const (
		swShow, swRestore     = 5, 9
		swpNoSize, swpNoMove  = 0x0001, 0x0002
		swpShowWindow         = 0x0040
		vkMenu, keyEventKeyUp = 0x12, 0x0002
	)
	topmost := ^uintptr(0)    // HWND_TOPMOST   (-1)
	notTopmost := ^uintptr(1) // HWND_NOTOPMOST (-2)

	if v, _, _ := pIsIconic.Call(hwnd); v != 0 {
		pShowWindow.Call(hwnd, swRestore)
	} else {
		pShowWindow.Call(hwnd, swShow)
	}

	// A synthetic Alt press lifts the foreground-lock restriction.
	pKeybdEvent.Call(vkMenu, 0, 0, 0)
	pKeybdEvent.Call(vkMenu, 0, keyEventKeyUp, 0)

	me, _, _ := pGetCurrentThreadID.Call()
	fg, _, _ := pGetForegroundWnd.Call()
	fgTid, _, _ := pGetWndThreadProcID.Call(fg, 0)
	tgtTid, _, _ := pGetWndThreadProcID.Call(hwnd, 0)

	attach := func(to, on uintptr) {
		if to != 0 && to != me {
			pAttachThreadInput.Call(me, to, on)
		}
	}
	attach(fgTid, 1)
	attach(tgtTid, 1)

	flags := uintptr(swpNoMove | swpNoSize | swpShowWindow)
	pSetWindowPos.Call(hwnd, topmost, 0, 0, 0, 0, flags)
	pSetWindowPos.Call(hwnd, notTopmost, 0, 0, 0, 0, flags)
	pBringWindowToTop.Call(hwnd)
	pSetForegroundWnd.Call(hwnd)
	pSetActiveWindow.Call(hwnd)
	pSetFocus.Call(hwnd)

	attach(tgtTid, 0)
	attach(fgTid, 0)
}

// makeIcon builds a 16x16 32-bit .ico in memory so no asset file is needed.
func makeIcon() []byte {
	const size = 16
	pix := make([]byte, size*size*4)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)-7.5, float64(y)-7.5
			if d := dx*dx + dy*dy; d <= 7.5*7.5 {
				i := ((size-1-y)*size + x) * 4 // bottom-up rows, BGRA
				c := [4]byte{0x32, 0x7D, 0x2E, 0xFF}
				if d <= 9 {
					c = [4]byte{0xFF, 0xFF, 0xFF, 0xFF}
				}
				copy(pix[i:], c[:])
			}
		}
	}
	mask := make([]byte, size*4) // 1bpp AND mask, all zero
	dib := make([]byte, 40)
	binary.LittleEndian.PutUint32(dib[0:], 40)
	binary.LittleEndian.PutUint32(dib[4:], size)
	binary.LittleEndian.PutUint32(dib[8:], size*2)
	binary.LittleEndian.PutUint16(dib[12:], 1)
	binary.LittleEndian.PutUint16(dib[14:], 32)
	img := append(append(dib, pix...), mask...)

	hdr := make([]byte, 22)
	binary.LittleEndian.PutUint16(hdr[2:], 1) // type = icon
	binary.LittleEndian.PutUint16(hdr[4:], 1) // count
	hdr[6], hdr[7] = size, size
	binary.LittleEndian.PutUint16(hdr[10:], 1)
	binary.LittleEndian.PutUint16(hdr[12:], 32)
	binary.LittleEndian.PutUint32(hdr[14:], uint32(len(img)))
	binary.LittleEndian.PutUint32(hdr[18:], 22)
	return append(hdr, img...)
}
