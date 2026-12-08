//go:build windows

package main

// First-run setup: if there is no extra screen yet, install the free Virtual Display Driver
// (bundled, MIT licensed, signed by SignPath Foundation), add a firewall rule, switch Windows to
// "Extend" and set the new screen to the stream size. Windows asks for admin permission once.

import (
	"embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

//go:embed vdd/MttVDD.inf vdd/MttVDD.dll vdd/MttVDD.cat vdd/vdd_settings.xml
var vddFiles embed.FS

const vddHardwareID = `Root\MttVDD`
const vddDir = `C:\VirtualDisplayDriver`

var (
	shell32                     = syscall.NewLazyDLL("shell32.dll")
	pShellExecuteExW            = shell32.NewProc("ShellExecuteExW")
	pIsUserAnAdmin              = shell32.NewProc("IsUserAnAdmin")
	kernel32                    = syscall.NewLazyDLL("kernel32.dll")
	pWaitForSingleObject        = kernel32.NewProc("WaitForSingleObject")
	pGetExitCodeProcess         = kernel32.NewProc("GetExitCodeProcess")
	pCloseHandle                = kernel32.NewProc("CloseHandle")
	setupapi                    = syscall.NewLazyDLL("setupapi.dll")
	pSetupDiGetClassDevsW       = setupapi.NewProc("SetupDiGetClassDevsW")
	pSetupDiEnumDeviceInfo      = setupapi.NewProc("SetupDiEnumDeviceInfo")
	pSetupDiGetDeviceRegProp    = setupapi.NewProc("SetupDiGetDeviceRegistryPropertyW")
	pSetupDiCreateDeviceInfoLst = setupapi.NewProc("SetupDiCreateDeviceInfoList")
	pSetupDiCreateDeviceInfoW   = setupapi.NewProc("SetupDiCreateDeviceInfoW")
	pSetupDiSetDeviceRegProp    = setupapi.NewProc("SetupDiSetDeviceRegistryPropertyW")
	pSetupDiCallClassInstaller  = setupapi.NewProc("SetupDiCallClassInstaller")
	pSetupDiDestroyDevInfoList  = setupapi.NewProc("SetupDiDestroyDeviceInfoList")
	newdev                      = syscall.NewLazyDLL("newdev.dll")
	pUpdateDriverForPnP         = newdev.NewProc("UpdateDriverForPlugAndPlayDevicesW")
	pEnumDisplaySettingsW       = user32.NewProc("EnumDisplaySettingsW")
	pChangeDisplaySettingsExW   = user32.NewProc("ChangeDisplaySettingsExW")
	pSetDisplayConfig           = user32.NewProc("SetDisplayConfig")
)

type guid struct {
	D1     uint32
	D2, D3 uint16
	D4     [8]byte
}

// GUID_DEVCLASS_DISPLAY {4d36e968-e325-11ce-bfc1-08002be10318}
var displayClass = guid{0x4d36e968, 0xe325, 0x11ce, [8]byte{0xbf, 0xc1, 0x08, 0x00, 0x2b, 0xe1, 0x03, 0x18}}

type spDevinfoData struct {
	CbSize    uint32
	ClassGuid guid
	DevInst   uint32
	Reserved  uintptr
}

type shellExecuteInfo struct {
	CbSize     uint32
	FMask      uint32
	Hwnd       uintptr
	Verb       *uint16
	File       *uint16
	Parameters *uint16
	Directory  *uint16
	Show       int32
	InstApp    uintptr
	IDList     uintptr
	Class      *uint16
	KeyClass   uintptr
	HotKey     uint32
	IconOrMon  uintptr
	Process    uintptr
}

type devMode struct {
	DeviceName       [32]uint16
	SpecVersion      uint16
	DriverVersion    uint16
	Size             uint16
	DriverExtra      uint16
	Fields           uint32
	PositionX        int32
	PositionY        int32
	Orientation      uint32
	FixedOutput      uint32
	Color            int16
	Duplex           int16
	YResolution      int16
	TTOption         int16
	Collate          int16
	FormName         [32]uint16
	LogPixels        uint16
	BitsPerPel       uint32
	PelsWidth        uint32
	PelsHeight       uint32
	DisplayFlags     uint32
	DisplayFrequency uint32
	ICMMethod        uint32
	ICMIntent        uint32
	MediaType        uint32
	DitherType       uint32
	Reserved1        uint32
	Reserved2        uint32
	PanningWidth     uint32
	PanningHeight    uint32
}

func u16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func hasVirtualMonitor() bool {
	for _, m := range monitors() {
		if m.Virtual {
			return true
		}
	}
	return false
}

// firstRunSetup makes sure there is an extra screen to share. Returns nil if one is ready.
func firstRunSetup(o Options) error {
	if o.Monitor > 0 || hasVirtualMonitor() {
		return nil
	}
	if !vddInstalled() {
		logf("first-time setup: adding the extra screen for the tablet.")
		logf("Windows will ask \"Do you want to allow this app to make changes?\" - click Yes.")
		logf("If it asks to install device software from \"SignPath Foundation\", click Install.")
		exe, _ := os.Executable()
		code, err := runElevated(exe, "-install-driver")
		if err != nil {
			return fmt.Errorf("setup was cancelled (%v). Run tabmon again and click Yes", err)
		}
		if code != 0 {
			return fmt.Errorf("setup failed (code %d). Details: %s", code, filepath.Join(vddDir, "setup.log"))
		}
	}
	if vddInstalled() && attachVirtual(o.W, o.H) { // switched off when tabmon last closed: turn it on
		for i := 0; i < 10 && !hasVirtualMonitor(); i++ {
			time.Sleep(300 * time.Millisecond)
		}
		if hasVirtualMonitor() {
			logf("extra screen turned on")
			return nil
		}
	}
	logf("waiting for the extra screen to appear...")
	for i := 0; i < 25; i++ {
		if hasVirtualMonitor() {
			break
		}
		if i == 6 { // it may be mirroring the main screen: switch to "Extend"
			pSetDisplayConfig.Call(0, 0, 0, 0, 0x80|0x04) // SDC_APPLY | SDC_TOPOLOGY_EXTEND
		}
		time.Sleep(time.Second)
	}
	if !hasVirtualMonitor() {
		return errors.New("the extra screen did not appear. Restart Windows once and run tabmon again")
	}
	if err := setScreenMode(o.W, o.H); err != nil {
		logf("note: could not set the extra screen to %dx%d (%v); set it in Settings > System > Display", o.W, o.H, err)
	} else {
		logf("extra screen ready: %dx%d, to the right of your main screen", o.W, o.H)
	}
	return nil
}

// runElevated starts exe with args through the UAC prompt and waits for it.
func runElevated(exe, args string) (uint32, error) {
	sei := shellExecuteInfo{FMask: 0x40 /* SEE_MASK_NOCLOSEPROCESS */, Verb: u16("runas"),
		File: u16(exe), Parameters: u16(args), Show: 0}
	sei.CbSize = uint32(unsafe.Sizeof(sei))
	if r, _, e := pShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei))); r == 0 {
		return 0, e
	}
	defer pCloseHandle.Call(sei.Process)
	pWaitForSingleObject.Call(sei.Process, 0xFFFFFFFF)
	var code uint32
	pGetExitCodeProcess.Call(sei.Process, uintptr(unsafe.Pointer(&code)))
	return code, nil
}

// vddInstalled reports whether a Root\MttVDD device already exists.
func vddInstalled() bool {
	h, _, _ := pSetupDiGetClassDevsW.Call(uintptr(unsafe.Pointer(&displayClass)), 0, 0, 0)
	if h == 0 || h == ^uintptr(0) {
		return false
	}
	defer pSetupDiDestroyDevInfoList.Call(h)
	for i := 0; ; i++ {
		var d spDevinfoData
		d.CbSize = uint32(unsafe.Sizeof(d))
		if r, _, _ := pSetupDiEnumDeviceInfo.Call(h, uintptr(i), uintptr(unsafe.Pointer(&d))); r == 0 {
			return false
		}
		var buf [512]uint16
		var typ, need uint32
		r, _, _ := pSetupDiGetDeviceRegProp.Call(h, uintptr(unsafe.Pointer(&d)), 1, /* SPDRP_HARDWAREID */
			uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&need)))
		if r != 0 && strings.EqualFold(syscall.UTF16ToString(buf[:]), vddHardwareID) {
			return true
		}
	}
}

// installDriverElevated runs in the admin copy of tabmon (-install-driver). Exit code 0 = OK.
func installDriverElevated() int {
	os.MkdirAll(vddDir, 0o755)
	lf, _ := os.Create(filepath.Join(vddDir, "setup.log"))
	say := func(f string, a ...any) {
		if lf != nil {
			fmt.Fprintf(lf, time.Now().Format("15:04:05 ")+f+"\n", a...)
		}
	}
	defer func() {
		if lf != nil {
			lf.Close()
		}
	}()
	if r, _, _ := pIsUserAnAdmin.Call(); r == 0 {
		say("not running as administrator")
		return 2
	}

	// 1. Driver settings: one screen, with our stream size available (and preferred).
	settings := filepath.Join(vddDir, "vdd_settings.xml")
	if _, err := os.Stat(settings); err != nil {
		b, _ := vddFiles.ReadFile("vdd/vdd_settings.xml")
		x := strings.Replace(string(b), "<resolutions>",
			"<resolutions>\n        <resolution>\n            <width>1280</width>\n            <height>720</height>\n"+
				"            <refresh_rate>60</refresh_rate>\n        </resolution>", 1)
		if err := os.WriteFile(settings, []byte(x), 0o644); err != nil {
			say("writing settings: %v", err)
			return 3
		}
	}

	// 2. Driver files.
	dir := filepath.Join(vddDir, "driver")
	os.MkdirAll(dir, 0o755)
	for _, n := range []string{"MttVDD.inf", "MttVDD.dll", "MttVDD.cat"} {
		b, _ := vddFiles.ReadFile("vdd/" + n)
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			say("writing %s: %v", n, err)
			return 4
		}
	}
	inf := filepath.Join(dir, "MttVDD.inf")

	// 3. Create the Root\MttVDD device (what "devcon install" does) and install the driver on it.
	if !vddInstalled() {
		h, _, e := pSetupDiCreateDeviceInfoLst.Call(uintptr(unsafe.Pointer(&displayClass)), 0)
		if h == 0 || h == ^uintptr(0) {
			say("SetupDiCreateDeviceInfoList: %v", e)
			return 5
		}
		var d spDevinfoData
		d.CbSize = uint32(unsafe.Sizeof(d))
		r, _, e := pSetupDiCreateDeviceInfoW.Call(h, uintptr(unsafe.Pointer(u16("Display"))),
			uintptr(unsafe.Pointer(&displayClass)), 0, 0, 1 /* DICD_GENERATE_ID */, uintptr(unsafe.Pointer(&d)))
		if r == 0 {
			say("SetupDiCreateDeviceInfo: %v", e)
			pSetupDiDestroyDevInfoList.Call(h)
			return 6
		}
		hwid := syscall.StringToUTF16(vddHardwareID) // ends with one NUL; add the second for REG_MULTI_SZ
		hwid = append(hwid, 0)
		r, _, e = pSetupDiSetDeviceRegProp.Call(h, uintptr(unsafe.Pointer(&d)), 1, /* SPDRP_HARDWAREID */
			uintptr(unsafe.Pointer(&hwid[0])), uintptr(len(hwid)*2))
		if r == 0 {
			say("SetupDiSetDeviceRegistryProperty: %v", e)
			pSetupDiDestroyDevInfoList.Call(h)
			return 7
		}
		r, _, e = pSetupDiCallClassInstaller.Call(0x19 /* DIF_REGISTERDEVICE */, h, uintptr(unsafe.Pointer(&d)))
		pSetupDiDestroyDevInfoList.Call(h)
		if r == 0 {
			say("DIF_REGISTERDEVICE: %v", e)
			return 8
		}
		say("device created")
	}
	var reboot int32
	r, _, e := pUpdateDriverForPnP.Call(0, uintptr(unsafe.Pointer(u16(vddHardwareID))),
		uintptr(unsafe.Pointer(u16(inf))), 1 /* INSTALLFLAG_FORCE */, uintptr(unsafe.Pointer(&reboot)))
	if r == 0 {
		say("installing the driver failed: %v", e)
		return 9
	}
	say("driver installed (reboot needed: %v)", reboot != 0)

	// 4. Firewall: allow tabmon on private networks (finding the tablet on Wi-Fi), so Windows doesn't ask.
	exe, _ := os.Executable()
	cmd := exec.Command("netsh", "advfirewall", "firewall", "add", "rule", "name=Tablet Monitor", "dir=in",
		"action=allow", "program="+exe, "profile=private,domain", "enable=yes")
	hideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		say("firewall rule: %v %s", err, out) // not fatal
	}
	return 0
}

// setScreenMode sets the virtual monitor to w x h and places it to the right of the main screen.
func setScreenMode(w, h int) error {
	var vm, primary monitor
	for _, m := range monitors() {
		if m.Virtual && vm.Device == "" {
			vm = m
		}
		if m.Primary {
			primary = m
		}
	}
	if vm.Device == "" {
		return errors.New("no virtual screen")
	}
	if vm.W() == w && vm.H() == h {
		return nil
	}
	dev := u16(vm.Device)
	found := false
	for i := 0; ; i++ {
		var dm devMode
		dm.Size = uint16(unsafe.Sizeof(dm))
		if r, _, _ := pEnumDisplaySettingsW.Call(uintptr(unsafe.Pointer(dev)), uintptr(i), uintptr(unsafe.Pointer(&dm))); r == 0 {
			break
		}
		if int(dm.PelsWidth) == w && int(dm.PelsHeight) == h {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("the screen doesn't offer %dx%d", w, h)
	}
	var dm devMode
	dm.Size = uint16(unsafe.Sizeof(dm))
	pEnumDisplaySettingsW.Call(uintptr(unsafe.Pointer(dev)), ^uintptr(0) /* ENUM_CURRENT_SETTINGS */, uintptr(unsafe.Pointer(&dm)))
	dm.PelsWidth, dm.PelsHeight = uint32(w), uint32(h)
	dm.PositionX, dm.PositionY = primary.R.Right, primary.R.Top
	dm.Fields = 0x80000 | 0x100000 | 0x20 // DM_PELSWIDTH | DM_PELSHEIGHT | DM_POSITION
	r, _, _ := pChangeDisplaySettingsExW.Call(uintptr(unsafe.Pointer(dev)), uintptr(unsafe.Pointer(&dm)), 0,
		0x1|0x10000000 /* CDS_UPDATEREGISTRY | CDS_NORESET */, 0)
	if int32(r) != 0 {
		return fmt.Errorf("Windows refused the change (%d)", int32(r))
	}
	pChangeDisplaySettingsExW.Call(0, 0, 0, 0, 0) // apply
	time.Sleep(time.Second)
	return nil
}

// ---------------------------------------------------------------- turning the screen on / off

type displayAdapter struct {
	Name     string // \\.\DISPLAYn
	Desc     string // adapter name, e.g. "Virtual Display Driver"
	Attached bool   // part of the desktop (turned on)
}

func displayAdapters() []displayAdapter {
	var out []displayAdapter
	for i := uint32(0); ; i++ {
		var dd displayDevice
		dd.Cb = uint32(unsafe.Sizeof(dd))
		if r, _, _ := pEnumDisplayDevicesW.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dd)), 0); r == 0 {
			return out
		}
		out = append(out, displayAdapter{Name: syscall.UTF16ToString(dd.DeviceName[:]),
			Desc: syscall.UTF16ToString(dd.DeviceString[:]), Attached: dd.StateFlags&1 != 0})
	}
}

func isVirtualAdapter(desc string) bool {
	l := strings.ToLower(desc)
	for _, k := range []string{"virtual", "idd", "parsec", "usbmmidd", "dummy", "spacedesk", "deskreen"} {
		if strings.Contains(l, k) {
			return true
		}
	}
	return false
}

// attachVirtual turns on a switched-off virtual screen at w x h, right of the main screen.
func attachVirtual(w, h int) bool {
	var primary monitor
	for _, m := range monitors() {
		if m.Primary {
			primary = m
		}
	}
	for _, a := range displayAdapters() {
		if a.Attached || !strings.Contains(strings.ToLower(a.Desc), "virtual display") {
			continue
		}
		var dm devMode
		dm.Size = uint16(unsafe.Sizeof(dm))
		dm.PelsWidth, dm.PelsHeight, dm.BitsPerPel, dm.DisplayFrequency = uint32(w), uint32(h), 32, 60
		dm.PositionX, dm.PositionY = primary.R.Right, primary.R.Top
		dm.Fields = 0x80000 | 0x100000 | 0x20 | 0x40000 | 0x400000 // size, position, bits, frequency
		r, _, _ := pChangeDisplaySettingsExW.Call(uintptr(unsafe.Pointer(u16(a.Name))), uintptr(unsafe.Pointer(&dm)), 0,
			0x1|0x10000000 /* CDS_UPDATEREGISTRY | CDS_NORESET */, 0)
		if int32(r) == 0 {
			pChangeDisplaySettingsExW.Call(0, 0, 0, 0, 0)
			return true
		}
	}
	return false
}

// screenOff switches the shared screen off if it's a virtual one (like "Disconnect this display").
// Windows moves the windows that were on it back to the main screen.
func screenOff(scr Screen) {
	ws, ok := scr.(*winScreen)
	if !ok || !ws.mon.Virtual || ws.mon.Primary {
		return
	}
	var dm devMode
	dm.Size = uint16(unsafe.Sizeof(dm))
	dm.Fields = 0x80000 | 0x100000 | 0x20 // width = height = 0 at position 0,0 = detach
	r, _, _ := pChangeDisplaySettingsExW.Call(uintptr(unsafe.Pointer(u16(ws.mon.Device))), uintptr(unsafe.Pointer(&dm)), 0,
		0x1|0x10000000, 0)
	if int32(r) == 0 {
		pChangeDisplaySettingsExW.Call(0, 0, 0, 0, 0)
		logf("extra screen turned off")
	}
}
