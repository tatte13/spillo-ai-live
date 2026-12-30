//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

func avviso(s string) {
	t, _ := syscall.UTF16PtrFromString(s)
	k, _ := syscall.UTF16PtrFromString("Spillo AI Live")
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(k)), 0x30)
}

func browser() string {
	for _, p := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`} {
		for _, e := range []string{"ProgramFiles(x86)", "ProgramFiles", "LocalAppData"} {
			if d := os.Getenv(e); d != "" {
				if f := filepath.Join(d, p); esiste(f) {
					return f
				}
			}
		}
	}
	return ""
}

func esiste(f string) bool { s, e := os.Stat(f); return e == nil && !s.IsDir() }
func extra() []string      { return nil }

// finché si trasmette Windows non va in sospensione e non spegne lo schermo; dopo torna tutto come prima
func tieniSveglio() {
	runtime.LockOSThread()
	p := syscall.NewLazyDLL("kernel32.dll").NewProc("SetThreadExecutionState")
	for on := range sveglia {
		if on {
			p.Call(0x80000000 | 1 | 2)
		} else {
			p.Call(0x80000000)
		}
	}
}

func provaLocale(string) bool { return false }

var (
	k32    = syscall.NewLazyDLL("kernel32.dll")
	gruppo uintptr
)

// figlio avvia un programma senza finestra, che si chiude da solo quando si chiude Spillo AI Live
func figlio(c *exec.Cmd) error {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if gruppo == 0 {
		gruppo, _, _ = k32.NewProc("CreateJobObjectW").Call(0, 0)
		var info [144]byte                             // JOBOBJECT_EXTENDED_LIMIT_INFORMATION su 64 bit
		*(*uint32)(unsafe.Pointer(&info[16])) = 0x2000 // KILL_ON_JOB_CLOSE
		k32.NewProc("SetInformationJobObject").Call(gruppo, 9, uintptr(unsafe.Pointer(&info[0])), uintptr(len(info)))
	}
	if e := c.Start(); e != nil {
		return e
	}
	if h, e := syscall.OpenProcess(0x0101, false, uint32(c.Process.Pid)); e == nil {
		k32.NewProc("AssignProcessToJobObject").Call(gruppo, uintptr(h))
		syscall.CloseHandle(h)
	}
	return nil
}

func spegni() {}
