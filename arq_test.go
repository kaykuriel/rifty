package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCaminhoSeguro(t *testing.T) {
	for _, c := range []string{"", "/etc/passwd", "../x", "a/../../x", "a//b", "./a", "a/./b", "a\x00/../b/..", "..", "a/.."} {
		if r, err := caminhoSeguroEm(c, true); err == nil {
			t.Errorf("%q passou como %q", c, r)
		}
	}
	for c, q := range map[string]string{"a/b.txt": "a/b.txt", `..\..\x`: ".._.._x", "C:/x": "C_/x", "con.txt": "_con.txt", "relatório 2026.pdf": "relatório 2026.pdf",
		"a. ": "a", "x\ny": "x_y", "COM1": "_COM1", "aux .txt": "_aux .txt"} {
		if r, err := caminhoSeguroEm(c, true); err != nil || r != q {
			t.Errorf("%q -> %q, %v (queria %q)", c, r, err, q)
		}
	}
	if r, _ := caminhoSeguroEm(`a:b|c`, false); runtime.GOOS == "linux" && r != `a:b|c` {
		t.Errorf("Linux mudou nome válido: %q", r)
	}
}

func TestURIs(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "coração & 100% #1.txt")
	gravarTeste(t, p)
	if l := deURIs(paraURIs([]string{p})); len(l) != 1 || l[0] != p {
		t.Errorf("%q", l)
	}
}

func gravarTeste(t *testing.T, p string) {
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMaisNova(t *testing.T) {
	for _, c := range []struct {
		a, b string
		q    bool
	}{{"0.7.2", "0.7", true}, {"0.7", "0.7.2", false}, {"0.7.2", "0.7.2", false}, {"0.10", "0.9.9", true}, {"1.0", "0.9", true}, {"0.7.0", "0.7", false}} {
		if maisNova(c.a, c.b) != c.q {
			t.Errorf("maisNova(%s, %s) devia ser %v", c.a, c.b, c.q)
		}
	}
}

// A imagem remontada do outro lado tem que ser igual à original: idêntica onde
// há poucas cores, parecida onde é foto, e sem pedaço faltando ou sobrando.
func TestCodificador(t *testing.T) {
	const w, h = 1000, 700 // de propósito não é múltiplo do bloco
	for _, bgr := range []bool{false, true} {
		q := &Quadro{W: w, H: h, Passo: w*4 + 64, BGR: bgr, Pix: make([]byte, (w*4+64)*h)}
		por := func(x, y int, r, g, b byte) {
			p := q.linha(y)[x*4:]
			if p[0], p[1], p[2] = r, g, b; bgr {
				p[0], p[2] = b, r
			}
			p[3] = byte(x) // lixo no quarto byte não pode aparecer
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if x > 600 && y > 300 { // "foto"
					por(x, y, byte(x/3), byte(y/3), byte((x+y)/8))
				} else if x < 300 { // muitas cores no total, poucas por bloco
					por(x, y, byte(x/20*7), byte(y/20*5), byte((x/20+y/20)*3))
				} else {
					por(x, y, 20, byte(x%7/6*200), 40)
				}
			}
		}
		tela := image.NewRGBA(image.Rect(0, 0, w, h))
		pintar := func(b []byte) {
			n := int(binary.BigEndian.Uint16(b[4:]))
			b = b[6:]
			for ; n > 0; n-- {
				x, y, l := int(binary.BigEndian.Uint16(b)), int(binary.BigEndian.Uint16(b[2:])), int(binary.BigEndian.Uint32(b[8:]))
				m, _, err := image.Decode(bytes.NewReader(b[12 : 12+l]))
				if err != nil || m.Bounds().Dx() != int(binary.BigEndian.Uint16(b[4:])) || m.Bounds().Dy() != int(binary.BigEndian.Uint16(b[6:])) {
					t.Fatal("pedaço inválido", err)
				}
				draw.Draw(tela, image.Rect(x, y, x+m.Bounds().Dx(), y+m.Bounds().Dy()), m, image.Point{}, draw.Src)
				b = b[12+l:]
			}
			if len(b) != 0 {
				t.Fatal("sobrou dado")
			}
		}
		conferir := func(quando string) {
			t.Helper()
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					o, m := q.recorte(retangulo{x, y, 1, 1}).Pix, tela.Pix[tela.PixOffset(x, y):]
					tol := 0
					if x >= 704 && y >= 384 && (x < 976 || y < 676) { // bloco só de foto
						tol = 24
					} else if x >= 576 && y >= 256 { // divisa: o JPEG borra o contraste
						tol = 140
					}
					for k := 0; k < 3; k++ {
						if d := int(o[k]) - int(m[k]); d > tol || -d > tol {
							t.Fatalf("%s bgr=%v: ponto %d,%d devia ser %v e é %v", quando, bgr, x, y, o[:3], m[:3])
						}
					}
				}
			}
		}
		var c codificador
		pintar(c.quadro(q, 60, 92, true))
		conferir("início")
		// Exercita a janela anterior ao acabamento independentemente da velocidade da máquina.
		c.mudou = time.Now().Add(time.Hour)
		if b := c.quadro(q, 60, 92, true); b != nil {
			t.Fatal("nada mudou e mandou", len(b))
		}
		por(150, 100, 255, 1, 2)
		por(999, 699, 1, 2, 3)
		b := c.quadro(q, 60, 92, true)
		if len(b) > 20000 {
			t.Fatal("mudança pequena mandou", len(b))
		}
		pintar(b)
		conferir("depois de mudar")
		c.mudou = time.Now().Add(-acabamento)
		if b = c.quadro(q, 60, 92, true); b == nil {
			t.Fatal("faltou o acabamento")
		}
		pintar(b)
		conferir("acabamento")
		if c.quadro(q, 60, 92, true) != nil {
			t.Fatal("acabamento repetido")
		}
		// a versão sem PNG continua valendo para quem ainda não atualizou
		c.reiniciar()
		b = c.quadro(q, 60, 92, false)
		if bytes.Contains(b, []byte("\x89PNG")) {
			t.Fatal("mandou PNG para quem não entende")
		}
	}
}

func TestRitmo(t *testing.T) {
	r := novoRitmo()
	a, b := r.proximo(), r.proximo()
	if !r.cheio() {
		t.Fatal("dois no caminho deviam encher")
	}
	r.confirmar(b)
	r.confirmar(a) // chegou fora de ordem: não pode desfazer
	if r.cheio() || r.acked != b {
		t.Fatal("confirmação velha voltou a conta")
	}
	r.confirmar(b + 50) // número que nunca saiu
	if r.acked != b {
		t.Fatal("aceitou confirmação inventada")
	}
	for i := 0; i < 20; i++ {
		r.medir(40 * time.Millisecond)
	}
	boa := r.qj
	for i := 0; i < 5; i++ {
		r.medir(900 * time.Millisecond)
	}
	if r.qj >= boa || r.janela != 2 {
		t.Fatal("rede engasgada e a qualidade não baixou")
	}
}

func TestMetade(t *testing.T) {
	q := &Quadro{W: 5, H: 4, Passo: 5*4 + 8, BGR: true, Pix: make([]byte, 28*4)}
	for i := range q.Pix {
		q.Pix[i] = byte(i * 37)
	}
	var d Quadro
	q.metade(&d)
	if d.W != 2 || d.H != 2 || !d.BGR {
		t.Fatal("tamanho ou ordem das cores errados", d.W, d.H, d.BGR)
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			for c := 0; c < 4; c++ {
				s := 2
				for _, p := range [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
					s += int(q.linha(2*y + p[1])[(2*x+p[0])*4+c])
				}
				if int(d.linha(y)[x*4+c]) != s/4 {
					t.Fatalf("ponto %d,%d cor %d: %d, devia ser %d", x, y, c, d.linha(y)[x*4+c], s/4)
				}
			}
		}
	}
}
