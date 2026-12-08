//go:build windows

package main

// TabletMonitor-Setup.exe: installs Tablet Monitor for this user (no admin needed) into
// %LOCALAPPDATA%\Programs\Tablet Monitor, adds Start menu + desktop shortcuts and an entry in
// Settings > Apps. "Uninstall.exe /uninstall" (a copy of this program) removes it again.

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

//go:embed payload.zip
var payload []byte

const (
	appName    = "Tablet Monitor"
	appVersion = "0.2.0"
	regKey     = `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\TabletMonitor`
)

var (
	user32       = syscall.NewLazyDLL("user32.dll")
	pMessageBoxW = user32.NewProc("MessageBoxW")
)

func u16(s string) uintptr { p, _ := syscall.UTF16PtrFromString(s); return uintptr(unsafe.Pointer(p)) }

func box(text string, flags uintptr) uintptr {
	r, _, _ := pMessageBoxW.Call(0, u16(text), u16(appName+" Setup"), flags|0x00010000 /*SETFOREGROUND*/)
	return r
}

const (
	mbOK, mbYesNo = 0x0, 0x4
	mbInfo, mbQ   = 0x40, 0x20
	mbErr, idYes  = 0x10, 6
)

func installDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	return filepath.Join(base, "Programs", appName)
}

func hidden(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return c
}

func running(image string) bool {
	out, _ := hidden("tasklist", "/FI", "IMAGENAME eq "+image, "/NH").Output()
	return strings.Contains(strings.ToLower(string(out)), strings.ToLower(image))
}

// closeApp asks a running Tablet Monitor to close (it turns the extra screen off first).
func closeApp() {
	if !running("TabletMonitor.exe") && !running("tabmon.exe") {
		return
	}
	hidden("taskkill", "/IM", "TabletMonitor.exe").Run()
	for i := 0; i < 40 && (running("TabletMonitor.exe") || running("tabmon.exe")); i++ {
		time.Sleep(250 * time.Millisecond)
	}
	hidden("taskkill", "/F", "/IM", "TabletMonitor.exe").Run()
	hidden("taskkill", "/F", "/IM", "tabmon.exe").Run()
	time.Sleep(500 * time.Millisecond)
}

func unzip(dst string) (int64, error) {
	zr, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return 0, err
	}
	var total int64
	for _, f := range zr.File {
		p := filepath.Join(dst, filepath.FromSlash(f.Name))
		if !strings.HasPrefix(p, filepath.Clean(dst)+string(os.PathSeparator)) {
			continue
		}
		if f.FileInfo().IsDir() {
			os.MkdirAll(p, 0o755)
			continue
		}
		os.MkdirAll(filepath.Dir(p), 0o755)
		r, err := f.Open()
		if err != nil {
			return total, err
		}
		w, err := os.Create(p)
		if err != nil {
			r.Close()
			return total, err
		}
		n, err := io.Copy(w, r)
		r.Close()
		w.Close()
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o755)
}

func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// shortcuts creates (or with remove=true deletes) the Start menu and desktop shortcuts.
func shortcuts(dir string, remove bool) {
	exe := filepath.Join(dir, "TabletMonitor.exe")
	script := `$ws = New-Object -ComObject WScript.Shell
$places = @([Environment]::GetFolderPath('Programs'), [Environment]::GetFolderPath('Desktop'))
foreach ($p in $places) {
  $lnk = Join-Path $p 'Tablet Monitor.lnk'
  if (` + map[bool]string{true: "$true", false: "$false"}[remove] + `) { Remove-Item -LiteralPath $lnk -ErrorAction SilentlyContinue; continue }
  $s = $ws.CreateShortcut($lnk)
  $s.TargetPath = ` + psQuote(exe) + `
  $s.WorkingDirectory = ` + psQuote(dir) + `
  $s.IconLocation = ` + psQuote(exe+",0") + `
  $s.Description = 'Use your tablet as an extra screen'
  $s.Save()
}`
	hidden("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script).Run()
}

func reg(args ...string) { hidden("reg", args...).Run() }

func install() {
	dir := installDir()
	if box("Install "+appName+" "+appVersion+" on this computer?\n\nFolder: "+dir+
		"\n\nIt adds a Start menu and a desktop shortcut. No admin rights needed.", mbYesNo|mbQ) != idYes {
		return
	}
	closeApp()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		box("Could not create the folder:\n"+err.Error(), mbErr)
		os.Exit(1)
	}
	size, err := unzip(dir)
	if err != nil {
		box("Installing failed:\n"+err.Error()+"\n\nIf Tablet Monitor is open, close it and run Setup again.", mbErr)
		os.Exit(1)
	}
	self, _ := os.Executable()
	uninst := filepath.Join(dir, "Uninstall.exe")
	if !strings.EqualFold(self, uninst) {
		copyFile(self, uninst)
	}
	shortcuts(dir, false)
	exe := filepath.Join(dir, "TabletMonitor.exe")
	reg("add", regKey, "/f", "/v", "DisplayName", "/d", appName)
	reg("add", regKey, "/f", "/v", "DisplayVersion", "/d", appVersion)
	reg("add", regKey, "/f", "/v", "Publisher", "/d", "vairag-dev")
	reg("add", regKey, "/f", "/v", "DisplayIcon", "/d", exe)
	reg("add", regKey, "/f", "/v", "InstallLocation", "/d", dir)
	reg("add", regKey, "/f", "/v", "UninstallString", "/d", `"`+uninst+`" /uninstall`)
	reg("add", regKey, "/f", "/v", "NoModify", "/t", "REG_DWORD", "/d", "1")
	reg("add", regKey, "/f", "/v", "NoRepair", "/t", "REG_DWORD", "/d", "1")
	reg("add", regKey, "/f", "/v", "EstimatedSize", "/t", "REG_DWORD", "/d", fmt.Sprint(size/1024))
	if box(appName+" is installed.\n\nOpen it now?\n(You'll also find it in the Start menu and on the desktop.)",
		mbYesNo|mbInfo) == idYes {
		c := exec.Command(exe)
		c.Dir = dir
		c.Start()
	}
}

func uninstall() {
	dir := installDir()
	if box("Remove "+appName+" from this computer?", mbYesNo|mbQ) != idYes {
		return
	}
	closeApp()
	shortcuts(dir, true)
	reg("delete", regKey, "/f")
	self, _ := os.Executable()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if !strings.EqualFold(p, self) {
			os.RemoveAll(p)
		}
	}
	// This program is inside the folder: remove the rest a moment after it has exited.
	hidden("cmd", "/c", "ping -n 3 127.0.0.1 >nul & rmdir /s /q \""+dir+"\"").Start()
	box(appName+" was removed.\n\nThe virtual screen driver it added stays installed (it does nothing "+
		"while Tablet Monitor isn't running). To remove it too: Device Manager > Display adapters > "+
		"Virtual Display Driver > Uninstall device.", mbOK|mbInfo)
}

func main() {
	for _, a := range os.Args[1:] {
		if strings.EqualFold(a, "/uninstall") || strings.EqualFold(a, "-uninstall") {
			uninstall()
			return
		}
	}
	install()
}
