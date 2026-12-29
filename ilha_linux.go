package main

import (
	"errors"
	"image"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BurntSushi/xgb"
	"github.com/BurntSushi/xgb/randr"
	"github.com/BurntSushi/xgb/shape"
	"github.com/BurntSushi/xgb/xproto"
	"golang.org/x/sys/unix"
)

func novaTelaIlha() (telaIlha, error) {
	acharTela()
	if noWayland() {
		t, err := novaIlhaWl()
		if err == nil || os.Getenv("DISPLAY") == "" {
			return t, err
		}
		// GNOME não deixa por camadas, mas aceita a janela do X11 por cima
	}
	if os.Getenv("DISPLAY") == "" {
		return nil, errors.New("não há tela")
	}
	return novaIlhaX()
}

func chamarAtencao() {}

// ---------- Wayland (Hyprland, Sway e afins) ----------

type telaWl struct {
	w      *wl
	toques chan toqueIlha
	conf   chan struct{} // o compositor concordou com o tamanho

	comp, shm, sup, camada uint32
	assento, formas, relDe uint32
	monitores              map[uint32]*saida
	larg, alt              int // área livre do monitor, em pontos
	w0, h0                 int
	apareceu               bool

	ordem  sync.Mutex // reservar um número e usar precisa ser uma coisa só
	mu     sync.Mutex
	esc    int
	fechou bool

	ptr, dedo, forma, rel, seta uint32
	entrou                      uint32 // série da última entrada do mouse
	mao                         bool
	px, py                      float64 // mouse dentro da ilha
	gx, gy                      float64 // mouse no monitor, enquanto arrasta
	apertado                    bool

	posto   [2]int            // onde a ilha está, já aplicado
	aplicar map[uint32][2]int // margens que o compositor ainda vai confirmar
	usados  map[uint32]*memoWl
}

// memoWl é uma imagem dividida com o compositor até ele soltar.
type memoWl struct {
	mem []byte
	fd  int
}

func novaIlhaWl() (telaIlha, error) {
	w, err := conectarWl()
	if err != nil {
		return nil, err
	}
	t := &telaWl{w: w, toques: make(chan toqueIlha, 64), conf: make(chan struct{}, 4), monitores: map[uint32]*saida{},
		aplicar: map[uint32][2]int{}, usados: map[uint32]*memoWl{}, esc: 1}
	for _, s := range w.saidas {
		t.monitores[s.id] = s
		t.esc = max(t.esc, s.esc)
	}
	t.comp, _ = w.global("wl_compositor", 4)
	t.shm, _ = w.global("wl_shm", 1)
	concha, _ := w.global("zwlr_layer_shell_v1", 1)
	assento, _ := w.global("wl_seat", 1)
	formas, _ := w.global("wp_cursor_shape_manager_v1", 1)
	relDe, _ := w.global("zwp_relative_pointer_manager_v1", 1)
	if t.comp == 0 || t.shm == 0 || concha == 0 || len(w.saidas) == 0 {
		w.c.Close()
		return nil, errors.New("este ambiente não aceita camadas por cima das janelas")
	}
	t.sup, t.camada = w.novo(), w.novo()
	w.enviar(t.comp, 0, t.sup)
	w.enviar(concha, 0, t.camada, t.sup, uint32(0), uint32(3), "rifty")
	// primeiro pede o monitor inteiro, só para saber o tamanho livre dele
	w.enviar(t.camada, 1, uint32(15))
	w.enviar(t.camada, 0, uint32(0), uint32(0))
	w.enviar(t.sup, 6)
	caps := uint32(0)
	w.outro = func(m *wlMsg) {
		switch {
		case m.obj == assento && m.op == 0:
			caps = m.u32()
		case m.obj == t.camada && m.op == 0:
			s := m.u32()
			t.larg, t.alt = int(m.u32()), int(m.u32())
			w.enviar(t.camada, 6, s)
		}
	}
	for i := 0; i < 20 && t.larg == 0; i++ {
		if err := w.volta(); err != nil {
			w.c.Close()
			return nil, err
		}
		if t.larg == 0 {
			time.Sleep(25 * time.Millisecond)
		}
	}
	if t.larg == 0 {
		w.c.Close()
		return nil, errors.New("o compositor não respondeu à camada")
	}
	t.assento, t.formas, t.relDe = assento, formas, relDe
	t.dispositivos(caps)
	w.outro = nil
	go t.ouvir()
	return t, nil
}

// dispositivos pega o mouse e a tela de toque, inclusive os ligados depois.
func (t *telaWl) dispositivos(caps uint32) {
	t.ordem.Lock()
	defer t.ordem.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	// um número só pode ser reservado se for usado logo: o Wayland exige a ordem
	if caps&1 != 0 && t.ptr == 0 {
		t.ptr = t.w.novo()
		t.w.enviar(t.assento, 0, t.ptr)
		if t.formas != 0 {
			t.forma = t.w.novo()
			t.w.enviar(t.formas, 1, t.forma, t.ptr)
		}
		if t.relDe != 0 {
			t.rel = t.w.novo()
			t.w.enviar(t.relDe, 1, t.rel, t.ptr)
		}
	}
	if caps&1 == 0 && t.ptr != 0 { // desligaram o mouse: este número não serve mais
		if t.forma != 0 {
			t.w.enviar(t.forma, 0)
		}
		if t.rel != 0 {
			t.w.enviar(t.rel, 0)
		}
		t.ptr, t.forma, t.rel, t.entrou, t.apertado = 0, 0, 0, 0, false
	}
	if caps&4 == 0 {
		t.dedo = 0
	}
	if caps&4 != 0 && t.dedo == 0 {
		t.dedo = t.w.novo()
		t.w.enviar(t.assento, 2, t.dedo)
	}
}

func (t *telaWl) Escala() float64          { return float64(t.esc) }
func (t *telaWl) Sombra() bool             { return true }
func (t *telaWl) Toques() <-chan toqueIlha { return t.toques }
func (t *telaWl) Limites() image.Rectangle {
	return image.Rect(0, 0, t.larg*t.esc, t.alt*t.esc)
}

func (t *telaWl) mandar(q toqueIlha) {
	select {
	case t.toques <- q:
	default:
	}
}

func fixo(v uint32) float64 { return float64(int32(v)) / 256 }

func (t *telaWl) ouvir() {
	defer func() {
		t.mu.Lock()
		t.fechou = true
		t.mu.Unlock()
		t.mandar(toqueIlha{tipo: 'x'})
		tocar(t.conf)
	}()
	onde := func(tipo byte) {
		t.mu.Lock()
		e := float64(t.esc)
		if tipo == 'b' {
			t.apertado = true
		}
		if tipo == 'c' {
			t.apertado = false
		} else if !t.apertado || tipo == 'b' || t.rel == 0 {
			t.gx, t.gy = t.px+float64(t.posto[0]), t.py+float64(t.posto[1])
		}
		q := toqueIlha{tipo: tipo, x: t.px * e, y: t.py * e, gx: int(t.gx * e), gy: int(t.gy * e)}
		t.mu.Unlock()
		t.mandar(q)
	}
	for {
		m, err := t.w.ler()
		if err != nil {
			return
		}
		for fd := t.w.pegarFD(); fd >= 0; fd = t.w.pegarFD() {
			syscall.Close(fd)
		}
		t.mu.Lock()
		pos, eh := t.aplicar[m.obj]
		buf := t.usados[m.obj]
		t.mu.Unlock()
		switch {
		case eh: // o compositor já aplicou esta margem
			t.mu.Lock()
			t.posto = pos
			delete(t.aplicar, m.obj)
			t.mu.Unlock()
		case buf != nil && m.op == 0:
			t.mu.Lock()
			delete(t.usados, m.obj)
			t.mu.Unlock()
			t.w.enviar(m.obj, 0)
			buf.soltar()
		case m.obj == t.assento && t.assento != 0 && m.op == 0:
			t.dispositivos(m.u32())
		case m.obj == t.camada && m.op == 0:
			t.w.enviar(t.camada, 6, m.u32())
			tocar(t.conf)
		case m.obj == t.camada && m.op == 1:
			return
		case m.obj == t.sup && m.op == 0: // entrou em um monitor
			if s := t.monitores[m.u32()]; s != nil && s.esc != t.esc {
				t.mu.Lock()
				t.esc = s.esc
				t.mu.Unlock()
				t.mandar(toqueIlha{tipo: 'e'})
			}
		case t.rel != 0 && m.obj == t.rel:
			// durante o arrasto, cada compositor conta a posição de um jeito, porque a
			// ilha se mexe junto; o movimento relativo é igual em todos
			m.u32()
			m.u32()
			dx, dy := fixo(m.u32()), fixo(m.u32())
			t.mu.Lock()
			arrasta := t.apertado
			t.gx, t.gy = max(0, min(float64(t.larg), t.gx+dx)), max(0, min(float64(t.alt), t.gy+dy))
			t.mu.Unlock()
			if arrasta {
				onde('m')
			}
		case t.ptr != 0 && m.obj == t.ptr:
			switch m.op {
			case 0:
				s, qual := m.u32(), m.u32()
				if qual != t.sup {
					break
				}
				t.mu.Lock()
				t.entrou = s
				t.px, t.py = fixo(m.u32()), fixo(m.u32())
				t.mu.Unlock()
				t.cursor()
				onde('m')
			case 1:
				t.mandar(toqueIlha{tipo: 's'})
			case 2:
				m.u32()
				t.mu.Lock()
				t.px, t.py = fixo(m.u32()), fixo(m.u32())
				soltaRel := !t.apertado || t.rel == 0
				t.mu.Unlock()
				if soltaRel {
					onde('m')
				}
			case 3:
				m.u32()
				m.u32()
				if m.u32() == 0x110 {
					if m.u32() == 1 {
						onde('b')
					} else {
						onde('c')
						t.cursor() // outra janela pode ter trocado o desenho durante o arrasto
					}
				}
			}
		case t.dedo != 0 && m.obj == t.dedo:
			switch m.op {
			case 0:
				m.u32()
				m.u32()
				m.u32()
				if m.u32() == 0 {
					t.mu.Lock()
					t.px, t.py = fixo(m.u32()), fixo(m.u32())
					t.mu.Unlock()
					onde('m')
					onde('b')
				}
			case 1:
				onde('c')
				t.mandar(toqueIlha{tipo: 's'})
			case 2:
				m.u32()
				if m.u32() == 0 {
					t.mu.Lock()
					t.px, t.py = fixo(m.u32()), fixo(m.u32())
					t.mu.Unlock()
					onde('m')
				}
			}
		}
	}
}

// cursor mostra a seta ou a mãozinha. No Wayland, cada janela cuida do seu.
func (t *telaWl) cursor() {
	t.mu.Lock()
	s, mao, ptr, forma := t.entrou, t.mao, t.ptr, t.forma
	t.mu.Unlock()
	if ptr == 0 || s == 0 {
		return
	}
	if forma != 0 {
		q := uint32(1)
		if mao {
			q = 4
		}
		t.w.enviar(forma, 1, s, q)
		return
	}
	t.ordem.Lock()
	defer t.ordem.Unlock()
	if t.seta == 0 {
		f := novaFolha(16, 22, 1)
		contorno := [][2]float64{{1, 1}, {1, 16.5}, {4.8, 13}, {7.4, 19}, {10, 17.9}, {7.4, 12}, {12.4, 12}, {1, 1}}
		f.risco(2, corEscuro, contorno...)
		f.forma(corGelo, func(d *tracado) {
			d.ir(contorno[0][0], contorno[0][1])
			for _, p := range contorno[1:] {
				d.linha(p[0], p[1])
			}
			d.fechar()
		})
		b, err := t.imagem(f.img)
		if err != nil {
			return
		}
		t.seta = t.w.novo()
		t.w.enviar(t.comp, 0, t.seta)
		t.w.enviar(t.seta, 1, b, 0, 0)
		t.w.enviar(t.seta, 2, 0, 0, 16, 22)
		t.w.enviar(t.seta, 6)
	}
	t.w.enviar(ptr, 0, s, t.seta, 1, 1)
}

func (t *telaWl) Mao(sim bool) {
	t.mu.Lock()
	mudou := t.mao != sim
	t.mao = sim
	t.mu.Unlock()
	if mudou {
		t.cursor()
	}
}

func (m *memoWl) soltar() {
	syscall.Munmap(m.mem)
	syscall.Close(m.fd)
}

// imagem copia o desenho para uma memória que o compositor também enxerga.
func (t *telaWl) imagem(img *image.RGBA) (uint32, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	fd, err := unix.MemfdCreate("rifty-ilha", unix.MFD_CLOEXEC)
	if err != nil {
		return 0, err
	}
	if err = syscall.Ftruncate(fd, int64(w*h*4)); err != nil {
		syscall.Close(fd)
		return 0, err
	}
	mem, err := syscall.Mmap(fd, 0, w*h*4, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		syscall.Close(fd)
		return 0, err
	}
	for i := 0; i+3 < len(mem); i += 4 {
		mem[i], mem[i+1], mem[i+2], mem[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], img.Pix[i+3]
	}
	pool, b := t.w.novo(), t.w.novo()
	t.mu.Lock()
	t.usados[b] = &memoWl{mem, fd}
	t.mu.Unlock()
	t.w.enviarFD(t.shm, 0, fd, pool, w*h*4)
	t.w.enviar(pool, 0, b, 0, w, h, w*4, uint32(0))
	t.w.enviar(pool, 1)
	return b, nil
}

func (t *telaWl) Mostrar(img *image.RGBA, miolo image.Rectangle, dx, dy int) error {
	t.mu.Lock()
	e, morta := t.esc, t.fechou
	t.mu.Unlock()
	if morta {
		return errors.New("o compositor fechou a camada")
	}
	w, h := img.Rect.Dx()/e, img.Rect.Dy()/e
	if img.Rect.Dx()%e != 0 || img.Rect.Dy()%e != 0 { // o Wayland exige múltiplo da escala
		m := image.NewRGBA(image.Rect(0, 0, (w+1)*e, (h+1)*e))
		for y := 0; y < img.Rect.Dy(); y++ {
			copy(m.Pix[y*m.Stride:], img.Pix[y*img.Stride:(y+1)*img.Stride])
		}
		img, w, h = m, w+1, h+1
	}
	t.ordem.Lock()
	defer t.ordem.Unlock()
	x, y := (t.larg-w)/2+dx/e, dy/e
	if w != t.w0 || h != t.h0 || !t.apareceu {
		t.w0, t.h0 = w, h
		t.w.enviar(t.camada, 1, uint32(1|4)) // presa em cima e à esquerda: a margem diz onde
		t.w.enviar(t.camada, 0, uint32(w), uint32(h))
		if !t.apareceu {
			t.w.enviar(t.camada, 3, y, 0, 0, x)
			for len(t.conf) > 0 {
				<-t.conf
			}
			t.w.enviar(t.sup, 6)
			select { // só pode pôr imagem depois que o compositor concorda com o tamanho
			case <-t.conf:
			case <-time.After(2 * time.Second):
				return errors.New("o compositor não aceitou a camada")
			}
			t.apareceu = true
		}
	}
	b, err := t.imagem(img)
	if err != nil {
		return err
	}
	t.w.enviar(t.camada, 3, y, 0, 0, x)
	reg := t.w.novo()
	t.w.enviar(t.comp, 1, reg)
	t.w.enviar(reg, 1, miolo.Min.X/e, miolo.Min.Y/e, miolo.Dx()/e, miolo.Dy()/e)
	t.w.enviar(t.sup, 5, reg)
	t.w.enviar(reg, 0)
	t.w.enviar(t.sup, 8, e)
	t.w.enviar(t.sup, 1, b, 0, 0)
	t.w.enviar(t.sup, 2, 0, 0, w, h)
	t.w.enviar(t.sup, 6)
	cb := t.w.novo()
	t.mu.Lock()
	t.aplicar[cb] = [2]int{x, y}
	t.mu.Unlock()
	return t.w.enviar(1, 0, cb)
}

func (t *telaWl) Fechar() {
	t.w.enviar(t.camada, 7)
	t.w.enviar(t.sup, 0)
	t.w.c.SetReadDeadline(time.Now().Add(200 * time.Millisecond)) // dá tempo de o compositor ler
	time.AfterFunc(300*time.Millisecond, func() {
		t.w.c.Close()
		t.mu.Lock()
		for i, m := range t.usados {
			m.soltar()
			delete(t.usados, i)
		}
		t.mu.Unlock()
	})
}

// ---------- X11 ----------

type telaX struct {
	c      *xgb.Conn
	s      xproto.ScreenInfo
	jan    xproto.Window
	gc     xproto.Gcontext
	mons   monX
	esc    float64
	toques chan toqueIlha
	setas  [2]xproto.Cursor

	mu       sync.Mutex
	img      *image.RGBA
	mao      bool
	apareceu bool
	tam      image.Point
}

func novaIlhaX() (telaIlha, error) {
	c, s, err := conectarX()
	if err != nil {
		return nil, err
	}
	if s.RootDepth != 24 && s.RootDepth != 32 {
		c.Close()
		return nil, errors.New("cor da tela não suportada")
	}
	if err := shape.Init(c); err != nil {
		c.Close()
		return nil, err
	}
	randr.Init(c)
	t := &telaX{c: c, s: s, toques: make(chan toqueIlha, 64), esc: escalaX(c, s)}
	ms := monitoresX(c, s)
	if len(ms) == 0 {
		c.Close()
		return nil, errors.New("sem monitor")
	}
	// junta todos os monitores num retângulo só: a bolinha pode ir a qualquer um
	t.mons = ms[0]
	x0, y0 := ms[0].x, ms[0].y
	x1, y1 := ms[0].x+ms[0].W, ms[0].y+ms[0].H
	for _, m := range ms[1:] {
		x0, y0 = min(x0, m.x), min(y0, m.y)
		x1, y1 = max(x1, m.x+m.W), max(y1, m.y+m.H)
	}
	t.mons.x, t.mons.y, t.mons.W, t.mons.H = x0, y0, x1-x0, y1-y0
	t.jan, _ = xproto.NewWindowId(c)
	const ev = xproto.EventMaskExposure | xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease | xproto.EventMaskPointerMotion |
		xproto.EventMaskLeaveWindow | xproto.EventMaskVisibilityChange
	// sem gerenciador de janelas no meio: aparece onde mandamos, por cima
	if err := xproto.CreateWindowChecked(c, s.RootDepth, t.jan, s.Root, 0, 0, 1, 1, 0, xproto.WindowClassInputOutput, s.RootVisual,
		xproto.CwBackPixel|xproto.CwOverrideRedirect|xproto.CwEventMask, []uint32{0x0A0A0A, 1, ev}).Check(); err != nil {
		c.Close()
		return nil, err
	}
	xproto.ChangeProperty(c, xproto.PropModeReplace, t.jan, xproto.AtomWmName, xproto.AtomString, 8, 5, []byte("Rifty"))
	t.gc, _ = xproto.NewGcontextId(c)
	xproto.CreateGC(c, t.gc, xproto.Drawable(t.jan), 0, nil)
	if f, err := xproto.NewFontId(c); err == nil {
		xproto.OpenFont(c, f, 6, "cursor")
		for i, g := range []uint16{68, 60} { // seta e mãozinha
			t.setas[i], _ = xproto.NewCursorId(c)
			xproto.CreateGlyphCursor(c, t.setas[i], f, f, g, g+1, 0, 0, 0, 65535, 65535, 65535)
		}
		xproto.CloseFont(c, f)
	}
	go t.ouvir()
	return t, nil
}

// escalaX lê o Xft.dpi, que os ambientes ajustam em telas de alta densidade.
func escalaX(c *xgb.Conn, s xproto.ScreenInfo) float64 {
	r, err := xproto.GetProperty(c, false, s.Root, xproto.AtomResourceManager, xproto.AtomString, 0, 1<<16).Reply()
	if err == nil {
		for _, l := range strings.Split(string(r.Value), "\n") {
			if v, ok := strings.CutPrefix(l, "Xft.dpi:"); ok {
				if d, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					return max(1, min(4, d/96))
				}
			}
		}
	}
	return 1
}

func (t *telaX) Escala() float64          { return t.esc }
func (t *telaX) Sombra() bool             { return false } // sem compositor garantido, não há transparência
func (t *telaX) Toques() <-chan toqueIlha { return t.toques }
func (t *telaX) Limites() image.Rectangle { return image.Rect(0, 0, t.mons.W, t.mons.H) }

func (t *telaX) mandar(q toqueIlha) {
	select {
	case t.toques <- q:
	default:
	}
}

func (t *telaX) ouvir() {
	for {
		e, err := t.c.WaitForEvent()
		if e == nil && err == nil {
			t.mandar(toqueIlha{tipo: 'x'})
			return
		}
		switch v := e.(type) {
		case xproto.ExposeEvent:
			t.pintar()
		case xproto.VisibilityNotifyEvent:
			if v.State != xproto.VisibilityUnobscured {
				xproto.ConfigureWindow(t.c, t.jan, xproto.ConfigWindowStackMode, []uint32{xproto.StackModeAbove})
			}
		case xproto.MotionNotifyEvent:
			t.mandar(toqueIlha{'m', float64(v.EventX) + .5, float64(v.EventY) + .5, int(v.RootX), int(v.RootY)})
		case xproto.LeaveNotifyEvent:
			if v.Mode == xproto.NotifyModeNormal {
				t.mandar(toqueIlha{tipo: 's'})
			}
		case xproto.ButtonPressEvent:
			if v.Detail == 1 {
				t.mandar(toqueIlha{'b', float64(v.EventX) + .5, float64(v.EventY) + .5, int(v.RootX), int(v.RootY)})
			}
		case xproto.ButtonReleaseEvent:
			if v.Detail == 1 {
				t.mandar(toqueIlha{'c', float64(v.EventX) + .5, float64(v.EventY) + .5, int(v.RootX), int(v.RootY)})
			}
		}
	}
}

func (t *telaX) Mao(sim bool) {
	t.mu.Lock()
	mudou := t.mao != sim
	t.mao = sim
	t.mu.Unlock()
	if mudou {
		i := 0
		if sim {
			i = 1
		}
		xproto.ChangeWindowAttributes(t.c, t.jan, xproto.CwCursor, []uint32{uint32(t.setas[i])})
	}
}

func (t *telaX) Mostrar(img *image.RGBA, miolo image.Rectangle, dx, dy int) error {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	t.mu.Lock()
	t.img = img
	novo := t.tam != img.Rect.Size()
	t.tam = img.Rect.Size()
	t.mu.Unlock()
	x, y := t.mons.x+(t.mons.W-w)/2+dx, t.mons.y+dy
	xproto.ConfigureWindow(t.c, t.jan, xproto.ConfigWindowX|xproto.ConfigWindowY|xproto.ConfigWindowWidth|xproto.ConfigWindowHeight|xproto.ConfigWindowStackMode,
		[]uint32{uint32(int32(x)), uint32(int32(y)), uint32(w), uint32(h), xproto.StackModeAbove})
	if novo {
		t.recortar(img)
	}
	if !t.apareceu {
		t.apareceu = true
		i := uint32(t.setas[0])
		xproto.ChangeWindowAttributes(t.c, t.jan, xproto.CwCursor, []uint32{i})
		if err := xproto.MapWindowChecked(t.c, t.jan).Check(); err != nil {
			return err
		}
	}
	t.pintar()
	return nil
}

// recortar arredonda a janela: só existe onde o desenho é opaco.
func (t *telaX) recortar(img *image.RGBA) {
	var rs []xproto.Rectangle
	w, h := img.Rect.Dx(), img.Rect.Dy()
	for y := 0; y < h; y++ {
		a, b := 0, w
		for a < b && img.Pix[y*img.Stride+a*4+3] < 128 {
			a++
		}
		for b > a && img.Pix[y*img.Stride+b*4-1] < 128 {
			b--
		}
		if n := len(rs); n > 0 && int(rs[n-1].X) == a && int(rs[n-1].Width) == b-a {
			rs[n-1].Height++
		} else if b > a {
			rs = append(rs, xproto.Rectangle{X: int16(a), Y: int16(y), Width: uint16(b - a), Height: 1})
		}
	}
	shape.Rectangles(t.c, shape.SoSet, shape.SkBounding, xproto.ClipOrderingUnsorted, t.jan, 0, 0, rs)
}

func (t *telaX) pintar() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.img == nil {
		return
	}
	w, h := t.img.Rect.Dx(), t.img.Rect.Dy()
	faixa := max(1, 200000/(w*4)) // o X11 limita o tamanho de cada pedido
	for y := 0; y < h; y += faixa {
		n := min(faixa, h-y)
		d := make([]byte, w*n*4)
		s := t.img.Pix[y*t.img.Stride:]
		for i := 0; i+3 < len(d); i += 4 {
			d[i], d[i+1], d[i+2], d[i+3] = s[i+2], s[i+1], s[i], 255
		}
		xproto.PutImage(t.c, xproto.ImageFormatZPixmap, xproto.Drawable(t.jan), t.gc, uint16(w), uint16(n), 0, int16(y), 0, t.s.RootDepth, d)
	}
}

func (t *telaX) Fechar() {
	xproto.DestroyWindow(t.c, t.jan)
	xproto.GetInputFocus(t.c).Reply()
	t.c.Close()
}
