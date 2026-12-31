package main

import (
	"os/exec"
	"testing"
	"time"
)

// contro un ffmpeg che ascolta: si apre, inoltra e non si blocca
func TestLinea(t *testing.T) {
	if _, e := exec.LookPath("ffmpeg"); e != nil {
		t.Skip("ffmpeg non c'è")
	}
	f := t.TempDir() + "/x.flv"
	c := exec.Command("ffmpeg", "-v", "verbose", "-y", "-listen", "1", "-i", "rtmp://127.0.0.1:19351/live2/K", "-c", "copy", f)
	w := &scrivo{t}
	c.Stderr = w
	c.Start()
	defer c.Process.Kill()
	time.Sleep(time.Second)
	l, e := apriLinea("rtmp://127.0.0.1:19351/live2", "K")
	if e != nil {
		t.Fatal(e)
	}
	t0 := time.Now()
	l.fotogramma(1, 0, []byte{0x11, 0x90})
	for i := range 300 {
		if e = l.fotogramma(4, uint32(i*21), make([]byte, 30000)); e != nil {
			t.Fatal(e)
		}
	}
	if d := time.Since(t0); d > 2*time.Second {
		t.Fatal("lenta", d)
	}
}

type scrivo struct{ t *testing.T }

func (s *scrivo) Write(b []byte) (int, error) { s.t.Log(string(b)); return len(b), nil }
