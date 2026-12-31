package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

// L'indirizzo degli aggiornamenti sta nella pagina: <meta name="aggiornamenti" content="https://raw.githubusercontent.com/NOME/spillo-ai-live/main/">
// Lì ci sono Spillo-Live.html e versione.txt ("AAAAMMGGHHMM sha256"). Si legge e basta: da questo PC non parte nessun dato.
var reA = regexp.MustCompile(`<meta name="aggiornamenti" content="([^"]+)">`)

func indirizzo(b []byte) string {
	if len(b) > 2000 {
		b = b[:2000]
	}
	if m := reA.FindSubmatch(b); m != nil && (strings.HasPrefix(string(m[1]), "https://raw.githubusercontent.com/") || provaLocale(string(m[1]))) {
		return string(m[1])
	}
	return ""
}

var cl = &http.Client{Timeout: 10 * time.Minute}

func scarica(u string, max int64) ([]byte, error) {
	r, err := cl.Get(u)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("risposta %d", r.StatusCode)
	}
	return io.ReadAll(io.LimitReader(r.Body, max))
}

// controlla scarica la pagina nuova solo se è più recente e se l'impronta torna; altrimenti non tocca niente.
func controlla(base, ora, file string) error {
	t, err := scarica(base+"versione.txt?t="+fmt.Sprint(time.Now().Unix()), 200)
	if err != nil {
		return err
	}
	f := strings.Fields(string(t))
	if len(f) != 2 || len(f[0]) != 12 || f[0] <= ora {
		return nil
	}
	b, err := scarica(base+"Spillo-Live.html?v="+f[0], 200<<20)
	if err != nil {
		return err
	}
	if s := sha256.Sum256(b); hex.EncodeToString(s[:]) != f[1] || versione(b) != f[0] {
		return fmt.Errorf("file incompleto")
	}
	if err := os.WriteFile(file+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// costruzione sale quando cambia il programma stesso; programma.txt contiene "numero sha256" dell'ultimo.
const costruzione = 6

// rinnova sostituisce il file del programma con quello nuovo: si usa dalla prossima apertura.
func rinnova(base string) error {
	t, err := scarica(base+"programma.txt?t="+fmt.Sprint(time.Now().Unix()), 200)
	if err != nil {
		return err
	}
	f := strings.Fields(string(t))
	n := 0
	if len(f) == 2 {
		fmt.Sscan(f[0], &n)
	}
	io, err := os.Executable()
	if err != nil || n <= costruzione || n <= rinnovato {
		return err
	}
	b, err := scarica(base+"Spillo-AI-Live.exe?v="+f[0], 200<<20)
	if err != nil {
		return err
	}
	if s := sha256.Sum256(b); hex.EncodeToString(s[:]) != f[1] {
		return fmt.Errorf("programma incompleto")
	}
	if err := os.WriteFile(io+".nuovo", b, 0o755); err != nil {
		return err
	}
	os.Remove(io + ".vecchio")
	if err := os.Rename(io, io+".vecchio"); err != nil {
		return err
	}
	if err := os.Rename(io+".nuovo", io); err != nil {
		os.Rename(io+".vecchio", io)
		return err
	}
	rinnovato = n
	return nil
}

var rinnovato = 0
