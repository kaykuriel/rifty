package main

import (
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Desenho das janelinhas do próprio Rifty (pedido de acesso, aviso, recado). É o
// mesmo no Windows, no Wayland e no X11: cada sistema só recebe a imagem pronta.

//go:embed dados/geist-400.ttf
var geist400 []byte

//go:embed dados/geist-500.ttf
var geist500 []byte

//go:embed dados/geist-600.ttf
var geist600 []byte

var (
	corFundo   = color.RGBA{0x0A, 0x0A, 0x0A, 0xFF}
	corAlto    = color.RGBA{0x1C, 0x1E, 0x20, 0xFF}
	corLinha   = color.RGBA{0x26, 0x28, 0x29, 0xFF}
	corBorda   = color.RGBA{0x3A, 0x3E, 0x41, 0xFF}
	corGelo    = color.RGBA{0xE6, 0xEB, 0xEE, 0xFF}
	corGeloSob = color.RGBA{0xCF, 0xD3, 0xD6, 0xFF} // gelo apertado/sob o mouse
	corNevoa   = color.RGBA{0xA9, 0xB4, 0xBC, 0xFF}
	corAzul    = color.RGBA{0x9C, 0xC3, 0xD9, 0xFF}
	corEscuro  = color.RGBA{0x00, 0x00, 0x00, 0xFF}
)

// ---------- letras ----------

type corpo struct {
	peso int
	px   float64
}

var (
	letraMu sync.Mutex
	fontes  = map[int]*opentype.Font{}
	faces   = map[corpo]font.Face{}
)

// face devolve a letra pronta. Quem chama segura letraMu.
func face(peso int, px float64) font.Face {
	k := corpo{peso, math.Round(px*4) / 4}
	if f := faces[k]; f != nil {
		return f
	}
	t := fontes[peso]
	if t == nil {
		b := map[int][]byte{400: geist400, 500: geist500, 600: geist600}[peso]
		var err error
		if t, err = opentype.Parse(b); err != nil {
			panic(err) // vem dentro do programa: não falha em uso
		}
		fontes[peso] = t
	}
	f, err := opentype.NewFace(t, &opentype.FaceOptions{Size: k.px, DPI: 72})
	if err != nil {
		panic(err)
	}
	if len(faces) > 40 { // trocou muito de escala
		faces = map[corpo]font.Face{}
	}
	faces[k] = f
	return f
}

// legivel tira o que a letra não sabe desenhar, como emojis.
func legivel(s string) string {
	letraMu.Lock()
	defer letraMu.Unlock()
	face(400, 14)
	t := fontes[400]
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if i, err := t.GlyphIndex(nil, r); err != nil || i == 0 {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// ---------- folha ----------

// folha recebe medidas em pontos; esc é quantos pixels vale cada ponto.
type folha struct {
	img *image.RGBA
	esc float64
}

func novaFolha(w, h, esc float64) *folha {
	return &folha{image.NewRGBA(image.Rect(0, 0, int(math.Ceil(w*esc)), int(math.Ceil(h*esc)))), esc}
}

type tracado struct {
	r *vector.Rasterizer
	k float64
}

func (f *folha) forma(c color.RGBA, desenhar func(t *tracado)) {
	b := f.img.Bounds()
	t := &tracado{vector.NewRasterizer(b.Dx(), b.Dy()), f.esc}
	desenhar(t)
	t.r.DrawOp = draw.Over
	t.r.Draw(f.img, b, image.NewUniform(c), image.Point{})
}

func (t *tracado) ir(x, y float64)    { t.r.MoveTo(float32(x*t.k), float32(y*t.k)) }
func (t *tracado) linha(x, y float64) { t.r.LineTo(float32(x*t.k), float32(y*t.k)) }
func (t *tracado) fechar()            { t.r.ClosePath() }

// arco segue um pedaço de círculo; ângulos em voltas, 0 é a direita, crescendo para baixo.
func (t *tracado) arco(cx, cy, r, de, ate float64) {
	n := max(4, int(math.Ceil(math.Abs(ate-de)*48)))
	for i := 0; i <= n; i++ {
		a := (de + (ate-de)*float64(i)/float64(n)) * 2 * math.Pi
		t.linha(cx+r*math.Cos(a), cy+r*math.Sin(a))
	}
}

// caixa traça um retângulo de cantos redondos; ao contrário, serve para recortar.
func (t *tracado) caixa(x, y, w, h, r float64, contrario bool) {
	r = min(r, w/2, h/2)
	cantos := [4][4]float64{{x + w - r, y + r, -.25, 0}, {x + w - r, y + h - r, 0, .25}, {x + r, y + h - r, .25, .5}, {x + r, y + r, .5, .75}}
	t.ir(x+r, y)
	if !contrario {
		for _, c := range cantos {
			t.arco(c[0], c[1], r, c[2], c[3])
		}
	} else {
		for i := 3; i >= 0; i-- {
			c := cantos[i]
			t.arco(c[0], c[1], r, c[3], c[2])
		}
	}
	t.fechar()
}

func (f *folha) caixa(x, y, w, h, r float64, c color.RGBA) {
	f.forma(c, func(t *tracado) { t.caixa(x, y, w, h, r, false) })
}

// contorno é a borda por dentro da caixa, com a espessura dada.
func (f *folha) contorno(x, y, w, h, r, esp float64, c color.RGBA) {
	f.forma(c, func(t *tracado) {
		t.caixa(x, y, w, h, r, false)
		t.caixa(x+esp, y+esp, w-2*esp, h-2*esp, r-esp, true)
	})
}

func (f *folha) bola(cx, cy, r float64, c color.RGBA) { f.caixa(cx-r, cy-r, 2*r, 2*r, r, c) }

// risco liga os pontos com ponta redonda.
func (f *folha) risco(esp float64, c color.RGBA, p ...[2]float64) {
	f.forma(c, func(t *tracado) {
		for i := 0; i+1 < len(p); i++ {
			a, b := p[i], p[i+1]
			g := math.Atan2(b[1]-a[1], b[0]-a[0]) / (2 * math.Pi)
			r := esp / 2
			t.ir(a[0]+r*math.Cos((g+.25)*2*math.Pi), a[1]+r*math.Sin((g+.25)*2*math.Pi))
			t.arco(a[0], a[1], r, g+.25, g+.75)
			t.arco(b[0], b[1], r, g-.25, g+.25)
			t.fechar()
		}
	})
}

// sombra espalha um escuro suave em volta de uma caixa.
func (f *folha) sombra(x, y, w, h, r, alcance float64, forca float64) {
	b := f.img.Bounds()
	for py := b.Min.Y; py < b.Max.Y; py++ {
		for px := b.Min.X; px < b.Max.X; px++ {
			// distância até a caixa arredondada
			dx := math.Abs((float64(px)+.5)/f.esc-(x+w/2)) - (w/2 - r)
			dy := math.Abs((float64(py)+.5)/f.esc-(y+h/2)) - (h/2 - r)
			d := math.Hypot(max(dx, 0), max(dy, 0)) + min(max(dx, dy), 0) - r
			if d >= alcance {
				continue
			}
			q := 1 - max(d, 0)/alcance
			f.img.Pix[f.img.PixOffset(px, py)+3] = uint8(255 * forca * q * q * q)
		}
	}
}

// texto escreve a partir de x, com a linha de base em y, e devolve a largura.
// Com f nil, só mede.
func (f *folha) texto(x, y float64, s string, peso int, tam, folga float64, c color.RGBA) float64 {
	esc := 1.0
	if f != nil {
		esc = f.esc
	}
	letraMu.Lock()
	defer letraMu.Unlock()
	fc := face(peso, tam*esc)
	ponto := fixed.Point26_6{X: fixed.Int26_6(x * esc * 64), Y: fixed.Int26_6(math.Round(y*esc) * 64)}
	ini, antes := ponto.X, rune(-1)
	for _, r := range s {
		if antes >= 0 {
			ponto.X += fc.Kern(antes, r) + fixed.Int26_6(folga*tam*esc*64)
		}
		if f != nil {
			dr, m, mp, av, ok := fc.Glyph(ponto, r)
			if ok {
				draw.DrawMask(f.img, dr, image.NewUniform(c), image.Point{}, m, mp, draw.Over)
				ponto.X += av
			}
		} else if av, ok := fc.GlyphAdvance(r); ok {
			ponto.X += av
		}
		antes = r
	}
	return float64(ponto.X-ini) / 64 / esc
}

func largura(s string, peso int, tam, folga float64) float64 {
	return (*folha)(nil).texto(0, 0, s, peso, tam, folga, corGelo)
}

// caber corta com reticências o que passar da largura.
func caber(s string, peso int, tam, folga, w float64) string {
	if largura(s, peso, tam, folga) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && largura(string(r)+"…", peso, tam, folga) > w {
		r = r[:len(r)-1]
	}
	return strings.TrimRight(string(r), " ") + "…"
}

// quebrar divide em linhas; a última ganha reticências se não couber tudo.
func quebrar(s string, peso int, tam, w float64, linhas int) []string {
	var r []string
	atual := ""
	ps := strings.Fields(s)
	for i := 0; i < len(ps); i++ {
		p := ps[i]
		tenta := strings.TrimSpace(atual + " " + p)
		if largura(tenta, peso, tam, 0) <= w {
			atual = tenta
			continue
		}
		if len(r) == linhas-1 {
			atual = caber(strings.TrimSpace(atual+" "+strings.Join(ps[i:], " ")), peso, tam, 0, w)
			break
		}
		if atual == "" { // uma palavra maior que a linha, como um endereço
			q := []rune(p)
			n := 1
			for n < len(q) && largura(string(q[:n+1]), peso, tam, 0) <= w {
				n++
			}
			for k := n; k > n/2; k-- { // de preferência, corta depois de um hífen ou barra
				if strings.ContainsRune("-_/.", q[k-1]) {
					n = k
					break
				}
			}
			r = append(r, string(q[:n]))
			if n < len(q) {
				ps[i] = string(q[n:])
				i--
			}
			continue
		}
		r = append(r, atual)
		atual = ""
		i--
	}
	if atual != "" {
		r = append(r, atual)
	}
	return r
}

// ---------- figuras ----------

func (f *folha) marca(x, y, alt float64) {
	k := alt / 36 // o desenho original vai de 9,6 a 38,42
	p := func(a, b float64) (float64, float64) { return x + (a-9)*k, y + (b-6)*k }
	poli := func(c color.RGBA, pts ...[2]float64) {
		f.forma(c, func(t *tracado) {
			for i, q := range pts {
				if a, b := p(q[0], q[1]); i == 0 {
					t.ir(a, b)
				} else {
					t.linha(a, b)
				}
			}
			t.fechar()
		})
	}
	poli(corGelo, [2]float64{9, 6}, [2]float64{17, 6}, [2]float64{17, 42}, [2]float64{9, 42})
	f.forma(corGelo, func(t *tracado) {
		t.ir(p(20, 6))
		cx, cy := p(28.5, 17.5)
		t.arco(cx, cy, 11.5*k, -.25, .25)
		t.linha(p(20, 29))
		t.linha(p(20, 21))
		t.arco(cx, cy, 3.5*k, .25, -.25)
		t.linha(p(20, 14))
		t.fechar()
	})
	poli(corAzul, [2]float64{20, 32}, [2]float64{29.8, 32}, [2]float64{38.5, 42}, [2]float64{28.7, 42})
}

func (f *folha) figBalao(x, y float64, c color.RGBA) { f.figBalaoEsc(x, y, 1, c) } // 16x16

// figBalaoEsc desenha o balão de chat com escala s (s=1 é 16x16).
func (f *folha) figBalaoEsc(x, y, s float64, c color.RGBA) {
	var p [][2]float64
	canto := func(cx, cy, de float64) {
		for i := 0; i <= 6; i++ {
			a := (de + .25*float64(i)/6) * 2 * math.Pi
			p = append(p, [2]float64{x + (cx+2.6*math.Cos(a))*s, y + (cy+2.6*math.Sin(a))*s})
		}
	}
	canto(11, 5, -.25)
	canto(11, 8.6, 0)
	p = append(p, [2]float64{x + 7.6*s, y + 11.2*s}, [2]float64{x + 4.4*s, y + 13.8*s}, [2]float64{x + 4.4*s, y + 11.15*s})
	canto(5, 8.6, .3)
	canto(5, 5, .5)
	p = append(p, [2]float64{x + 11*s, y + 2.4*s})
	f.risco(1.4*s, c, p...)
}

func (f *folha) figFechar(x, y float64, c color.RGBA) {
	f.risco(1.4, c, [2]float64{x + 4, y + 4}, [2]float64{x + 12, y + 12})
	f.risco(1.4, c, [2]float64{x + 12, y + 4}, [2]float64{x + 4, y + 12})
}
