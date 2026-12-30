//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func avviso(s string) { fmt.Println("AVVISO:", s) }
func browser() string { return os.Getenv("SPILLO_BROWSER") }
func extra() []string { return strings.Fields(os.Getenv("SPILLO_EXTRA")) }
func tieniSveglio() {
	for on := range sveglia {
		fmt.Println("sveglia", on)
	}
}

func provaLocale(u string) bool { return strings.HasPrefix(u, "http://127.0.0.1:") }
func init()                     { ogni = 5 * time.Second }

func figlio(c *exec.Cmd) error { figli = append(figli, c); return c.Start() }

var figli []*exec.Cmd

func spegni() {
	for _, c := range figli {
		c.Process.Kill()
	}
}
