package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestControlla(t *testing.T) {
	pag := []byte("<!doctype html><!--v:202701010000--><html></html>")
	giusta := fmt.Sprintf("202701010000 %x\n", sha256.Sum256(pag))
	ver := giusta
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/versione.txt":
			fmt.Fprint(w, ver)
		case "/Spillo-Live.html":
			w.Write(pag)
		default:
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	f := t.TempDir() + "/p.html"
	c := func(ora string) (bool, error) {
		os.Remove(f)
		e := controlla(s.URL+"/", ora, f)
		return leggi(f) != nil, e
	}
	if ok, e := c("202612300000"); !ok || e != nil {
		t.Fatal("non aggiorna", e)
	}
	if ok, _ := c("202701010000"); ok {
		t.Fatal("riscarica la stessa")
	}
	ver = "202701010000 abcd"
	if ok, e := c("202612300000"); ok || e == nil {
		t.Fatal("accetta un file rovinato")
	}
	ver = "<html>errore"
	if ok, _ := c("202612300000"); ok {
		t.Fatal("accetta spazzatura")
	}
	if indirizzo([]byte(`<meta name="aggiornamenti" content="https://evil.com/">`)) != "" {
		t.Fatal("indirizzo estraneo")
	}
	if indirizzo([]byte(`<meta name="aggiornamenti" content="https://raw.githubusercontent.com/a/b/main/">`)) == "" {
		t.Fatal("indirizzo giusto rifiutato")
	}
}
