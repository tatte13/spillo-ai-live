//go:build windows

package main

import (
	"os"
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
