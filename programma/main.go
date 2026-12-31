// Spillo AI Live: apre la pagina della diretta in una finestra sua (Edge) e la tiene aggiornata.
// Non tocca le protezioni di Windows. Il server risponde solo a questo PC; in rete legge solo gli aggiornamenti (aggiorna.go).
package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

//go:embed Spillo-Live.html
var pagina []byte

const porta = "127.0.0.1:47811"
const casa = "http://" + porta + "/"

var reV = regexp.MustCompile(`<!--v:(\d{12})-->`)

func versione(b []byte) string {
	if len(b) > 400 {
		b = b[:400]
	}
	if m := reV.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

func cartella() string {
	h, err := os.UserHomeDir()
	if err != nil {
		h = os.TempDir()
	}
	return filepath.Join(h, "Spillo AI Live")
}

// un file a metà (copia in corso) non viene mai servito: deve finire con </html>
func leggi(f string) []byte {
	b, err := os.ReadFile(f)
	if err != nil || versione(b) == "" || !bytes.HasSuffix(bytes.TrimSpace(b), []byte("</html>")) {
		return nil
	}
	return b
}

func apri(dir string) (*exec.Cmd, error) {
	b := browser()
	if b == "" {
		return nil, fmt.Errorf("non trovo Microsoft Edge né Google Chrome")
	}
	c := exec.Command(b, "--app="+casa, "--user-data-dir="+filepath.Join(dir, "dati"), "--window-size=1180,920", "--no-first-run", "--no-default-browser-check",
		"--autoplay-policy=no-user-gesture-required", "--disable-background-timer-throttling", "--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding", "--disable-background-mode")
	c.Args = append(c.Args, extra()...)
	return c, c.Start()
}

func main() {
	dir := cartella()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		avviso("Non riesco a creare la cartella " + dir + ": " + err.Error())
		return
	}
	l, err := net.Listen("tcp", porta)
	if err != nil { // è già aperto: mostra un'altra finestra dello stesso programma
		if r, e := http.Get(casa + "versione"); e == nil && r.StatusCode == 200 {
			r.Body.Close()
			if _, e = apri(dir); e != nil {
				avviso(e.Error())
			}
			return
		}
		avviso("La porta 47811 è occupata da un altro programma: riavvia il PC e riprova.")
		return
	}
	file := filepath.Join(dir, "Spillo-Live.html")
	if v := versione(leggi(file)); v < versione(pagina) {
		if err := os.WriteFile(file+".tmp", pagina, 0o644); err == nil {
			os.Rename(file+".tmp", file)
		}
	}
	var mu sync.Mutex
	buona, quando := pagina, time.Time{}
	attuale := func() []byte {
		mu.Lock()
		defer mu.Unlock()
		if s, e := os.Stat(file); e == nil && !s.ModTime().Equal(quando) {
			if b := leggi(file); b != nil {
				if versione(b) >= versione(buona) {
					buona = b
				}
				quando = s.ModTime()
			}
		}
		return buona
	}
	visto := time.Now()
	m := http.NewServeMux()
	m.HandleFunc("/versione", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		visto = time.Now()
		mu.Unlock()
		fmt.Fprint(w, versione(attuale()))
	})
	m.HandleFunc("/sveglia", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.Header.Get("Origin") == "http://"+porta {
			sveglia <- r.URL.Query().Get("on") == "1"
		}
	})
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(attuale())
	})
	ai := &Ai{Fase: "spenta", dir: filepath.Join(dir, "ai"), base: func() string { return indirizzo(attuale()) }}
	ai.rotte(m)
	(&Diretta{}).rotte(m)
	if b, e := os.ReadFile(ai.accesa()); e == nil { // il modello che scrive riparte solo se è stato scelto
		go ai.avvia(string(b) == "tutto")
	}
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != porta {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		m.ServeHTTP(w, r)
	}))
	if p, e := os.Executable(); e == nil {
		os.Remove(p + ".vecchio")
	}
	go tieniSveglio()
	go func() {
		for {
			b := attuale()
			if a := indirizzo(b); a != "" {
				if e := controlla(a, versione(b), file); e != nil {
					fmt.Println("aggiornamento:", e)
				}
				if e := rinnova(a); e != nil {
					fmt.Println("programma:", e)
				}
			}
			time.Sleep(ogni)
		}
	}()
	defer spegni()
	c, err := apri(dir)
	if err != nil {
		avviso(err.Error())
		return
	}
	c.Wait()
	for { // la finestra può vivere in un altro processo: si esce quando la pagina tace da un minuto
		mu.Lock()
		q := time.Since(visto)
		mu.Unlock()
		if q > attesa {
			return
		}
		time.Sleep(time.Second)
	}
}

var sveglia = make(chan bool, 4)
var attesa = 60 * time.Second
var ogni = 30 * time.Minute
