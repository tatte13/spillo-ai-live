package main

// L'AI di Spillo gira tutta su questo PC: llama-server scrive la risposta, voce.exe la legge. I commenti non escono dal computer.
// I pezzi si scaricano una volta sola, quando si preme il tasto nella pagina, e si accettano solo se l'impronta torna.

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/bzip2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

type pezzo struct {
	Nome, Url, Sha256, Tipo string
	Mb                      int
}

type Ai struct {
	mu     sync.Mutex
	Fase   string `json:"fase"` // spenta, scarico, avvio, pronta, errore
	Perc   int    `json:"perc"`
	Cosa   string `json:"cosa"`
	Errore string `json:"errore"`
	Scheda string `json:"scheda"`
	Mb     int    `json:"mb"`
	Testa  bool   `json:"testa"` // true: scrive anche le risposte. false: c'è solo la voce, leggera, per i nomi
	testa  *exec.Cmd
	dir    string
	base   func() string
	chiave string
	voceMu sync.Mutex
	in     io.WriteCloser
	out    *bufio.Reader
	gira   bool
}

const portaAi = "127.0.0.1:47812"

func (a *Ai) metti(f func()) { a.mu.Lock(); f(); a.mu.Unlock() }

func (a *Ai) stato() []byte { a.mu.Lock(); defer a.mu.Unlock(); b, _ := json.Marshal(a); return b }

func (a *Ai) accesa() string { return filepath.Join(a.dir, "accesa") }

// lista dei pezzi: quella online, altrimenti l'ultima salvata
func (a *Ai) pezzi() ([]pezzo, error) {
	f := filepath.Join(a.dir, "componenti.json")
	leggi := func(b []byte) (l []pezzo, e error) {
		if e = json.Unmarshal(b, &l); e == nil && len(l) < 4 {
			e = fmt.Errorf("lista incompleta")
		}
		return
	}
	if u := a.base(); u != "" {
		if b, e := scarica(u+"componenti.json?t="+fmt.Sprint(time.Now().Unix()), 1<<20); e == nil {
			if l, e := leggi(b); e == nil {
				os.WriteFile(f, b, 0o644)
				return l, nil
			}
		}
	}
	b, e := os.ReadFile(f)
	if e != nil {
		return nil, fmt.Errorf("non riesco a leggere la lista dei pezzi: controlla la connessione")
	}
	return leggi(b)
}

func permesso(u string) bool {
	for _, h := range []string{"https://github.com/", "https://raw.githubusercontent.com/", "docker:"} {
		if strings.HasPrefix(u, h) {
			return true
		}
	}
	return provaLocale(u)
}

var lungo = &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 60 * time.Second}}

func (a *Ai) apriUrl(u string, da int64) (*http.Response, error) {
	tok := ""
	if strings.HasPrefix(u, "docker:") { // docker:ai/gemma4@sha256:... (modello su Docker Hub, senza account)
		p := strings.SplitN(u[7:], "@", 2)
		b, e := scarica("https://auth.docker.io/token?service=registry.docker.io&scope=repository:"+p[0]+":pull", 1<<20)
		if e != nil {
			return nil, e
		}
		var t struct{ Token string }
		json.Unmarshal(b, &t)
		tok, u = t.Token, "https://registry-1.docker.io/v2/"+p[0]+"/blobs/"+p[1]
	}
	q, e := http.NewRequest("GET", u, nil)
	if e != nil {
		return nil, e
	}
	if tok != "" {
		q.Header.Set("Authorization", "Bearer "+tok)
	}
	if da > 0 {
		q.Header.Set("Range", fmt.Sprintf("bytes=%d-", da))
	}
	return lungo.Do(q)
}

func impronta(f string) string {
	r, e := os.Open(f)
	if e != nil {
		return ""
	}
	defer r.Close()
	h := sha256.New()
	io.Copy(h, r)
	return hex.EncodeToString(h.Sum(nil))
}

// prendi scarica un pezzo riprendendo da dove era rimasto e lo apre nella sua cartella
func (a *Ai) prendi(p pezzo, fatti, tot int64) (string, error) {
	d := filepath.Join(a.dir, p.Nome+"-"+p.Sha256[:8])
	ok := filepath.Join(d, "fatto")
	if _, e := os.Stat(ok); e == nil {
		return d, nil
	}
	if !permesso(p.Url) {
		return "", fmt.Errorf("indirizzo non previsto per %s", p.Nome)
	}
	f := filepath.Join(a.dir, p.Nome+"-"+p.Sha256[:8]+".parte")
	for giro := 0; ; giro++ {
		var ho int64
		if s, e := os.Stat(f); e == nil {
			ho = s.Size()
		}
		r, e := a.apriUrl(p.Url, ho)
		if e == nil {
			switch r.StatusCode {
			case 200:
				ho = 0
			case 206:
			case 416: // già tutto
			default:
				e = fmt.Errorf("risposta %d", r.StatusCode)
			}
			if e == nil && r.StatusCode != 416 {
				fl := os.O_CREATE | os.O_WRONLY | os.O_APPEND
				if ho == 0 {
					fl = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
				}
				var w *os.File
				if w, e = os.OpenFile(f, fl, 0o644); e != nil {
					r.Body.Close()
					return "", e
				}
				buf := make([]byte, 1<<20)
				for e == nil {
					n, er := r.Body.Read(buf)
					if n > 0 {
						if _, ew := w.Write(buf[:n]); ew != nil {
							w.Close()
							r.Body.Close()
							return "", fmt.Errorf("non riesco a scrivere sul disco (spazio finito?): %v", ew)
						}
						ho += int64(n)
						a.metti(func() { a.Perc = int(min(99, (fatti+ho)*100/max(1, tot))) })
					}
					if er == io.EOF {
						break
					}
					e = er
				}
				w.Close()
			}
			r.Body.Close()
		}
		if e == nil {
			if impronta(f) == p.Sha256 {
				break
			}
			os.Remove(f)
			e = fmt.Errorf("file rovinato")
		}
		if giro >= 8 {
			return "", fmt.Errorf("scaricamento di %s non riuscito: %v", p.Nome, e)
		}
		time.Sleep(time.Duration(2+giro*3) * time.Second)
	}
	a.metti(func() { a.Cosa = "preparo " + p.Nome })
	os.RemoveAll(d)
	if e := os.MkdirAll(d, 0o755); e != nil {
		return "", e
	}
	var e error
	switch p.Tipo {
	case "zip":
		e = apriZip(f, d)
	case "tar.bz2":
		e = apriTar(f, d)
	default:
		e = os.Rename(f, filepath.Join(d, "modello.gguf"))
	}
	if e != nil {
		return "", e
	}
	os.Remove(f)
	return d, os.WriteFile(ok, nil, 0o644)
}

func dentro(d, nome string) (string, error) {
	p := filepath.Join(d, filepath.FromSlash(nome))
	if !filepath.IsLocal(filepath.FromSlash(nome)) {
		return "", fmt.Errorf("percorso strano: %s", nome)
	}
	return p, os.MkdirAll(filepath.Dir(p), 0o755)
}

func scrivi(p string, r io.Reader) error {
	w, e := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if e != nil {
		return e
	}
	_, e = io.Copy(w, r)
	if c := w.Close(); e == nil {
		e = c
	}
	return e
}

func apriZip(f, d string) error {
	z, e := zip.OpenReader(f)
	if e != nil {
		return e
	}
	defer z.Close()
	for _, x := range z.File {
		if x.FileInfo().IsDir() {
			continue
		}
		p, e := dentro(d, x.Name)
		if e != nil {
			return e
		}
		r, e := x.Open()
		if e != nil {
			return e
		}
		e = scrivi(p, r)
		r.Close()
		if e != nil {
			return e
		}
	}
	return nil
}

func apriTar(f, d string) error {
	r, e := os.Open(f)
	if e != nil {
		return e
	}
	defer r.Close()
	t := tar.NewReader(bzip2.NewReader(bufio.NewReaderSize(r, 1<<20)))
	for {
		h, e := t.Next()
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
		if h.Typeflag != tar.TypeReg || strings.Contains(h.Name, "/dict/") || strings.Contains(h.Name, "zh") { // il cinese non serve
			continue
		}
		p, e := dentro(d, h.Name)
		if e != nil {
			return e
		}
		if e = scrivi(p, t); e != nil {
			return e
		}
	}
}

func trova(d, nome string) string {
	r := ""
	filepath.WalkDir(d, func(p string, x os.DirEntry, e error) error {
		if e == nil && !x.IsDir() && strings.EqualFold(x.Name(), nome) && r == "" {
			r = p
		}
		return nil
	})
	return r
}

func eseguibile(n string) string {
	if runtime.GOOS == "windows" {
		return n + ".exe"
	}
	return n
}

// avvia scarica quello che manca e accende scrittura e voce
func (a *Ai) avvia(tutto bool) {
	a.mu.Lock()
	if a.Fase == "pronta" && a.Testa == tutto {
		a.mu.Unlock()
		return
	}
	if a.gira {
		a.mu.Unlock()
		return
	}
	a.gira = true
	a.Fase, a.Perc, a.Errore, a.Cosa = "scarico", 0, "", "controllo"
	a.mu.Unlock()
	if e := a.accendi(tutto); e != nil {
		a.metti(func() { a.Fase, a.Errore = "errore", e.Error() })
	}
	a.metti(func() { a.gira = false })
}

func (a *Ai) accendi(tutto bool) error {
	if e := os.MkdirAll(a.dir, 0o755); e != nil {
		return e
	}
	l, e := a.pezzi()
	if e != nil {
		return e
	}
	modo := "voce"
	if tutto {
		modo = "tutto"
	} else {
		l = l[:2] // voce e parlata: in componenti.json sono i primi due
		a.spegniTesta()
	}
	os.WriteFile(a.accesa(), []byte(modo), 0o644)
	var tot, fatti int64
	for _, p := range l {
		tot += int64(p.Mb) << 20
	}
	a.metti(func() { a.Mb = int(tot >> 20) })
	d := map[string]string{}
	for _, p := range l {
		a.metti(func() { a.Cosa = "scarico " + p.Nome })
		if d[p.Nome], e = a.prendi(p, fatti, tot); e != nil {
			return e
		}
		fatti += int64(p.Mb) << 20
		vecchi, _ := filepath.Glob(filepath.Join(a.dir, p.Nome+"-*"))
		for _, v := range vecchi {
			if v != d[p.Nome] {
				os.RemoveAll(v)
			}
		}
	}
	a.metti(func() { a.Fase, a.Perc, a.Cosa = "avvio", 100, "accendo l'AI" })
	a.voceMu.Lock()
	parla := a.in != nil
	a.voceMu.Unlock()
	if parla {
	} else if e = a.accendiVoce(trova(d["voce"], eseguibile("voce")), filepath.Dir(trova(d["parlata"], "model.int8.onnx"))); e != nil {
		return e
	}
	if !tutto {
		a.metti(func() { a.Fase, a.Cosa = "pronta", "" })
		return nil
	}
	if e = a.accendiTesta(trova(d["motore"], eseguibile("llama-server")), filepath.Join(d["cervello"], "modello.gguf")); e != nil {
		return e
	}
	a.metti(func() { a.Fase, a.Cosa, a.Testa = "pronta", "", true })
	return nil
}

// spegniTesta chiude il modello che scrive e libera scheda video e memoria
func (a *Ai) spegniTesta() {
	a.mu.Lock()
	c := a.testa
	a.testa, a.Testa, a.Scheda = nil, false, ""
	a.mu.Unlock()
	if c != nil {
		c.Process.Kill()
	}
}

func (a *Ai) accendiVoce(exe, dir string) error {
	n := max(2, min(6, runtime.NumCPU()/2))
	c := exec.Command(exe, dir, fmt.Sprint(n))
	c.Dir = filepath.Dir(exe)
	in, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	if e := figlio(c); e != nil {
		return fmt.Errorf("la voce non parte: %v", e)
	}
	r := bufio.NewReaderSize(out, 1<<16)
	if b, e := blocco(r); e != nil || string(b) != "ok" {
		return fmt.Errorf("la voce non si carica")
	}
	a.voceMu.Lock()
	a.in, a.out = in, r
	a.voceMu.Unlock()
	go func() {
		c.Wait()
		a.voceMu.Lock()
		a.in = nil
		a.voceMu.Unlock()
		a.caduta("la voce si è fermata")
	}()
	return nil
}

func (a *Ai) caduta(s string) {
	a.metti(func() {
		if a.Fase == "pronta" {
			a.Fase, a.Errore = "errore", s
		}
	})
}

func blocco(r io.Reader) ([]byte, error) {
	var n uint32
	if e := binary.Read(r, binary.LittleEndian, &n); e != nil {
		return nil, e
	}
	if n > 50<<20 {
		return nil, fmt.Errorf("risposta strana")
	}
	b := make([]byte, n)
	_, e := io.ReadFull(r, b)
	return b, e
}

var reScheda = regexp.MustCompile(`(?m)(?:Vulkan|CUDA)\d+\s*:\s*(.+)$`)

func (a *Ai) accendiTesta(exe, modello string) error {
	k := make([]byte, 16)
	rand.Read(k)
	a.chiave = hex.EncodeToString(k)
	logf := filepath.Join(a.dir, "ai.log")
	w, _ := os.Create(logf)
	// -fit lascia libera un po' di memoria della scheda video per la scena 3D e per la diretta
	c := exec.Command(exe, "-m", modello, "--host", "127.0.0.1", "--port", strings.Split(portaAi, ":")[1], "-c", "4096", "-np", "1", "-fitt", "1200", "--no-ui", "--offline", "-cram", "0", "--reasoning", "off")
	c.Env = append(os.Environ(), "LLAMA_API_KEY="+a.chiave)
	c.Dir = filepath.Dir(exe)
	c.Stdout, c.Stderr = w, w
	if e := figlio(c); e != nil {
		return fmt.Errorf("l'AI non parte: %v", e)
	}
	a.metti(func() { a.testa = c })
	fine := make(chan struct{})
	go func() {
		c.Wait()
		w.Close()
		close(fine)
		a.mu.Lock()
		mia := a.testa == c
		a.mu.Unlock()
		if mia { // chiusa da sola, non da noi
			a.caduta("l'AI si è fermata")
		}
	}()
	for i := 0; i < 720; i++ {
		select {
		case <-fine:
			return fmt.Errorf("l'AI si è chiusa mentre partiva (memoria insufficiente?)")
		case <-time.After(500 * time.Millisecond):
		}
		if r, e := cl.Get("http://" + portaAi + "/health"); e == nil {
			r.Body.Close()
			if r.StatusCode == 200 {
				b, _ := os.ReadFile(logf)
				if m := reScheda.FindSubmatch(b); m != nil {
					a.metti(func() { a.Scheda = strings.TrimSpace(string(m[1])) })
				}
				return nil
			}
		}
	}
	return fmt.Errorf("l'AI ci mette troppo a partire")
}

var veloce = &http.Client{Timeout: 3 * time.Minute}

func (a *Ai) rotte(m *http.ServeMux) {
	mia := func(f http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.Header.Get("Origin") != "http://"+porta {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			f(w, r)
		}
	}
	m.HandleFunc("/ai/stato", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(a.stato())
	})
	m.HandleFunc("/ai/avvia", mia(func(w http.ResponseWriter, r *http.Request) { go a.avvia(r.URL.Query().Get("solo") != "voce") }))
	m.HandleFunc("/ai/chat", mia(func(w http.ResponseWriter, r *http.Request) {
		q, _ := http.NewRequestWithContext(r.Context(), "POST", "http://"+portaAi+"/v1/chat/completions", io.LimitReader(r.Body, 1<<20))
		q.Header.Set("Content-Type", "application/json")
		q.Header.Set("Authorization", "Bearer "+a.chiave)
		s, e := veloce.Do(q)
		if e != nil {
			http.Error(w, e.Error(), http.StatusBadGateway)
			return
		}
		defer s.Body.Close()
		w.WriteHeader(s.StatusCode)
		io.Copy(w, s.Body)
	}))
	m.HandleFunc("/ai/voce", mia(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 2000))
		t := strings.Join(strings.Fields(string(b)), " ")
		a.voceMu.Lock()
		defer a.voceMu.Unlock()
		if a.in == nil || t == "" {
			http.Error(w, "voce spenta", http.StatusServiceUnavailable)
			return
		}
		io.WriteString(a.in, t+"\n")
		p, e := blocco(a.out)
		if e != nil {
			http.Error(w, e.Error(), http.StatusBadGateway)
			return
		}
		w.Write(p)
	}))
}
