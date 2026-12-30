package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"runtime"
	"sync"
	"time"
)

// Quadro é uma captura. Pix pode ser a própria memória do sistema: vale só até a
// próxima captura. O quarto byte de cada ponto não quer dizer nada.
type Quadro struct {
	W, H  int
	Passo int  // bytes por linha
	BGR   bool // azul primeiro, o comum em telas; senão, vermelho primeiro
	Pix   []byte
	meu   []byte // memória própria, quando é preciso converter
}

type Monitor struct {
	Nome string `json:"nome"`
	W    int    `json:"w"`
	H    int    `json:"h"`
}

// Captura e Entrada são implementadas por sistema (Wayland, X11, Windows).
type Captura interface {
	Monitores() []Monitor
	Capturar(i int, q *Quadro) error
	Cursor() string // forma do ponteiro, com o nome do CSS; vazio se não der para saber
	Fechar()
}

type Entrada interface {
	Mover(monitor int, x, y uint16) // 0..65535 dentro do monitor
	MoverVirtual(x, y uint16)       // 0..65535 na área de trabalho inteira (todos os monitores)
	Botao(b int, baixo bool)        // 0 esq, 1 meio, 2 dir
	Roda(dx, dy int)                // passos
	Tecla(t tecla, baixo bool)
	Fechar()
}

// ajustar prepara memória própria para receber a imagem já em RGB.
func (q *Quadro) ajustar(w, h int) {
	if cap(q.meu) < w*h*4 {
		q.meu = make([]byte, w*h*4)
	}
	q.meu = q.meu[:w*h*4]
	q.W, q.H, q.Passo, q.BGR, q.Pix = w, h, w*4, false, q.meu
}

// usar aponta para a memória do sistema, sem copiar nada.
func (q *Quadro) usar(b []byte, w, h, passo int) {
	q.W, q.H, q.Passo, q.BGR, q.Pix = w, h, passo, true, b
}

func (q *Quadro) linha(y int) []byte { return q.Pix[y*q.Passo : y*q.Passo+q.W*4] }

// metade reduz para um quarto dos pontos, tirando a média de cada bloco de 2x2.
// Serve quando quem vê tem uma tela bem menor: fica mais leve e mais legível.
func (q *Quadro) metade(d *Quadro) {
	w, h := q.W/2, q.H/2
	d.ajustar(w, h)
	d.BGR = q.BGR
	const m, meio = 0x00ff00ff, 0x00020002
	faixas(h, func(a, b int) {
		for y := a; y < b; y++ {
			l1, l2, s := q.linha(2*y), q.linha(2*y+1), d.linha(y)
			for x := 0; x < w; x++ {
				o := x * 8
				p, r := binary.LittleEndian.Uint64(l1[o:]), binary.LittleEndian.Uint64(l2[o:])
				p1, p2, p3, p4 := uint32(p), uint32(p>>32), uint32(r), uint32(r>>32)
				par := (p1&m + p2&m + p3&m + p4&m + meio) >> 2 & m
				impar := (p1>>8&m + p2>>8&m + p3>>8&m + p4>>8&m + meio) >> 2 & m
				binary.LittleEndian.PutUint32(s[x*4:], par|impar<<8)
			}
		}
	})
}

// recorte copia um retângulo já em RGB opaco, para o codificador JPEG.
func (q *Quadro) recorte(r retangulo) *image.RGBA {
	m := &image.RGBA{Pix: make([]byte, r.w*r.h*4), Stride: r.w * 4, Rect: image.Rect(0, 0, r.w, r.h)}
	for y := 0; y < r.h; y++ {
		s, d := q.linha(r.y + y)[r.x*4:(r.x+r.w)*4], m.Pix[y*r.w*4:(y+1)*r.w*4]
		for i := 0; i+4 <= len(s) && i+4 <= len(d); i += 4 {
			v := binary.LittleEndian.Uint32(s[i:])
			if q.BGR {
				v = v>>16&0xff | v&0xff00 | v<<16&0xff0000
			}
			binary.LittleEndian.PutUint32(d[i:], v|0xff000000)
		}
	}
	return m
}

func faixas(n int, f func(a, b int)) {
	c := runtime.NumCPU()
	if c > 4 {
		c = 4
	}
	var wg sync.WaitGroup
	for i := 0; i < c; i++ {
		a, b := n*i/c, n*(i+1)/c
		wg.Add(1)
		go func() { defer wg.Done(); f(a, b) }()
	}
	wg.Wait()
}

const lado = 64 // bloco de comparação

type retangulo struct{ x, y, w, h int }

// codificador manda só o que mudou e, quando a tela para, reenvia
// as áreas borradas com qualidade alta.
type codificador struct {
	ant    Quadro
	borrao []bool // blocos enviados em qualidade baixa
	sujo   bool   // há blocos borrados
	mudou  time.Time
}

const acabamento = 150 * time.Millisecond // parado esse tempo, melhora a imagem

func (c *codificador) reiniciar() { c.ant.W = 0 }

// quadro devolve o que mandar, ou nil se nada mudou. Com semPerda, áreas de
// poucas cores (texto, janelas) vão em PNG: ficam perfeitas e costumam pesar menos.
func (c *codificador) quadro(q *Quadro, qualidade, final int, semPerda bool) []byte {
	cols, lins := (q.W+lado-1)/lado, (q.H+lado-1)/lado
	mudou := make([]bool, cols*lins)
	if a := &c.ant; a.W != q.W || a.H != q.H || a.BGR != q.BGR {
		a.ajustar(q.W, q.H)
		a.BGR = q.BGR
		c.borrao = make([]bool, cols*lins)
		for i := range mudou {
			mudou[i] = true
		}
		faixas(q.H, func(i, f int) {
			for y := i; y < f; y++ {
				copy(a.linha(y), q.linha(y))
			}
		})
	} else {
		// compara com o quadro anterior e atualiza só os pedaços diferentes
		faixas(lins, func(i, f int) {
			for l := i; l < f; l++ {
				for y := l * lado; y < min((l+1)*lado, q.H); y++ {
					n, v := q.linha(y), a.linha(y)
					if bytes.Equal(n, v) {
						continue
					}
					for k := 0; k < cols; k++ {
						i, f := k*lado*4, min((k+1)*lado, q.W)*4
						if !bytes.Equal(n[i:f], v[i:f]) {
							mudou[l*cols+k] = true
							copy(v[i:f], n[i:f])
						}
					}
				}
			}
		})
	}
	algum := false
	for _, m := range mudou {
		algum = algum || m
	}
	usar := qualidade
	if algum {
		c.mudou = time.Now()
	} else {
		if !c.sujo || time.Since(c.mudou) < acabamento {
			return nil
		}
		copy(mudou, c.borrao)
		usar = final
	}

	q = &c.ant // a memória do sistema pode mudar enquanto codifica; a cópia, não
	rs := agrupar(mudou, cols, lins, q.W, q.H)
	porRet := make([][]parte, len(rs))
	var wg sync.WaitGroup
	vagas := make(chan struct{}, runtime.NumCPU())
	for i, r := range rs {
		wg.Add(1)
		vagas <- struct{}{}
		go func(i int, r retangulo) {
			defer func() { <-vagas; wg.Done() }()
			if semPerda {
				porRet[i] = q.partir(r, usar, algum)
			} else {
				porRet[i] = []parte{q.emJPEG(r, usar)}
			}
		}(i, r)
	}
	wg.Wait()
	total, n := 6, 0
	c.sujo = false
	for _, ps := range porRet {
		for _, p := range ps {
			total += 12 + len(p.b)
			n++
			// o que ficou borrado ganha acabamento quando a tela parar
			borrado := algum && !p.limpa
			c.sujo = c.sujo || borrado
			for l := p.r.y / lado; l*lado < p.r.y+p.r.h; l++ {
				for k := p.r.x / lado; k*lado < p.r.x+p.r.w; k++ {
					c.borrao[l*cols+k] = borrado
				}
			}
		}
	}
	for _, b := range c.borrao {
		c.sujo = c.sujo || b
	}
	// formato: w,h,n (u16) e, por retângulo, x,y,w,h (u16) + tamanho (u32) + JPEG ou PNG
	out := make([]byte, 0, total)
	u16 := func(v int) { out = binary.BigEndian.AppendUint16(out, uint16(v)) }
	u16(q.W)
	u16(q.H)
	u16(n)
	for _, ps := range porRet {
		for _, p := range ps {
			u16(p.r.x)
			u16(p.r.y)
			u16(p.r.w)
			u16(p.r.h)
			out = binary.BigEndian.AppendUint32(out, uint32(len(p.b)))
			out = append(out, p.b...)
		}
	}
	return out
}

// parte é um pedaço da tela já codificado; limpa quer dizer sem perda.
type parte struct {
	r     retangulo
	b     []byte
	limpa bool
}

func (q *Quadro) emJPEG(r retangulo, qualidade int) parte {
	var b bytes.Buffer
	jpeg.Encode(&b, q.recorte(r), &jpeg.Options{Quality: qualidade})
	return parte{r, b.Bytes(), false}
}

// partir codifica um retângulo separando texto e janelas (sem perda) de fotos.
func (q *Quadro) partir(r retangulo, qualidade int, pressa bool) []parte {
	if b := comPaleta(q, r); b != nil {
		folga := 4
		if qualidade < 50 { // rede apertada: vale o que for menor
			folga = 24
		}
		if pressa && len(b) > r.w*r.h/folga { // muito granulado para PNG
			if j := q.emJPEG(r, qualidade); len(j.b) < len(b) {
				return []parte{j}
			}
		}
		return []parte{{r, b, true}}
	}
	cols, lins := (r.w+lado-1)/lado, (r.h+lado-1)/lado
	poucas, muitas := make([]bool, cols*lins), make([]bool, cols*lins)
	tem := false
	for i := range poucas {
		x, y := i%cols*lado, i/cols*lado
		poucas[i] = q.poucasCores(retangulo{r.x + x, r.y + y, min(lado, r.w-x), min(lado, r.h-y)})
		muitas[i] = !poucas[i]
		tem = tem || poucas[i]
	}
	if !tem {
		return []parte{q.emJPEG(r, qualidade)}
	}
	var ps []parte
	for _, s := range agrupar(muitas, cols, lins, r.w, r.h) {
		s.x, s.y = s.x+r.x, s.y+r.y
		ps = append(ps, q.emJPEG(s, qualidade))
	}
	var divide func(s retangulo)
	divide = func(s retangulo) {
		if b := comPaleta(q, s); b != nil {
			ps = append(ps, parte{s, b, true})
			return
		}
		a, b := s, s // cores demais juntas: metade para cada lado, na divisa de um bloco
		if s.w > s.h {
			a.w = (s.w/lado + 1) / 2 * lado
			b.x, b.w = s.x+a.w, s.w-a.w
		} else {
			a.h = (s.h/lado + 1) / 2 * lado
			b.y, b.h = s.y+a.h, s.h-a.h
		}
		divide(a)
		divide(b)
	}
	for _, s := range agrupar(poucas, cols, lins, r.w, r.h) {
		s.x, s.y = s.x+r.x, s.y+r.y
		divide(s)
	}
	return ps
}

var pngRapido = png.Encoder{CompressionLevel: png.BestSpeed, BufferPool: &bufPNG{}}

type bufPNG struct{ p sync.Pool }

func (b *bufPNG) Get() *png.EncoderBuffer  { x, _ := b.p.Get().(*png.EncoderBuffer); return x }
func (b *bufPNG) Put(x *png.EncoderBuffer) { b.p.Put(x) }

// paleta numera as cores vistas, até 256, numa tabela com folga.
type paleta struct {
	chave [1024]uint32
	valor [1024]uint8
	tem   [1024]bool
	cores []uint32
}

func (p *paleta) indice(v uint32) (uint8, bool) {
	h := v * 2654435761 >> 22
	for p.tem[h] {
		if p.chave[h] == v {
			return p.valor[h], true
		}
		h = (h + 1) % 1024
	}
	if len(p.cores) == 256 {
		return 0, false
	}
	p.tem[h], p.chave[h], p.valor[h] = true, v, uint8(len(p.cores))
	p.cores = append(p.cores, v)
	return p.valor[h], true
}

func (q *Quadro) poucasCores(r retangulo) bool { return q.indexar(r, nil) != nil }

// indexar devolve as cores do retângulo e, em pix, o número da cor de cada ponto.
// Devolve nil se houver mais de 256.
func (q *Quadro) indexar(r retangulo, pix []byte) []uint32 {
	var p paleta
	p.cores = make([]uint32, 0, 256)
	ultima, ind := uint32(0), uint8(0) // sempre opaco, então 0 nunca aparece
	for y := 0; y < r.h; y++ {
		s := q.linha(r.y + y)[r.x*4 : (r.x+r.w)*4]
		for x := 0; x < r.w; x++ {
			if v := binary.LittleEndian.Uint32(s[x*4:]) | 0xff000000; v != ultima {
				i, ok := p.indice(v)
				if !ok {
					return nil
				}
				ultima, ind = v, i
			}
			if pix != nil {
				pix[y*r.w+x] = ind
			}
		}
	}
	return p.cores
}

// comPaleta codifica sem perda um retângulo de até 256 cores; nil se tiver mais.
func comPaleta(q *Quadro, r retangulo) []byte {
	pix := make([]byte, r.w*r.h)
	cores := q.indexar(r, pix)
	if cores == nil {
		return nil
	}
	pal := make(color.Palette, len(cores))
	for i, v := range cores {
		c := color.RGBA{uint8(v), uint8(v >> 8), uint8(v >> 16), 255}
		if q.BGR {
			c.R, c.B = c.B, c.R
		}
		pal[i] = c
	}
	var b bytes.Buffer
	if pngRapido.Encode(&b, &image.Paletted{Pix: pix, Stride: r.w, Rect: image.Rect(0, 0, r.w, r.h), Palette: pal}) != nil {
		return nil
	}
	return b.Bytes()
}

// agrupar junta blocos vizinhos em retângulos de até 4 linhas de altura.
func agrupar(m []bool, cols, lins, W, H int) []retangulo {
	var rs []retangulo
	usado := make([]bool, len(m))
	for l := 0; l < lins; l++ {
		for c := 0; c < cols; c++ {
			if !m[l*cols+c] || usado[l*cols+c] {
				continue
			}
			f := c
			for f < cols && m[l*cols+f] && !usado[l*cols+f] {
				f++
			}
			b := l + 1
		desce:
			for b < lins && b-l < 4 {
				for k := c; k < f; k++ {
					if !m[b*cols+k] || usado[b*cols+k] {
						break desce
					}
				}
				b++
			}
			for y := l; y < b; y++ {
				for k := c; k < f; k++ {
					usado[y*cols+k] = true
				}
			}
			x, y := c*lado, l*lado
			rs = append(rs, retangulo{x, y, min(f*lado, W) - x, min(b*lado, H) - y})
		}
	}
	return rs
}
