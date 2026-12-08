//go:build windows

package main

// Tablet Monitor for Windows - the window app (TabletMonitor.exe). Plain Win32, no extra DLLs.
// It runs tabmon.exe (same folder) in the background with -gui and shows what it is doing.

import (
	_ "embed"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

//go:embed app.ico
var appIco []byte

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	pRegisterClassExW   = user32.NewProc("RegisterClassExW")
	pCreateWindowExW    = user32.NewProc("CreateWindowExW")
	pDefWindowProcW     = user32.NewProc("DefWindowProcW")
	pGetMessageW        = user32.NewProc("GetMessageW")
	pTranslateMessage   = user32.NewProc("TranslateMessage")
	pDispatchMessageW   = user32.NewProc("DispatchMessageW")
	pIsDialogMessageW   = user32.NewProc("IsDialogMessageW")
	pPostMessageW       = user32.NewProc("PostMessageW")
	pSendMessageW       = user32.NewProc("SendMessageW")
	pShowWindow         = user32.NewProc("ShowWindow")
	pUpdateWindow       = user32.NewProc("UpdateWindow")
	pDestroyWindow      = user32.NewProc("DestroyWindow")
	pPostQuitMessage    = user32.NewProc("PostQuitMessage")
	pSetWindowTextW     = user32.NewProc("SetWindowTextW")
	pGetWindowTextW     = user32.NewProc("GetWindowTextW")
	pEnableWindow       = user32.NewProc("EnableWindow")
	pSetFocus           = user32.NewProc("SetFocus")
	pLoadCursorW        = user32.NewProc("LoadCursorW")
	pMessageBoxW        = user32.NewProc("MessageBoxW")
	pFindWindowW        = user32.NewProc("FindWindowW")
	pSetForegroundWnd   = user32.NewProc("SetForegroundWindow")
	pBeginPaint         = user32.NewProc("BeginPaint")
	pEndPaint           = user32.NewProc("EndPaint")
	pDrawTextW          = user32.NewProc("DrawTextW")
	pDrawIconEx         = user32.NewProc("DrawIconEx")
	pInvalidateRect     = user32.NewProc("InvalidateRect")
	pAdjustWindowRectEx = user32.NewProc("AdjustWindowRectEx")
	pGetDC              = user32.NewProc("GetDC")
	pReleaseDC          = user32.NewProc("ReleaseDC")
	pSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")
	pCreateIconFromRes  = user32.NewProc("CreateIconFromResourceEx")

	pCreateFontW      = gdi32.NewProc("CreateFontW")
	pGetDeviceCaps    = gdi32.NewProc("GetDeviceCaps")
	pSelectObject     = gdi32.NewProc("SelectObject")
	pSetTextColor     = gdi32.NewProc("SetTextColor")
	pSetBkColor       = gdi32.NewProc("SetBkColor")
	pSetBkMode        = gdi32.NewProc("SetBkMode")
	pCreateSolidBrush = gdi32.NewProc("CreateSolidBrush")
	pGetStockObject   = gdi32.NewProc("GetStockObject")
	pEllipse          = gdi32.NewProc("Ellipse")
	pDeleteObject     = gdi32.NewProc("DeleteObject")

	pGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	pCreateMutexW     = kernel32.NewProc("CreateMutexW")

	pInitCommonControlsEx = comctl32.NewProc("InitCommonControlsEx")
	pShellExecuteW        = shell32.NewProc("ShellExecuteW")
)

const (
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmPaint       = 0x000F
	wmSetFont     = 0x0030
	wmSetIcon     = 0x0080
	wmCommand     = 0x0111
	wmCtlColorEdt = 0x0133
	wmCtlColorSt  = 0x0138
	wmApp         = 0x8000 + 1

	wsChild    = 0x40000000
	wsVisible  = 0x10000000
	wsTabStop  = 0x00010000
	wsVScroll  = 0x00200000
	wsCaption  = 0x00C00000
	wsSysMenu  = 0x00080000
	wsMinBox   = 0x00020000
	wsExClient = 0x00000200

	bsDefPush  = 0x1
	bsAutoChk  = 0x3
	esCenter   = 0x1
	esMulti    = 0x4
	esAutoV    = 0x40
	esReadOnly = 0x800
	esNumber   = 0x2000

	bmGetCheck    = 0xF0
	bmSetCheck    = 0xF1
	emSetSel      = 0xB1
	emReplaceSel  = 0xC2
	emLimitText   = 0xC5
	emSetCueBanr  = 0x1501
	idOK          = 1
	idStart       = 101
	idPair        = 102
	idBackup      = 103
	idSmooth      = 104
	idKeep        = 105
	idDisplaySets = 106
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type msgT struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	X, Y    int32
	Private uint32
}

type rectT struct{ L, T, R, B int32 }

type paintStruct struct {
	Hdc       uintptr
	Erase     int32
	Paint     rectT
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

func u16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func ptr(s string) uintptr { return uintptr(unsafe.Pointer(u16(s))) }

const className = "TabletMonitorWindow"

// ---------------------------------------------------------------- app state

type app struct {
	hwnd, inst                          uintptr
	scale                               float64
	fTitle, fStatus, fText, fBtn, fMono uintptr
	bgBrush                             uintptr
	icon96, iconBig, iconSmall          uintptr
	btnStart, btnPair, editPin          uintptr
	chkBackup, chkSmooth, chkKeep       uintptr
	btnDisplay, editLog                 uintptr

	eng           Engine
	st            Status
	stopping      bool
	quitAfterStop bool
	logLines      []string

	mu     sync.Mutex
	events []func()
}

var a app

func (a *app) px(v float64) int32 { return int32(v*a.scale + 0.5) }

// post runs fn on the window thread.
func (a *app) post(fn func()) {
	a.mu.Lock()
	a.events = append(a.events, fn)
	a.mu.Unlock()
	pPostMessageW.Call(a.hwnd, wmApp, 0, 0)
}

func (a *app) drain() {
	a.mu.Lock()
	ev := a.events
	a.events = nil
	a.mu.Unlock()
	for _, fn := range ev {
		fn()
	}
}

func font(pt float64, weight int, name string) uintptr {
	h, _, _ := pCreateFontW.Call(uintptr(int32(-pt*a.scale*96/72)), 0, 0, 0, uintptr(weight), 0, 0, 0,
		1 /*DEFAULT_CHARSET*/, 0, 0, 5 /*CLEARTYPE_QUALITY*/, 0, ptr(name))
	return h
}

// iconFromIco picks the best image of the embedded .ico for size px and makes an HICON.
func iconFromIco(px int) uintptr {
	if len(appIco) < 6 {
		return 0
	}
	n := int(binary.LittleEndian.Uint16(appIco[4:]))
	best, bestW := -1, 0
	for i := 0; i < n; i++ {
		e := appIco[6+16*i:]
		w := int(e[0])
		if w == 0 {
			w = 256
		}
		// smallest image >= px, else the largest
		if best < 0 || (w >= px && (bestW < px || w < bestW)) || (bestW < px && w > bestW) {
			best, bestW = i, w
		}
	}
	e := appIco[6+16*best:]
	size := binary.LittleEndian.Uint32(e[8:])
	off := binary.LittleEndian.Uint32(e[12:])
	if int(off+size) > len(appIco) {
		return 0
	}
	h, _, _ := pCreateIconFromRes.Call(uintptr(unsafe.Pointer(&appIco[off])), uintptr(size), 1, 0x00030000,
		uintptr(px), uintptr(px), 0)
	return h
}

func (a *app) child(class, text string, style, exStyle uintptr, x, y, w, h float64, id int, f uintptr) uintptr {
	hw, _, _ := pCreateWindowExW.Call(exStyle, ptr(class), ptr(text), wsChild|wsVisible|style,
		uintptr(a.px(x)), uintptr(a.px(y)), uintptr(a.px(w)), uintptr(a.px(h)), a.hwnd, uintptr(id), a.inst, 0)
	pSendMessageW.Call(hw, wmSetFont, f, 1)
	return hw
}

func checked(h uintptr) bool { r, _, _ := pSendMessageW.Call(h, bmGetCheck, 0, 0); return r == 1 }

func setCheck(h uintptr, on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	pSendMessageW.Call(h, bmSetCheck, v, 0)
}

func enable(h uintptr, on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	pEnableWindow.Call(h, v)
}

func show(h uintptr, on bool) {
	v := uintptr(0)
	if on {
		v = 5
	}
	pShowWindow.Call(h, v)
}

// ---------------------------------------------------------------- layout (in 96-dpi units)

const winW, winH = 460.0, 660.0

func (a *app) createControls() {
	a.editPin = a.child("EDIT", "", wsTabStop|esCenter|esNumber, wsExClient, 120, 304, 130, 34, 0, a.fStatus)
	pSendMessageW.Call(a.editPin, emLimitText, 6, 0)
	pSendMessageW.Call(a.editPin, emSetCueBanr, 1, ptr("6-digit code"))
	a.btnPair = a.child("BUTTON", "Pair", wsTabStop, 0, 260, 304, 80, 34, idPair, a.fText)
	a.btnStart = a.child("BUTTON", "Start", wsTabStop|bsDefPush, 0, 130, 352, 200, 46, idStart, a.fBtn)
	a.chkBackup = a.child("BUTTON", "Backup link: keep Wi-Fi ready while on the cable", wsTabStop|bsAutoChk, 0, 40, 414, 390, 24, idBackup, a.fText)
	a.chkSmooth = a.child("BUTTON", "Smooth: 60 fps on the USB cable", wsTabStop|bsAutoChk, 0, 40, 440, 390, 24, idSmooth, a.fText)
	a.chkKeep = a.child("BUTTON", "Keep the extra screen on after Stop", wsTabStop|bsAutoChk, 0, 40, 466, 390, 24, idKeep, a.fText)
	a.btnDisplay = a.child("BUTTON", "Display settings...", wsTabStop, 0, 290, 498, 140, 28, idDisplaySets, a.fText)
	a.editLog = a.child("EDIT", "", esMulti|esAutoV|esReadOnly|wsVScroll, wsExClient, 20, 532, 420, 112, 0, a.fMono)
	setCheck(a.chkBackup, setting("backup", "1") == "1")
	setCheck(a.chkSmooth, setting("smooth", "0") == "1")
	setCheck(a.chkKeep, setting("keep", "0") == "1")
}

func (a *app) paint() {
	var ps paintStruct
	hdc, _, _ := pBeginPaint.Call(a.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(a.hwnd, uintptr(unsafe.Pointer(&ps)))
	pSetBkMode.Call(hdc, 1) // transparent
	if a.icon96 != 0 {
		pDrawIconEx.Call(hdc, uintptr(a.px(winW/2-48)), uintptr(a.px(18)), a.icon96, uintptr(a.px(96)), uintptr(a.px(96)), 0, 0, 3)
	}
	text := func(s string, f uintptr, color uint32, y, h float64, flags uintptr) {
		pSelectObject.Call(hdc, f)
		pSetTextColor.Call(hdc, uintptr(color))
		r := rectT{a.px(24), a.px(y), a.px(winW - 24), a.px(y + h)}
		pDrawTextW.Call(hdc, ptr(s), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags|0x800 /*NOPREFIX*/)
	}
	const center, single, vcenter, wrap = 0x1, 0x20, 0x4, 0x10
	text("Tablet Monitor", a.fTitle, 0x202020, 120, 40, center|single|vcenter)

	// status line with a coloured dot in front
	title := a.st.Title()
	pSelectObject.Call(hdc, a.fStatus)
	m := rectT{0, 0, 2000, 100}
	pDrawTextW.Call(hdc, ptr(title), ^uintptr(0), uintptr(unsafe.Pointer(&m)), 0x400 /*CALCRECT*/ |single)
	dot := a.px(12)
	gap := a.px(8)
	total := dot + gap + m.R
	x0 := a.px(winW/2) - total/2
	y := a.px(166)
	h := a.px(32)
	colors := []uint32{0x9E9E9E, 0x0090F0, 0x30A030, 0x2020D0, 0xD07020} // BGR: grey, orange, green, red, blue
	br, _, _ := pCreateSolidBrush.Call(uintptr(colors[a.st.Color()]))
	oldB, _, _ := pSelectObject.Call(hdc, br)
	nullPen, _, _ := pGetStockObject.Call(8)
	oldP, _, _ := pSelectObject.Call(hdc, nullPen)
	pEllipse.Call(hdc, uintptr(x0), uintptr(y+(h-dot)/2), uintptr(x0+dot), uintptr(y+(h+dot)/2))
	pSelectObject.Call(hdc, oldB)
	pSelectObject.Call(hdc, oldP)
	pDeleteObject.Call(br)
	pSetTextColor.Call(hdc, 0x202020)
	r := rectT{x0 + dot + gap, y, x0 + total + a.px(4), y + h}
	pDrawTextW.Call(hdc, ptr(title), ^uintptr(0), uintptr(unsafe.Pointer(&r)), single|vcenter|0x800)

	text(a.st.Detail(), a.fText, 0x666666, 202, 96, center|wrap)
	text("Details", a.fText, 0x666666, 502, 22, single|vcenter)
	text("", a.fText, 0, 0, 0, 0)
}

// ---------------------------------------------------------------- engine

func enginePath() string {
	exe, _ := os.Executable()
	return filepath.Join(filepath.Dir(exe), "tabmon.exe")
}

func (a *app) refresh() {
	running := a.eng.Running()
	label := "Start"
	if running {
		label = "Stop"
	}
	if a.stopping {
		label = "Stopping..."
	}
	pSetWindowTextW.Call(a.btnStart, ptr(label))
	enable(a.btnStart, !a.stopping)
	for _, c := range []uintptr{a.chkBackup, a.chkSmooth, a.chkKeep} {
		enable(c, !running)
	}
	pairing := a.st.State == Pairing && !a.stopping
	show(a.editPin, pairing)
	show(a.btnPair, pairing)
	if pairing {
		pSetFocus.Call(a.editPin)
	}
	pInvalidateRect.Call(a.hwnd, 0, 1)
}

func (a *app) addLog(line string) {
	a.logLines = append(a.logLines, line)
	if len(a.logLines) > 300 {
		a.logLines = a.logLines[len(a.logLines)-200:]
		pSetWindowTextW.Call(a.editLog, ptr(strings.Join(a.logLines, "\r\n")+"\r\n"))
	} else {
		pSendMessageW.Call(a.editLog, emSetSel, 0x7FFFFFFF, 0x7FFFFFFF)
		pSendMessageW.Call(a.editLog, emReplaceSel, 0, ptr(line+"\r\n"))
	}
}

func (a *app) start() {
	exe := enginePath()
	if _, err := os.Stat(exe); err != nil {
		a.st.State, a.st.Note = Failed, "tabmon.exe is missing. Keep all the files from the zip in one folder."
		a.refresh()
		return
	}
	a.st = Status{State: Starting}
	args := engineArgs(checked(a.chkBackup), checked(a.chkSmooth), checked(a.chkKeep))
	err := a.eng.Start(exe, args,
		func(line string) {
			a.post(func() {
				a.addLog(line)
				if a.st.Handle(line) {
					a.refresh()
				}
			})
		},
		func(err error) {
			a.post(func() {
				was := a.stopping
				a.stopping = false
				a.addLog("--- stopped")
				if err != nil && !was {
					a.st.State, a.st.Note = Failed, ""
				} else {
					a.st.State, a.st.Note = Stopped, ""
				}
				a.refresh()
				if a.quitAfterStop {
					pDestroyWindow.Call(a.hwnd)
				}
			})
		})
	if err != nil {
		a.st.State, a.st.Note = Failed, "Could not start tabmon.exe: "+err.Error()
	} else {
		a.addLog("--- started")
	}
	a.refresh()
}

func (a *app) stop() {
	if !a.eng.Running() || a.stopping {
		return
	}
	a.stopping = true
	a.st.Note = "Stopping... (the extra screen turns off)"
	a.eng.Stop()
	a.refresh()
}

func (a *app) sendPin() {
	if a.st.State != Pairing {
		return
	}
	buf := make([]uint16, 16)
	pGetWindowTextW.Call(a.editPin, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	code := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, syscall.UTF16ToString(buf))
	if len(code) != 6 {
		a.st.Note = "The code has 6 digits."
		a.refresh()
		return
	}
	pSetWindowTextW.Call(a.editPin, ptr(""))
	a.eng.Send(code)
	a.st.State, a.st.Note = Starting, "Checking the code..."
	a.refresh()
}

// ---------------------------------------------------------------- window procedure

func wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmApp:
		a.drain()
		return 0
	case wmPaint:
		a.paint()
		return 0
	case wmCtlColorSt, wmCtlColorEdt:
		pSetBkColor.Call(wp, 0xFFFFFF)
		pSetTextColor.Call(wp, 0x202020)
		return a.bgBrush
	case wmCommand:
		id, code := wp&0xFFFF, (wp>>16)&0xFFFF
		if code != 0 { // only button clicks / Enter
			break
		}
		switch id {
		case idStart:
			if a.eng.Running() {
				a.stop()
			} else {
				a.start()
			}
		case idOK, idPair:
			if a.st.State == Pairing {
				a.sendPin()
			} else if id == idOK && !a.eng.Running() {
				a.start()
			}
		case idBackup:
			setSetting("backup", map[bool]string{true: "1", false: "0"}[checked(a.chkBackup)])
		case idSmooth:
			setSetting("smooth", map[bool]string{true: "1", false: "0"}[checked(a.chkSmooth)])
		case idKeep:
			setSetting("keep", map[bool]string{true: "1", false: "0"}[checked(a.chkKeep)])
		case idDisplaySets:
			pShellExecuteW.Call(0, ptr("open"), ptr("ms-settings:display"), 0, 0, 1)
		}
		return 0
	case wmClose:
		if a.eng.Running() {
			// Turn the extra screen off before going away.
			a.quitAfterStop = true
			show(hwnd, false)
			a.stop()
			return 0
		}
		pDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 /*CREATE_NO_WINDOW*/}
}

func main() {
	runtime.LockOSThread()
	// One window only: if it is already open, bring it to the front.
	pCreateMutexW.Call(0, 0, ptr("TabletMonitorGUI"))
	if e := syscall.GetLastError(); e == syscall.Errno(183) /*ERROR_ALREADY_EXISTS*/ {
		if w, _, _ := pFindWindowW.Call(ptr(className), 0); w != 0 {
			pShowWindow.Call(w, 9)
			pSetForegroundWnd.Call(w)
		}
		return
	}
	pSetProcessDPIAware.Call()
	icc := struct{ Size, ICC uint32 }{8, 0x4000 | 0xFF /*standard classes*/}
	pInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))

	a.inst, _, _ = pGetModuleHandleW.Call(0)
	dc, _, _ := pGetDC.Call(0)
	dpi, _, _ := pGetDeviceCaps.Call(dc, 90 /*LOGPIXELSY*/)
	pReleaseDC.Call(0, dc)
	a.scale = 1
	if dpi > 0 {
		a.scale = float64(dpi) / 96
	}
	a.fTitle = font(20, 600, "Segoe UI")
	a.fStatus = font(13, 400, "Segoe UI")
	a.fText = font(9.5, 400, "Segoe UI")
	a.fBtn = font(12, 600, "Segoe UI")
	a.fMono = font(8.5, 400, "Consolas")
	a.bgBrush, _, _ = pCreateSolidBrush.Call(0xFFFFFF)
	a.icon96 = iconFromIco(int(a.px(96)))
	a.iconBig = iconFromIco(int(a.px(32)))
	a.iconSmall = iconFromIco(int(a.px(16)))

	cursor, _, _ := pLoadCursorW.Call(0, 32512 /*IDC_ARROW*/)
	wc := wndClassEx{WndProc: syscall.NewCallback(wndProc), Instance: a.inst, Icon: a.iconBig, Cursor: cursor,
		Background: a.bgBrush, ClassName: u16(className), IconSm: a.iconSmall}
	wc.Size = uint32(unsafe.Sizeof(wc))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	style := uintptr(wsCaption | wsSysMenu | wsMinBox)
	r := rectT{0, 0, a.px(winW), a.px(winH)}
	pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), style, 0, 0)
	a.hwnd, _, _ = pCreateWindowExW.Call(0, ptr(className), ptr("Tablet Monitor"), style,
		0x80000000, 0x80000000, uintptr(r.R-r.L), uintptr(r.B-r.T), 0, 0, a.inst, 0)
	if a.hwnd == 0 {
		pMessageBoxW.Call(0, ptr("Could not open the window."), ptr("Tablet Monitor"), 0x10)
		return
	}
	pSendMessageW.Call(a.hwnd, wmSetIcon, 1, a.iconBig)
	pSendMessageW.Call(a.hwnd, wmSetIcon, 0, a.iconSmall)
	a.createControls()
	a.refresh()
	pShowWindow.Call(a.hwnd, 1)
	pUpdateWindow.Call(a.hwnd)
	pSetFocus.Call(a.btnStart)

	var m msgT
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if d, _, _ := pIsDialogMessageW.Call(a.hwnd, uintptr(unsafe.Pointer(&m))); d != 0 {
			continue
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	if a.eng.Running() { // e.g. Windows is shutting down
		a.eng.Stop()
	}
}
