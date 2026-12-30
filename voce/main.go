// voce: legge una riga di testo per volta e restituisce la voce di Spillo grezza (Kokoro im_nicola). Uso: voce <cartella modello> <thread>
// Uscita: 4 byte lunghezza + campioni int16 a 24 kHz. L'altezza e il timbro della "Prova 1" li mette la pagina.
package main

import (
	"bufio"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strconv"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

func main() {
	d := func(f string) string { return filepath.Join(os.Args[1], f) }
	n, _ := strconv.Atoi(os.Args[2])
	c := sherpa.OfflineTtsConfig{MaxNumSentences: 1}
	c.Model.Kokoro.Model, c.Model.Kokoro.Voices, c.Model.Kokoro.Tokens = d("model.int8.onnx"), d("voices.bin"), d("tokens.txt")
	c.Model.Kokoro.DataDir, c.Model.Kokoro.Lexicon, c.Model.Kokoro.Lang, c.Model.Kokoro.LengthScale = d("espeak-ng-data"), d("lexicon-us-en.txt"), "it", 1
	c.Model.NumThreads, c.Model.Provider = n, "cpu"
	t := sherpa.NewOfflineTts(&c)
	if t == nil {
		os.Exit(3)
	}
	w := bufio.NewWriter(os.Stdout)
	manda := func(b []byte) {
		binary.Write(w, binary.LittleEndian, uint32(len(b)))
		w.Write(b)
		w.Flush()
	}
	manda([]byte("ok"))
	r := bufio.NewReader(os.Stdin)
	for {
		s, err := r.ReadString('\n')
		if err != nil {
			return
		}
		a := t.Generate(s, 36, 1.05*1.12/1.45)
		b := make([]byte, 2*len(a.Samples))
		m := 0.01
		for _, x := range a.Samples {
			m = math.Max(m, math.Abs(float64(x)))
		}
		for i, x := range a.Samples {
			binary.LittleEndian.PutUint16(b[2*i:], uint16(int16(float64(x)/m*30000)))
		}
		manda(b)
	}
}
