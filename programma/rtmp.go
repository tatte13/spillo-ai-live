package main

// Invio della diretta a YouTube con una linea sola sempre aperta (RTMPS), senza tagliare il video a pezzi: arriva prima a chi guarda.
// Il video lo codifica la pagina; qui lo si inoltra e basta. La chiave dello stream passa solo da questo PC a YouTube e non viene scritta da nessuna parte.

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type linea struct {
	c     net.Conn
	r     *bufio.Reader
	w     *bufio.Writer
	wmu   sync.Mutex
	in    int // misura dei pezzetti in arrivo
	vecc  map[int]*messaggio
	sid   uint32
	letti uint32
	conf  uint32
	ack   uint32
}

type messaggio struct {
	ts, dts uint32
	tipo    byte
	sid     uint32
	lung    int
	est     bool
	dati    []byte
}

// ---- AMF0, il minimo che serve
func amf(v ...any) []byte {
	b := &bytes.Buffer{}
	var s func(any)
	str := func(x string) { binary.Write(b, binary.BigEndian, uint16(len(x))); b.WriteString(x) }
	s = func(x any) {
		switch x := x.(type) {
		case string:
			b.WriteByte(2)
			str(x)
		case float64:
			b.WriteByte(0)
			binary.Write(b, binary.BigEndian, math.Float64bits(x))
		case nil:
			b.WriteByte(5)
		case [][2]any:
			b.WriteByte(3)
			for _, k := range x {
				str(k[0].(string))
				s(k[1])
			}
			b.Write([]byte{0, 0, 9})
		}
	}
	for _, x := range v {
		s(x)
	}
	return b.Bytes()
}

// legge i valori semplici; degli oggetti tiene i campi di testo
func leggiAmf(b []byte) (o []any) {
	r := bytes.NewReader(b)
	str := func() string {
		var n uint16
		binary.Read(r, binary.BigEndian, &n)
		x := make([]byte, n)
		io.ReadFull(r, x)
		return string(x)
	}
	var val func(int) (any, bool)
	val = func(liv int) (any, bool) {
		t, e := r.ReadByte()
		if e != nil || liv > 8 {
			return nil, false
		}
		switch t {
		case 0:
			var n uint64
			binary.Read(r, binary.BigEndian, &n)
			return math.Float64frombits(n), true
		case 1:
			x, _ := r.ReadByte()
			return x != 0, true
		case 2:
			return str(), true
		case 3, 8:
			if t == 8 {
				r.Seek(4, io.SeekCurrent)
			}
			m := map[string]any{}
			for r.Len() > 0 {
				k := str()
				if k == "" {
					r.ReadByte()
					break
				}
				v, ok := val(liv + 1)
				if !ok {
					break
				}
				m[k] = v
			}
			return m, true
		case 5, 6:
			return nil, true
		}
		return nil, false
	}
	for r.Len() > 0 {
		v, ok := val(0)
		if !ok {
			break
		}
		o = append(o, v)
	}
	return
}

const pezzetto = 60000

func (l *linea) manda(csid byte, tipo byte, ts, sid uint32, dati []byte) error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	l.c.SetWriteDeadline(time.Now().Add(8 * time.Second))
	h := []byte{csid, 0, 0, 0, byte(len(dati) >> 16), byte(len(dati) >> 8), byte(len(dati)), tipo, 0, 0, 0, 0}
	t := min(ts, 0xFFFFFF)
	h[1], h[2], h[3] = byte(t>>16), byte(t>>8), byte(t)
	binary.LittleEndian.PutUint32(h[8:], sid)
	est := []byte{}
	if t == 0xFFFFFF {
		est = binary.BigEndian.AppendUint32(nil, ts)
	}
	l.w.Write(h)
	l.w.Write(est)
	n := pezzetto
	if tipo == 1 {
		n = 128
	}
	for i := 0; ; i += n {
		if i > 0 {
			l.w.WriteByte(0xC0 | csid)
			l.w.Write(est)
		}
		if i+n >= len(dati) {
			l.w.Write(dati[i:])
			break
		}
		l.w.Write(dati[i : i+n])
	}
	return l.w.Flush()
}

func (l *linea) byte1() (byte, error) { b, e := l.r.ReadByte(); l.letti++; return b, e }

func (l *linea) leggi(n int) ([]byte, error) {
	b := make([]byte, n)
	_, e := io.ReadFull(l.r, b)
	l.letti += uint32(n)
	return b, e
}

// ricevi restituisce il prossimo messaggio intero, rispondendo da solo a quelli di servizio
func (l *linea) ricevi() (*messaggio, error) {
	for {
		b0, e := l.byte1()
		if e != nil {
			return nil, e
		}
		f, cs := b0>>6, int(b0&63)
		if cs < 2 {
			x, e := l.leggi(cs + 1)
			if e != nil {
				return nil, e
			}
			if cs == 0 {
				cs = 64 + int(x[0])
			} else {
				cs = 64 + int(x[0]) + int(x[1])*256
			}
		}
		m := l.vecc[cs]
		if m == nil {
			m = &messaggio{}
			l.vecc[cs] = m
		}
		h, e := l.leggi([]int{11, 7, 3, 0}[f])
		if e != nil {
			return nil, e
		}
		if f < 3 {
			t := uint32(h[0])<<16 | uint32(h[1])<<8 | uint32(h[2])
			m.est = t == 0xFFFFFF
			if f < 2 {
				m.lung, m.tipo = int(h[3])<<16|int(h[4])<<8|int(h[5]), h[6]
			}
			if f == 0 {
				m.sid = binary.LittleEndian.Uint32(h[7:])
			}
			m.dts = t
			m.dati = m.dati[:0]
		}
		if m.est {
			if _, e = l.leggi(4); e != nil {
				return nil, e
			}
		}
		if m.lung > 1<<20 {
			return nil, fmt.Errorf("risposta strana da YouTube")
		}
		p, e := l.leggi(min(l.in, m.lung-len(m.dati)))
		if e != nil {
			return nil, e
		}
		m.dati = append(m.dati, p...)
		if l.conf > 0 && l.letti-l.ack >= l.conf/2 {
			l.ack = l.letti
			l.manda(2, 3, 0, 0, binary.BigEndian.AppendUint32(nil, l.letti))
		}
		if len(m.dati) < m.lung {
			continue
		}
		d := m.dati
		m.dati = nil
		u := uint32(0)
		if len(d) >= 4 {
			u = binary.BigEndian.Uint32(d)
		}
		switch m.tipo {
		case 1:
			l.in = int(max(1, min(u, 1<<24)))
		case 5:
			l.conf = u
		case 6:
			l.manda(2, 5, 0, 0, d[:min(4, len(d))])
		case 4:
			if len(d) >= 6 && d[1] == 6 { // ping: si risponde
				l.manda(2, 4, 0, 0, append([]byte{0, 7}, d[2:6]...))
			}
		default:
			return &messaggio{tipo: m.tipo, sid: m.sid, dati: d}, nil
		}
	}
}

// aspetta la risposta giusta: _result con quel numero, oppure lo stato di pubblicazione
func (l *linea) attendi(numero float64) ([]any, error) {
	for {
		m, e := l.ricevi()
		if e != nil {
			return nil, fmt.Errorf("YouTube ha chiuso la linea: %v", e)
		}
		if m.tipo != 20 {
			continue
		}
		o := leggiAmf(m.dati)
		if len(o) < 2 {
			continue
		}
		if o[0] == "_error" && o[1] == numero {
			return nil, fmt.Errorf("YouTube ha rifiutato la linea")
		}
		if numero > 0 && o[0] == "_result" && o[1] == numero {
			return o, nil
		}
		if o[0] == "onStatus" && len(o) > 3 {
			i, _ := o[3].(map[string]any)
			if c, _ := i["code"].(string); c == "NetStream.Publish.Start" && numero == 0 {
				return o, nil
			} else if i["level"] == "error" {
				return nil, fmt.Errorf("YouTube: %s", c)
			}
		}
	}
}

func apriLinea(ind, chiave string) (*linea, error) {
	u, e := url.Parse(ind)
	if e != nil || chiave == "" {
		return nil, fmt.Errorf("indirizzo non valido")
	}
	locale := provaLocale("http://" + u.Host)
	if !locale && (u.Scheme != "rtmps" || !strings.HasSuffix(u.Hostname(), ".youtube.com")) {
		return nil, fmt.Errorf("indirizzo non di YouTube")
	}
	host := u.Host
	if u.Port() == "" {
		host += ":443"
	}
	d := &net.Dialer{Timeout: 8 * time.Second}
	var c net.Conn
	if locale {
		c, e = d.Dial("tcp", host)
	} else {
		c, e = tls.DialWithDialer(d, "tcp", host, nil)
	}
	if e != nil {
		return nil, fmt.Errorf("non riesco ad aprire la linea: %v", e)
	}
	if e = c.SetDeadline(time.Now().Add(15 * time.Second)); e != nil {
		return nil, e
	}
	l := &linea{c: c, r: bufio.NewReader(c), w: bufio.NewWriterSize(c, 1<<16), in: 128, vecc: map[int]*messaggio{}}
	if e = l.saluta(u, chiave); e != nil {
		c.Close()
		return nil, e
	}
	c.SetDeadline(time.Time{})
	return l, nil
}

func (l *linea) saluta(u *url.URL, chiave string) error {
	c1 := make([]byte, 1537)
	rand.Read(c1[9:])
	c1[0] = 3
	if _, e := l.c.Write(c1); e != nil {
		return e
	}
	s := make([]byte, 1537)
	if _, e := io.ReadFull(l.r, s); e != nil {
		return e
	}
	if _, e := l.c.Write(s[1:]); e != nil {
		return e
	}
	if _, e := io.ReadFull(l.r, s[:1536]); e != nil {
		return e
	}
	app := strings.Trim(u.Path, "/")
	l.manda(2, 1, 0, 0, binary.BigEndian.AppendUint32(nil, pezzetto))
	l.manda(3, 20, 0, 0, amf("connect", 1.0, [][2]any{{"app", app}, {"type", "nonprivate"}, {"flashVer", "FMLE/3.0 (compatible; Spillo AI Live)"}, {"tcUrl", u.Scheme + "://" + u.Host + "/" + app}}))
	if _, e := l.attendi(1); e != nil {
		return e
	}
	l.manda(3, 20, 0, 0, amf("releaseStream", 2.0, nil, chiave))
	l.manda(3, 20, 0, 0, amf("FCPublish", 3.0, nil, chiave))
	l.manda(3, 20, 0, 0, amf("createStream", 4.0, nil))
	o, e := l.attendi(4)
	if e != nil {
		return e
	}
	n, _ := o[len(o)-1].(float64)
	l.sid = uint32(n)
	l.manda(4, 20, 0, l.sid, amf("publish", 5.0, nil, chiave, "live"))
	if _, e = l.attendi(0); e != nil {
		return e
	}
	return l.manda(4, 18, 0, l.sid, amf("@setDataFrame", "onMetaData", [][2]any{{"width", 720.0}, {"height", 1280.0}, {"framerate", 30.0}, {"videocodecid", 7.0}, {"videodatarate", 3500.0}, {"audiocodecid", 10.0}, {"audiodatarate", 128.0}, {"audiosamplerate", 48000.0}, {"stereo", 2.0}, {"encoder", "Spillo AI Live"}}))
}

// fotogramma inoltra un pacchetto della pagina. tipo: 0 intestazione video, 1 intestazione audio, 2 video, 3 video chiave, 4 audio
func (l *linea) fotogramma(tipo byte, ts uint32, d []byte) error {
	switch tipo {
	case 0:
		return l.manda(6, 9, ts, l.sid, append([]byte{0x17, 0, 0, 0, 0}, d...))
	case 1:
		return l.manda(5, 8, ts, l.sid, append([]byte{0xAF, 0}, d...))
	case 2:
		return l.manda(6, 9, ts, l.sid, append([]byte{0x27, 1, 0, 0, 0}, d...))
	case 3:
		return l.manda(6, 9, ts, l.sid, append([]byte{0x17, 1, 0, 0, 0}, d...))
	case 4:
		return l.manda(5, 8, ts, l.sid, append([]byte{0xAF, 1}, d...))
	}
	return fmt.Errorf("pacchetto sconosciuto")
}

type Diretta struct {
	mu  sync.Mutex
	l   *linea
	err string
}

func (d *Diretta) chiudi(l *linea, perche string) {
	d.mu.Lock()
	if l != nil && d.l == l {
		d.l, d.err = nil, perche
	}
	d.mu.Unlock()
	if l != nil {
		l.c.Close()
	}
}

func (d *Diretta) rotte(m *http.ServeMux) {
	mia := func(f func(*http.Request) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.Header.Get("Origin") != "http://"+porta {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			if e := f(r); e != nil {
				http.Error(w, e.Error(), http.StatusBadGateway)
			}
		}
	}
	m.HandleFunc("/diretta/c-e", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "si") })
	m.HandleFunc("/diretta/apri", mia(func(r *http.Request) error {
		var q struct{ Url, Chiave string }
		if e := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&q); e != nil {
			return e
		}
		d.mu.Lock()
		v := d.l
		d.mu.Unlock()
		d.chiudi(v, "")
		l, e := apriLinea(q.Url, q.Chiave)
		if e != nil {
			return e
		}
		d.mu.Lock()
		d.l, d.err = l, ""
		d.mu.Unlock()
		go func() { // ascolta YouTube finché la linea è aperta
			_, e := l.attendi(-1)
			d.chiudi(l, e.Error())
		}()
		return nil
	}))
	m.HandleFunc("/diretta/pezzi", mia(func(r *http.Request) error {
		b, e := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		if e != nil {
			return e
		}
		d.mu.Lock()
		l, perche := d.l, d.err
		d.mu.Unlock()
		if l == nil {
			return fmt.Errorf("linea chiusa. %s", perche)
		}
		for len(b) >= 9 {
			n := int(binary.LittleEndian.Uint32(b[5:]))
			if n < 0 || n > len(b)-9 {
				return fmt.Errorf("pacchetto rotto")
			}
			if e := l.fotogramma(b[0], binary.LittleEndian.Uint32(b[1:]), b[9:9+n]); e != nil {
				d.chiudi(l, e.Error())
				return fmt.Errorf("invio interrotto: %v", e)
			}
			b = b[9+n:]
		}
		return nil
	}))
	m.HandleFunc("/diretta/chiudi", mia(func(r *http.Request) error {
		d.mu.Lock()
		l := d.l
		d.mu.Unlock()
		if l != nil {
			l.manda(3, 20, 0, 0, amf("FCUnpublish", 6.0, nil, ""))
			l.manda(3, 20, 0, 0, amf("deleteStream", 7.0, nil, float64(l.sid)))
			time.Sleep(200 * time.Millisecond)
			d.chiudi(l, "")
		}
		return nil
	}))
}
