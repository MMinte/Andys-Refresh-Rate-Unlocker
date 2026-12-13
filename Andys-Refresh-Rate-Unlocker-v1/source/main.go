package main

import (
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

//go:embed payload
var assets embed.FS
var u = syscall.NewLazyDLL("user32.dll")
var k = syscall.NewLazyDLL("kernel32.dll")
var g = syscall.NewLazyDLL("gdi32.dll")
var sh = syscall.NewLazyDLL("shell32.dll")
var ole = syscall.NewLazyDLL("ole32.dll")

func p(d *syscall.LazyDLL, n string) *syscall.LazyProc { return d.NewProc(n) }
func w(s string) uintptr {
	v, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return uintptr(unsafe.Pointer(v))
}
func ptr(a unsafe.Pointer) uintptr { return uintptr(a) }
func call(d *syscall.LazyDLL, n string, a ...uintptr) uintptr {
	r, _, _ := p(d, n).Call(a...)
	return r
}
func rgb(r, g, b uint32) uintptr { return uintptr(r | g<<8 | b<<16) }

// Andy's Installer palette, sampled from the supplied reference screenshot.
var bg = rgb(20, 18, 16)         // #141210
var panel = rgb(33, 30, 26)      // #211E1A
var field = rgb(48, 42, 36)      // #302A24
var editBG = rgb(18, 17, 15)     // #12110F
var border = rgb(60, 51, 43)     // #3C332B
var selected = rgb(81, 66, 53)   // #514235
var bronze = rgb(223, 189, 146)  // #DFBD92
var ink = rgb(242, 228, 206)     // #F2E4CE
var muted = rgb(184, 169, 150)   // #B8A996
var success = rgb(166, 201, 163) // #A6C9A3
var failure = rgb(232, 149, 137) // #E89589
var panelBrush, editBrush, borderBrush uintptr
var labelBackground = map[uintptr]uintptr{}
var labelForeground = map[uintptr]uintptr{}
var panels = []rect{{16, 83, 674, 164}, {16, 169, 674, 318}, {16, 323, 674, 446}, {16, 451, 674, 638}}
var bgBrush, fieldBrush, font, heading, smallFont, mainWin, hInstance, icon, sourceEdit, destEdit, logEdit, statusText, displayText uintptr
var buttons []uintptr
var monitorBox, modeBox, startButton, vmNameEdit uintptr
var monitors []monitorInfo
var watchPath string
var watchMonitor monitorInfo
var seen = map[uintptr]bool{}
var placed = map[uintptr]bool{}
var modeGuest, modeAuto bool
var deployed bool
var launchAfter string
var selectedAfter monitorInfo
var closeEarliest, closeDeadline time.Time

const timerID = 77

type monitorInfo struct {
	Size              uint32
	Area, Work        rect
	Flags             uint32
	Device            [32]uint16
	Hz, Width, Height uint32
}

var busy bool
var logPath string
var mu sync.Mutex
var pending []string
var finished bool
var resultOK bool
var tmpRoot string

const resultMessage = 0x8001

type wc struct {
	Size, Style                                                uint32
	Proc                                                       uintptr
	ClsExtra, WndExtra                                         int32
	Instance, Icon, Cursor, Background, Menu, Class, SmallIcon uintptr
}
type point struct{ X, Y int32 }
type msg struct {
	Hwnd           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Pt             point
	Private        uint32
}
type rect struct{ Left, Top, Right, Bottom int32 }
type drawItem struct {
	CtlType, CtlID, ItemID, Action, State uint32
	Hwnd, HDC                             uintptr
	Rect                                  rect
	Data                                  uintptr
}
type measureItem struct {
	CtlType, CtlID, ItemID, Width, Height uint32
	Data                                  uintptr
}
type browseInfo struct {
	Owner, Root, DisplayName, Title uintptr
	Flags                           uint32
	Callback, LParam                uintptr
	Image                           int32
}

func popup(s string) { call(u, "MessageBoxW", mainWin, w(s), w("Andy / Refresh Rate Unlocker"), 0x10) }
func ask(s string) bool {
	return call(u, "MessageBoxW", mainWin, w(s), w("Confirm operation"), 0x134) == 6
}
func record(s string) {
	mu.Lock()
	defer mu.Unlock()
	if logPath != "" {
		f, e := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e == nil {
			fmt.Fprintln(f, time.Now().Format("15:04:05"), s)
			f.Close()
		}
	}
}
func set(h uintptr, s string) { call(u, "SetWindowTextW", h, w(s)) }
func get(h uintptr) string {
	n := call(u, "GetWindowTextLengthW", h)
	b := make([]uint16, n+1)
	call(u, "GetWindowTextW", h, ptr(unsafe.Pointer(&b[0])), n+1)
	return syscall.UTF16ToString(b)
}
func appendLog(s string) {
	record(s)
	if logEdit != 0 {
		call(u, "SendMessageW", logEdit, 0xB1, ^uintptr(0), ^uintptr(0))
		call(u, "SendMessageW", logEdit, 0xC2, 0, w(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")+"\r\n"))
		call(u, "SendMessageW", logEdit, 0xB7, 0, 0)
	}
}
func control(class, text string, x, y, ww, hh int, style, ex, id, f uintptr) uintptr {
	h := call(u, "CreateWindowExW", ex, w(class), w(text), 0x50000000|style, uintptr(x), uintptr(y), uintptr(ww), uintptr(hh), mainWin, id, hInstance, 0)
	if h == 0 {
		panic("Cannot create control: " + class)
	}
	if f != 0 {
		call(u, "SendMessageW", h, 0x30, f, 1)
	}
	return h
}
func label(s string, x, y, ww, hh int, f uintptr) uintptr {
	h := control("STATIC", s, x, y, ww, hh, 0, 0, 0, f)
	labelBackground[h] = bg
	if y >= 83 {
		labelBackground[h] = panel
	}
	labelForeground[h] = ink
	if f == smallFont {
		labelForeground[h] = muted
	}
	return h
}
func button(s string, x, y, ww int, id uintptr) uintptr {
	h := control("BUTTON", s, x, y, ww, 36, 0x10000|0xB, 0, id, font)
	buttons = append(buttons, h)
	return h
}
func edit(s string, x, y, ww int) uintptr {
	return control("EDIT", s, x, y, ww, 29, 0x10000|0x80, 0, 0, font)
}
func mkfont(size int, weight uintptr) uintptr {
	return call(g, "CreateFontW", uintptr(int64(-size)), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 5, 0, w("Segoe UI"))
}
func initLog() {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "AndyRefreshInjector")
	if os.MkdirAll(dir, 0700) != nil {
		dir = os.TempDir()
	}
	logPath = filepath.Join(dir, "Andy-launch-"+time.Now().Format("20060102-150405")+".log")
	record("v1 native startup")
}
func enumerateMonitors() {
	monitors = nil
	cb := syscall.NewCallback(func(h, dc, r, data uintptr) uintptr {
		mi := monitorInfo{Size: 104}
		if call(u, "GetMonitorInfoW", h, ptr(unsafe.Pointer(&mi))) == 0 {
			return 1
		}
		var b [220]byte
		binary.LittleEndian.PutUint16(b[68:], 220)
		if call(u, "EnumDisplaySettingsW", ptr(unsafe.Pointer(&mi.Device[0])), ^uintptr(0), ptr(unsafe.Pointer(&b[0]))) != 0 {
			mi.Width = binary.LittleEndian.Uint32(b[172:])
			mi.Height = binary.LittleEndian.Uint32(b[176:])
			mi.Hz = binary.LittleEndian.Uint32(b[184:])
		}
		monitors = append(monitors, mi)
		return 1
	})
	call(u, "EnumDisplayMonitors", 0, 0, cb, 0)
}
func display() {
	i := int32(call(u, "SendMessageW", monitorBox, 0x147, 0, 0))
	if i < 0 || int(i) >= len(monitors) {
		set(displayText, "No active monitor detected.")
		return
	}
	m := monitors[i]
	hz := m.Hz
	if hz < 24 {
		hz = 60
	}
	if hz > 240 {
		hz = 240
	}
	set(displayText, fmt.Sprintf("%d Hz target  /  %d × %d  /  240 Hz ceiling", hz, m.Width, m.Height))
}
func fillMonitors() {
	enumerateMonitors()
	call(u, "SendMessageW", monitorBox, 0x14B, 0, 0)
	selected := 0
	for i, m := range monitors {
		name := strings.TrimPrefix(syscall.UTF16ToString(m.Device[:]), `\\.\`)
		var dd [840]byte
		binary.LittleEndian.PutUint32(dd[:], 840)
		if call(u, "EnumDisplayDevicesW", ptr(unsafe.Pointer(&m.Device[0])), 0, ptr(unsafe.Pointer(&dd[0])), 0) != 0 {
			friendly := syscall.UTF16ToString((*[128]uint16)(unsafe.Pointer(&dd[68]))[:])
			if friendly != "" && friendly != "Generic PnP Monitor" {
				name += " / " + friendly
			}
		}
		tag := ""
		if m.Flags&1 != 0 {
			selected = i
			tag = "  ·  Primary"
		}
		call(u, "SendMessageW", monitorBox, 0x143, 0, w(fmt.Sprintf("%s  ·  %d Hz  ·  %d × %d%s", name, m.Hz, m.Width, m.Height, tag)))
	}
	if len(monitors) > 0 {
		call(u, "SendMessageW", monitorBox, 0x14E, uintptr(selected), 0)
	}
	display()
}
func matchingViewer(h uintptr) bool {
	var name [128]uint16
	call(u, "GetClassNameW", h, ptr(unsafe.Pointer(&name[0])), 128)
	if syscall.UTF16ToString(name[:]) != "AppSandboxIddDisplay" || call(u, "IsWindowVisible", h) == 0 {
		return false
	}
	var pid uint32
	call(u, "GetWindowThreadProcessId", h, ptr(unsafe.Pointer(&pid)))
	proc := call(k, "OpenProcess", 0x1000, 0, uintptr(pid))
	if proc == 0 {
		return false
	}
	defer call(k, "CloseHandle", proc)
	var path [32768]uint16
	n := uint32(len(path))
	if call(k, "QueryFullProcessImageNameW", proc, 0, ptr(unsafe.Pointer(&path[0])), ptr(unsafe.Pointer(&n))) == 0 {
		return false
	}
	return strings.EqualFold(filepath.Clean(syscall.UTF16ToString(path[:n])), filepath.Clean(watchPath))
}
func watchViewer() {
	if watchPath == "" {
		return
	}
	// Clear handles which no longer refer to a viewer.
	for h := range placed {
		if call(u, "IsWindow", h) == 0 {
			delete(placed, h)
			delete(seen, h)
		}
	}
	call(u, "EnumWindows", viewerCallback, 0)
}

var viewerCallback = syscall.NewCallback(func(h, data uintptr) uintptr {
	if !matchingViewer(h) || seen[h] {
		return 1
	}
	if !placed[h] {
		var r rect
		call(u, "GetWindowRect", h, ptr(unsafe.Pointer(&r)))
		work := watchMonitor.Work
		ww, hh := r.Right-r.Left, r.Bottom-r.Top
		if ww > work.Right-work.Left {
			ww = work.Right - work.Left
		}
		if hh > work.Bottom-work.Top {
			hh = work.Bottom - work.Top
		}
		if ww <= 0 || hh <= 0 {
			return 1
		}
		x := work.Left + (work.Right-work.Left-ww)/2
		y := work.Top + (work.Bottom-work.Top-hh)/2
		if x < work.Left {
			x = work.Left
		}
		if y < work.Top {
			y = work.Top
		}
		if call(u, "IsZoomed", h) != 0 {
			call(u, "ShowWindow", h, 9)
		}
		// SWP_NOZORDER | SWP_NOACTIVATE; fit target monitor
		if call(u, "SetWindowPos", h, 0, uintptr(int64(x)), uintptr(int64(y)), uintptr(ww), uintptr(hh), 0x14) != 0 {
			placed[h] = true
			appendLog("Viewer placed on selected monitor.")
		}
	}
	// Only toggle the actual upstream menu if its current state is readable,
	// enabled and unchecked. Otherwise leave it alone; never blindly toggle.
	menu := call(u, "GetSystemMenu", h, 0)
	if menu == 0 {
		return 1
	}
	var res uintptr
	if call(u, "SendMessageTimeoutW", h, 0x116, menu, 0, 2, 300, ptr(unsafe.Pointer(&res))) == 0 {
		return 1
	}
	state := uint32(call(u, "GetMenuState", menu, 0x1030, 0))
	if state == 0xffffffff || state&3 != 0 {
		return 1
	}
	if state&8 == 0 {
		if call(u, "SendMessageTimeoutW", h, 0x112, 0x1030, 0, 2, 500, ptr(unsafe.Pointer(&res))) == 0 {
			return 1
		}
		seen[h] = true // one toggle attempt; do not fight manual user settings
		call(u, "SendMessageTimeoutW", h, 0x116, menu, 0, 2, 300, ptr(unsafe.Pointer(&res)))
		state = uint32(call(u, "GetMenuState", menu, 0x1030, 0))
	}
	if state != 0xffffffff && state&8 != 0 {
		seen[h] = true
		appendLog("Match window size enabled in viewer. Check actual guest refresh rate.")
	} else if seen[h] {
		appendLog("Automatic Match window size could not be verified; enable it manually if needed.")
	}
	return 1
})

func detectGuest() bool {
	root := os.Getenv("SystemRoot")
	if root == "" {
		return false
	}
	_, e := os.Stat(filepath.Join(root, "AppSandbox", "appsandbox-agent.exe"))
	return e == nil
}
func updateMode() {
	mode := call(u, "SendMessageW", modeBox, 0x147, 0, 0)
	modeGuest = mode == 2
	modeAuto = mode == 1
	call(u, "EnableWindow", vmNameEdit, uintptr(btoi(modeAuto && !busy && !deployed)))
	for _, h := range []uintptr{sourceEdit, monitorBox} {
		call(u, "EnableWindow", h, uintptr(btoi(!modeGuest && !busy && !deployed)))
	}
	if modeGuest {
		set(displayText, "Existing VM  /  install and verify guest driver")
	} else {
		display()
	}
}
func chooseFolder(target uintptr) {
	var buf [260]uint16
	bi := browseInfo{Owner: mainWin, DisplayName: ptr(unsafe.Pointer(&buf[0])), Title: w("Select a folder"), Flags: 0x41}
	id := call(sh, "SHBrowseForFolderW", ptr(unsafe.Pointer(&bi)))
	if id != 0 {
		defer call(ole, "CoTaskMemFree", id)
		if call(sh, "SHGetPathFromIDListW", id, ptr(unsafe.Pointer(&buf[0]))) != 0 {
			set(target, syscall.UTF16ToString(buf[:]))
		}
	}
}
func setBusy(v bool) {
	busy = v
	for _, h := range buttons {
		call(u, "EnableWindow", h, uintptr(btoi(!v)))
	}
	call(u, "EnableWindow", sourceEdit, uintptr(btoi(!v)))
	call(u, "EnableWindow", monitorBox, uintptr(btoi(!v && !modeGuest)))
	call(u, "EnableWindow", modeBox, uintptr(btoi(!v)))
	call(u, "EnableWindow", vmNameEdit, uintptr(btoi(!v && modeAuto)))
}
func btoi(v bool) int {
	if v {
		return 1
	}
	return 0
}
func extract() error {
	if tmpRoot != "" {
		return nil
	}
	root, e := os.MkdirTemp("", "AndyRefresh-")
	if e != nil {
		return e
	}
	e = fs.WalkDir(assets, "payload", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(path, "payload"), "/")
		if rel == "" {
			return nil
		}
		dst := filepath.Join(root, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(dst, 0700)
		}
		b, e := assets.ReadFile(path)
		if e != nil {
			return e
		}
		return os.WriteFile(dst, b, 0600)
	})
	if e != nil {
		os.RemoveAll(root)
		return e
	}
	tmpRoot = root
	return nil
}
func verify() (string, error) {
	var lines []string
	for _, kind := range []string{"Host", "Guest"} {
		base := "payload/" + kind + "/"
		b, e := assets.ReadFile(base + "manifest.json")
		if e != nil {
			return "", e
		}
		var m struct {
			SHA map[string]string `json:"sha256"`
		}
		if e = json.Unmarshal(b, &m); e != nil {
			return "", e
		}
		expected := 2
		if kind == "Guest" {
			expected = 4
		}
		if len(m.SHA) != expected {
			return "", fmt.Errorf("invalid %s manifest", kind)
		}
		for name, hash := range m.SHA {
			v, e := assets.ReadFile(base + name)
			if e != nil {
				return "", e
			}
			if !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(v)), hash) {
				return "", fmt.Errorf("hash mismatch: %s", name)
			}
			lines = append(lines, "Verified "+name)
		}
	}
	return strings.Join(lines, "\n") + "\nAll six embedded files match their manifest. Integrity is not publisher authentication.", nil
}
func admin() bool { return call(sh, "IsUserAnAdmin") != 0 }
func runScript(kind, name string, args ...string) (string, error) {
	if e := extract(); e != nil {
		return "", e
	}
	if _, e := verify(); e != nil {
		return "", e
	}
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	a := []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", filepath.Join(tmpRoot, kind, name), "-PayloadFolder", filepath.Join(tmpRoot, kind)}
	a = append(a, args...)
	cmd := exec.Command(ps, a...)
	cmd.Dir = tmpRoot
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, e := cmd.CombinedOutput()
	return string(out), e
}
func work(title string, fn func() (string, error)) {
	if busy {
		return
	}
	setBusy(true)
	set(statusText, "WORKING / "+title)
	appendLog("--- " + title + " ---")
	go func() {
		var out string
		var e error
		func() {
			defer func() {
				if r := recover(); r != nil {
					e = fmt.Errorf("operation panic: %v", r)
				}
			}()
			out, e = fn()
		}()
		mu.Lock()
		pending = append(pending, out)
		if e != nil {
			pending = append(pending, "ERROR: "+e.Error())
		}
		finished = true
		resultOK = e == nil
		mu.Unlock()
		call(u, "PostMessageW", mainWin, resultMessage, 0, 0)
	}()
}
func handle(id uintptr) {
	if busy || deployed || id != 105 {
		return
	}
	if modeGuest {
		if !detectGuest() {
			popup("No AppSandbox guest agent detected. Do not install the guest driver on a host PC.")
			return
		}
		if !admin() {
			popup("Open Andy as administrator inside the existing VM.")
			return
		}
		if !ask("Install the test-signed driver in this AppSandbox guest and trust its public certificate? Take a VM snapshot first. No host certificate or Secure Boot changes will be made.") {
			return
		}
		launchAfter = ""
		set(startButton, "Installing…")
		work("Guest driver", func() (string, error) { return runScript("Guest", "Install-Guest.ps1", "-Confirmed") })
		return
	}
	i := int32(call(u, "SendMessageW", monitorBox, 0x147, 0, 0))
	if i < 0 || int(i) >= len(monitors) {
		popup("Select an active monitor.")
		return
	}
	src := strings.TrimSpace(strings.Trim(get(sourceEdit), `"`))
	if src == "" {
		popup("Enter your original AppSandbox folder.")
		return
	}
	src, e := filepath.Abs(src)
	if e != nil {
		popup(e.Error())
		return
	}
	dst := filepath.Join(filepath.Dir(src), "AppSandbox-Andy-240Hz")
	if strings.EqualFold(src, dst) {
		popup("Select your original AppSandbox folder, not the patched copy.")
		return
	}
	if _, e := os.Stat(dst); e == nil {
		dst += time.Now().Format("-20060102-150405")
	}
	name := strings.TrimSpace(get(vmNameEdit))
	auto := modeAuto
	if auto {
		if name == "" {
			popup("Enter the exact existing Windows VM name.")
			return
		}
		if !admin() {
			popup("For automatic guest updates, close Andy and run Andy.exe as administrator on the HOST.")
			return
		}
		if !ask("Confirm selected VM: " + name + ". All VMs must be shut down and AppSandbox closed. Andy creates a separate patched host, preserves the original active virtual disk, stages a one-time local SYSTEM installer into a copy, trusts the bundled public test certificate INSIDE this guest only, installs and verifies the driver, shuts down once, then starts the VM again. The temporary service is disabled before installation and removed after use. No SSH, host certificate changes or security enforcement bypass. Experimental: use a disposable VM first. Continue?") {
			return
		}
	} else if !ask("Close AppSandbox and shut down its VMs first. Create a separate patched copy, including the test-signed driver for NEW VM setup? AppSandbox's normal provisioning trusts the certificate in the guest and may enable guest test-signing. The original installation is preserved.") {
		return
	}
	selectedAfter = monitors[i]
	launchAfter = filepath.Join(dst, "AppSandbox.exe")
	set(startButton, "Installing…")
	work("Host deployment", func() (string, error) {
		out, err := runScript("Host", "Install-Host.ps1", "-OriginalFolder", src, "-Destination", dst, "-Confirmed")
		if err != nil || !auto {
			return out, err
		}
		progress(out)
		return offlineGuest(dst, name)
	})
}
func wnd(h, m, wp, lp uintptr) uintptr {
	switch m {
	case 0x111:
		id := wp & 0xffff
		notification := wp >> 16 & 0xffff
		if !busy && !deployed && notification == 1 {
			if id == 201 {
				display()
				return 0
			}
			if id == 202 {
				updateMode()
				return 0
			}
		}
		if notification == 0 {
			handle(wp & 0xffff)
			return 0
		}
	case 0x14: // WM_ERASEBKGND: paint the warm panels behind native controls.
		var client rect
		call(u, "GetClientRect", h, ptr(unsafe.Pointer(&client)))
		call(u, "FillRect", wp, ptr(unsafe.Pointer(&client)), bgBrush)
		for _, r := range panels {
			call(u, "FillRect", wp, ptr(unsafe.Pointer(&r)), panelBrush)
			call(u, "FrameRect", wp, ptr(unsafe.Pointer(&r)), borderBrush)
		}
		for _, r := range []rect{{25, 349, 665, 380}, {25, 407, 665, 438}, {25, 540, 665, 632}} {
			call(u, "FrameRect", wp, ptr(unsafe.Pointer(&r)), borderBrush)
		}
		return 1
	case 0x138, 0x133, 0x134: // Static, edit and combo list colours.
		c, t, brush := field, ink, fieldBrush
		if m == 0x133 || lp == logEdit || lp == sourceEdit || lp == vmNameEdit {
			c, brush = editBG, editBrush
		} else if m == 0x138 {
			c, brush = bg, bgBrush
			if labelBackground[lp] == panel {
				c, brush = panel, panelBrush
			}
			if v, ok := labelForeground[lp]; ok {
				t = v
			}
			if lp == statusText {
				if deployed {
					t = success
				} else if strings.HasPrefix(get(lp), "STOPPED") {
					t = failure
				} else if busy {
					t = bronze
				}
			}
		}
		call(g, "SetTextColor", wp, t)
		call(g, "SetBkColor", wp, c)
		return brush
	case 0x2C: // WM_MEASUREITEM: fixed-height owner-drawn combo rows.
		mi := (*measureItem)(unsafe.Pointer(lp))
		if mi.CtlType == 3 {
			mi.Height = 25
			return 1
		}
	case 0x2B:
		di := (*drawItem)(unsafe.Pointer(lp))
		if di.CtlType == 3 { // ODT_COMBOBOX
			c, txt := field, ink
			if di.State&1 != 0 {
				c = selected
			}
			if di.State&4 != 0 {
				c, txt = panel, muted
			}
			brush := call(g, "CreateSolidBrush", c)
			call(u, "FillRect", di.HDC, ptr(unsafe.Pointer(&di.Rect)), brush)
			call(g, "DeleteObject", brush)
			if di.ItemID != 0xffffffff {
				n := int32(call(u, "SendMessageW", di.Hwnd, 0x149, uintptr(di.ItemID), 0))
				if n >= 0 && n < 32768 {
					buf := make([]uint16, n+1)
					call(u, "SendMessageW", di.Hwnd, 0x148, uintptr(di.ItemID), ptr(unsafe.Pointer(&buf[0])))
					r := di.Rect
					r.Left += 8
					r.Right -= 6
					call(g, "SetBkMode", di.HDC, 1)
					call(g, "SetTextColor", di.HDC, txt)
					old := call(g, "SelectObject", di.HDC, font)
					call(u, "DrawTextW", di.HDC, ptr(unsafe.Pointer(&buf[0])), uintptr(n), ptr(unsafe.Pointer(&r)), 0x8824)
					call(g, "SelectObject", di.HDC, old)
				}
			}
			if di.State&0x10 != 0 {
				call(u, "DrawFocusRect", di.HDC, ptr(unsafe.Pointer(&di.Rect)))
			}
			return 1
		}
		if di.CtlType == 4 {
			c, txt := field, ink
			if di.CtlID == 105 {
				c, txt = selected, ink
			}
			if di.State&4 != 0 && !deployed {
				c, txt = panel, muted
			}
			if di.State&1 != 0 {
				c, txt = bronze, bg
			}
			if deployed {
				c, txt = field, success
			}
			brush := call(g, "CreateSolidBrush", c)
			call(u, "FillRect", di.HDC, ptr(unsafe.Pointer(&di.Rect)), brush)
			call(g, "DeleteObject", brush)
			call(u, "FrameRect", di.HDC, ptr(unsafe.Pointer(&di.Rect)), borderBrush)
			call(g, "SetBkMode", di.HDC, 1)
			call(g, "SetTextColor", di.HDC, txt)
			old := call(g, "SelectObject", di.HDC, font)
			s := get(di.Hwnd)
			call(u, "DrawTextW", di.HDC, w(s), ^uintptr(0), ptr(unsafe.Pointer(&di.Rect)), 0x25)
			call(g, "SelectObject", di.HDC, old)
			if di.State&0x10 != 0 {
				r := di.Rect
				r.Left += 3
				r.Right -= 3
				r.Top += 3
				r.Bottom -= 3
				call(u, "DrawFocusRect", di.HDC, ptr(unsafe.Pointer(&r)))
			}
			return 1
		}
	case resultMessage:
		mu.Lock()
		lines := pending
		pending = nil
		done, ok := finished, resultOK
		finished = false
		mu.Unlock()
		for _, s := range lines {
			if s != "" {
				appendLog(s)
			}
		}
		if done {
			setBusy(false)
			if ok {
				deployed = true
				set(startButton, "Successful")
				call(u, "EnableWindow", startButton, 0)
				call(u, "InvalidateRect", startButton, 0, 1)
				call(u, "EnableWindow", sourceEdit, 0)
				call(u, "EnableWindow", modeBox, 0)
				call(u, "EnableWindow", vmNameEdit, 0)
				call(u, "EnableWindow", monitorBox, 0)
				if launchAfter != "" {
					watchPath = launchAfter
					watchMonitor = selectedAfter
					if modeAuto {
						set(statusText, "Driver file verified; guest rebooted / Refresh not measured.")
					} else {
						set(statusText, "Host ready / New VM driver staged, guest not verified.")
						r := call(sh, "ShellExecuteW", mainWin, w("open"), w(launchAfter), 0, w(filepath.Dir(launchAfter)), 1)
						if r <= 32 {
							appendLog(fmt.Sprintf("Launch failed (%d); open %s manually", r))
						}
					}
					call(u, "SetTimer", mainWin, timerID, 1000, 0)
					if modeAuto {
						appendLog("Completing monitor placement before closing the unlocker.")
					} else {
						appendLog("For future VMs, move the viewer to the selected monitor and enable Match window size when needed. Andy closes after host staging.")
					}
				} else {
					set(statusText, "Guest driver installed / Restart VM to finish.")
				}
				closeEarliest = time.Now().Add(2 * time.Second)
				closeDeadline = closeEarliest
				if modeAuto {
					closeDeadline = time.Now().Add(20 * time.Second)
				}
				call(u, "SetTimer", mainWin, timerID, 500, 0)

			} else {
				set(startButton, "Start")
				set(statusText, "STOPPED / See activity log.")
				updateMode()
				popup("Operation stopped. Review the activity log. No automatic retry was performed.")
			}
		}
		return 0
	case 0x113:
		if wp == timerID {
			watchViewer()
			if deployed && !closeEarliest.IsZero() && !time.Now().Before(closeEarliest) {
				viewerReady := false
				for h := range placed {
					if seen[h] {
						viewerReady = true
						break
					}
				}
				if !modeAuto || viewerReady || !time.Now().Before(closeDeadline) {
					if modeAuto && !viewerReady {
						appendLog("Monitor placement or Match window size not confirmed before exit; check the host viewer manually.")
					}
					appendLog("Operation successful. Closing unlocker; AppSandbox remains open.")
					call(u, "KillTimer", mainWin, timerID)
					call(u, "DestroyWindow", mainWin)
				}
			}
			return 0
		}
	case 0x10:
		if busy {
			popup("An operation is still running.")
			return 0
		}
		call(u, "DestroyWindow", h)
		return 0
	case 2:
		call(u, "PostQuitMessage", 0)
		return 0
	}
	return call(u, "DefWindowProcW", h, m, wp, lp)
}
// Apply the existing Start button palette to the native Windows 11 caption.
// Unsupported attributes on older Windows versions leave the system frame intact.
func styleWindowFrame(hwnd uintptr) {
	dwm := syscall.NewLazyDLL("dwmapi.dll")
	setAttr := dwm.NewProc("DwmSetWindowAttribute")
	if err := setAttr.Find(); err != nil {
		return
	}
	// DWMWA_WINDOW_CORNER_PREFERENCE, DWMWCP_ROUND.
	corner := uint32(2)
	setAttr.Call(hwnd, 33, ptr(unsafe.Pointer(&corner)), 4)
	// DWMWA_CAPTION_COLOR and DWMWA_TEXT_COLOR take COLORREF values.
	caption := uint32(selected)
	text := uint32(ink)
	setAttr.Call(hwnd, 35, ptr(unsafe.Pointer(&caption)), 4)
	setAttr.Call(hwnd, 36, ptr(unsafe.Pointer(&text)), 4)
}

func main() {
	runtime.LockOSThread()
	call(u, "SetProcessDPIAware")
	initLog()
	defer func() {
		if r := recover(); r != nil {
			s := fmt.Sprintf("Startup failed: %v\nLog: %s", r, logPath)
			record(s)
			popup(s)
		}
	}()
	defer func() {
		if tmpRoot != "" {
			os.RemoveAll(tmpRoot)
		}
	}()
	call(ole, "CoInitializeEx", 0, 2)
	defer call(ole, "CoUninitialize")
	hInstance = call(k, "GetModuleHandleW", 0)
	bgBrush = call(g, "CreateSolidBrush", bg)
	fieldBrush = call(g, "CreateSolidBrush", field)
	panelBrush = call(g, "CreateSolidBrush", panel)
	editBrush = call(g, "CreateSolidBrush", editBG)
	borderBrush = call(g, "CreateSolidBrush", border)
	font = mkfont(16, 400)
	heading = mkfont(26, 600)
	smallFont = mkfont(14, 400)
	icon = call(u, "LoadImageW", hInstance, 1, 1, 48, 48, 0)
	if icon == 0 {
		icon = call(u, "LoadIconW", hInstance, 1)
	}
	if icon == 0 {
		icon = call(u, "LoadIconW", 0, 32512)
	}
	smallIcon := call(u, "LoadImageW", hInstance, 1, 1, 16, 16, 0)
	if smallIcon == 0 {
		smallIcon = icon
	}
	cl, _ := syscall.UTF16PtrFromString("AndyRefreshNative46")
	wc := wc{Size: uint32(unsafe.Sizeof(wc{})), Proc: syscall.NewCallback(wnd), Instance: hInstance, Icon: icon, SmallIcon: smallIcon, Cursor: call(u, "LoadCursorW", 0, 32512), Background: bgBrush, Class: ptr(unsafe.Pointer(cl))}
	if call(u, "RegisterClassExW", ptr(unsafe.Pointer(&wc))) == 0 {
		panic("RegisterClassExW failed")
	}
	mainWin = call(u, "CreateWindowExW", 0, ptr(unsafe.Pointer(cl)), w("Andy's Refresh Rate Unlocker | v1"), 0x02CA0000, 0x80000000, 0x80000000, 700, 692, 0, 0, hInstance, 0)
	if mainWin == 0 {
		panic("CreateWindowExW failed")
	}
	styleWindowFrame(mainWin)
	call(u, "SendMessageW", mainWin, 0x80, 0, smallIcon) // WM_SETICON / ICON_SMALL
	call(u, "SendMessageW", mainWin, 0x80, 1, icon)      // WM_SETICON / ICON_BIG
	ic := control("STATIC", "", 26, 22, 48, 48, 3, 0, 0, 0)
	call(u, "SendMessageW", ic, 0x170, icon, 0)
	label("ANDY’S REFRESH RATE UNLOCKER", 86, 18, 580, 35, heading)
	labelForeground[label("FOR APPSANDBOX 0.1.15   /   v1", 88, 55, 560, 20, smallFont)] = bronze
	label("BEFORE YOU START", 26, 91, 638, 19, font)
	label("1. Shut down all VMs normally (do not save or suspend).", 26, 113, 638, 20, font)
	label("2. Exit AppSandbox; end AppSandbox.exe in Task Manager if still running.", 26, 137, 638, 20, font)
	labelForeground[label("01  /  Installation", 26, 178, 640, 19, smallFont)] = ink
	modeBox = control("COMBOBOX", "", 26, 199, 638, 180, 0x10000|3|0x10|0x200|0x200000, 0, 202, font)
	call(u, "SendMessageW", modeBox, 0x143, 0, w("All Future VMs"))
	call(u, "SendMessageW", modeBox, 0x143, 0, w("Existing"))
	call(u, "SendMessageW", modeBox, 0x14E, 1, 0)
	label("Host monitor", 26, 237, 638, 19, smallFont)
	monitorBox = control("COMBOBOX", "", 26, 258, 638, 200, 0x10000|3|0x10|0x200|0x200000, 0, 201, font)
	displayText = label("", 26, 293, 638, 22, font)
	labelForeground[displayText] = bronze
	labelForeground[label("02  /  Original AppSandbox folder — paste path if needed", 26, 328, 638, 19, smallFont)] = ink
	home, _ := os.UserHomeDir()
	src := filepath.Join(home, "Downloads", "AppSandbox-0.1.15-win-x64")
	exe, _ := os.Executable()
	for _, v := range []string{filepath.Dir(exe), src, filepath.Join(home, "Desktop", "AppSandbox-0.1.15-win-x64")} {
		if _, e := os.Stat(filepath.Join(v, "AppSandbox.exe")); e == nil {
			src = v
			break
		}
	}
	sourceEdit = edit(src, 26, 350, 638)
	label("Existing VM name  /  Existing mode only", 26, 387, 638, 19, smallFont)
	vmNameEdit = edit("", 26, 408, 638)
	startButton = control("BUTTON", "Start", 26, 455, 638, 44, 0x10000|0xB, 0, 105, font)
	buttons = append(buttons, startButton)
	statusText = label("READY / No changes made.", 26, 508, 638, 23, smallFont)
	logEdit = control("EDIT", "", 26, 541, 638, 90, 0x10000|0x200000|0x804|0x40, 0, 0, smallFont)
	fillMonitors()
	updateMode()
	appendLog("Ready. All Future VMs: driver staging. Existing: offline update, no SSH; original disk retained. No downloads needed.")
	call(u, "ShowWindow", mainWin, 5)
	call(u, "UpdateWindow", mainWin)
	record("Main window shown")
	var message msg
	for {
		r := call(u, "GetMessageW", ptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(r) <= 0 {
			if int32(r) < 0 {
				panic("GetMessageW failed")
			}
			break
		}
		call(u, "TranslateMessage", ptr(unsafe.Pointer(&message)))
		call(u, "DispatchMessageW", ptr(unsafe.Pointer(&message)))
	}
	record("Normal exit")
}
