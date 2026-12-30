//go:build !windows

package main

import (
	"fmt"
	"os"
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
