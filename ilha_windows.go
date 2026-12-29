package main

import (
	"errors"
	"image"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	shcore = syscall.NewLazyDLL("shcore.dll")

	pMonDe      = user32.NewProc("MonitorFromPoint")
	pMonInfo    = user32.NewProc("GetMonitorInfoW")
	pDpiMon     = shcore.NewProc("GetDpiForMonitor")
	pCamada     = user32.NewProc("UpdateLayeredWindow")
	pPosJanela  = user32.NewProc("SetWindowPos")
	pDestroi    = user32.NewProc("DestroyWindow")
	pPosta      = user32.NewProc("PostMessageW")
	pSai        = user32.NewProc("PostQuitMessage")
	pCaptMouse  = user32.NewProc("SetCapture")
	pLargaMouse = user32.NewProc("ReleaseCapture")
	pSegueMouse = user32.NewProc("TrackMouseEvent")
	pPoeCursor  = user32.NewProc("SetCursor")
	pBipe       = user32.NewProc("MessageBeep")
)

// telaWin é a ilha no Windows: uma janela sem moldura, com transparência por
// ponto, por cima das outras, que nunca rouba o teclado de quem está digitando.
type telaWin struct {
	toques chan toqueIlha
	area   rect // parte útil do monitor onde está o mouse
	esc    float64

	mu     sync.Mutex
	h      uintptr
	img    *image.RGBA
	dx, dy int
	x, y   int // onde a janela está
	mao    bool
	dentro bool // o mouse está em cima
	feito  chan error
}

var (
	ilhasMu   sync.Mutex
	ilhas     = map[uintptr]*telaWin{}
	ilhaProc  = syscall.NewCallback(procIlha)
	ilhaClass sync.Once
)

const (
	msgPintar = 0x8000 + 1
	msgFechar = 0x8000 + 2
)

func novaTelaIlha() (telaIlha, error) {
	t := &telaWin{toques: make(chan toqueIlha, 64), feito: make(chan error, 1), esc: 1}
	var p [2]int32
	pCursor.Call(uintptr(unsafe.Pointer(&p)))
	mon, _, _ := pMonDe.Call(uintptr(uint32(p[0]))|uintptr(uint32(p[1]))<<32, 1) // o mais perto do mouse, ou o principal
	_, t.esc = areaUtil(mon) // a escala do monitor onde o mouse está
	t.area = areaVirtual()   // todos os monitores juntos: a bolinha pode ir a qualquer um
	if t.area.r <= t.area.l {
		return nil, errors.New("não achei o monitor")
	}
	pronta := make(chan error, 1)
	go t.rodar(pronta)
	if err := <-pronta; err != nil {
		return nil, err
	}
	return t, nil
}

// areaUtil devolve a parte livre do monitor (sem a barra de tarefas) e a escala dele.
func areaUtil(mon uintptr) (rect, float64) {
	var mi struct {
		tam        uint32
		tela, util rect
		flags      uint32
	}
	mi.tam = uint32(unsafe.Sizeof(mi))
	pMonInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
	if pDpiMon.Find() == nil {
		var x, y uint32
		if r, _, _ := pDpiMon.Call(mon, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); r == 0 && x > 96 {
			return mi.util, float64(x) / 96
		}
	}
	return mi.util, 1
}

// areaVirtual junta todos os monitores (o "desktop virtual"), para a bolinha poder
// ser arrastada de um monitor para o outro. A origem pode ser negativa (monitor à
// esquerda do principal), e o UpdateLayeredWindow aceita coordenadas assim.
// acumulador e callback da união das áreas de trabalho (criado uma vez só).
var (
	uniArea rect
	uniPrim bool
	cbUniao = syscall.NewCallback(func(hMon, _, _, _ uintptr) uintptr {
		var mi struct {
			tam        uint32
			tela, util rect
			flags      uint32
		}
		mi.tam = uint32(unsafe.Sizeof(mi))
		if r, _, _ := pMonInfo.Call(hMon, uintptr(unsafe.Pointer(&mi))); r != 0 {
			w := mi.util // área de TRABALHO do monitor (já exclui a barra de tarefas)
			if uniPrim {
				uniArea, uniPrim = w, false
			} else {
				uniArea.l, uniArea.t = min(uniArea.l, w.l), min(uniArea.t, w.t)
				uniArea.r, uniArea.b = max(uniArea.r, w.r), max(uniArea.b, w.b)
			}
		}
		return 1 // continua para o próximo monitor
	})
)

// areaVirtual une as ÁREAS DE TRABALHO de todos os monitores (cada uma já exclui a
// barra de tarefas), para a bolinha poder ir a qualquer monitor sem cair atrás da barra.
func areaVirtual() rect {
	uniPrim = true
	pEnumMon.Call(0, 0, cbUniao, 0)
	if uniPrim { // nenhum monitor respondeu: cai para a tela virtual bruta
		x, y := int32(metrica(76)), int32(metrica(77))
		return rect{l: x, t: y, r: x + int32(metrica(78)), b: y + int32(metrica(79))}
	}
	return uniArea
}

func (t *telaWin) Escala() float64          { return t.esc }
func (t *telaWin) Sombra() bool             { return true }
func (t *telaWin) Toques() <-chan toqueIlha { return t.toques }

func (t *telaWin) rodar(pronta chan error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	inst, _, _ := pModulo.Call(0)
	nome := w16("RiftyIlha")
	ilhaClass.Do(func() {
		c := classe{proc: ilhaProc, inst: inst, nome: nome}
		c.tam = uint32(unsafe.Sizeof(c))
		pClasse.Call(uintptr(unsafe.Pointer(&c)))
	})
	// camada, por cima de todas, fora da barra de tarefas, sem ativar
	h, _, e := pCriaJan.Call(0x80000|0x8|0x80|0x08000000, uintptr(unsafe.Pointer(nome)), uintptr(unsafe.Pointer(w16("Rifty"))),
		0x80000000, 0, 0, 1, 1, 0, 0, inst, 0)
	if h == 0 {
		pronta <- e
		return
	}
	t.h = h
	ilhasMu.Lock()
	ilhas[h] = t
	ilhasMu.Unlock()
	pronta <- nil
	var m [8]uintptr
	for {
		r, _, _ := pGetMsg.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pDespacha.Call(uintptr(unsafe.Pointer(&m)))
	}
	ilhasMu.Lock()
	delete(ilhas, h)
	ilhasMu.Unlock()
	t.mandar(toqueIlha{tipo: 'x'})
}

func (t *telaWin) mandar(q toqueIlha) {
	select {
	case t.toques <- q:
	default:
	}
}

func procIlha(h, m, w, l uintptr) uintptr {
	ilhasMu.Lock()
	t := ilhas[h]
	ilhasMu.Unlock()
	if t == nil {
		r, _, _ := pDefProc.Call(h, m, w, l)
		return r
	}
	ponto := func(tipo byte) toqueIlha {
		var p [2]int32
		pCursor.Call(uintptr(unsafe.Pointer(&p)))
		return toqueIlha{tipo: tipo, x: float64(int16(l)) + .5, y: float64(int16(l>>16)) + .5, gx: int(p[0]), gy: int(p[1])}
	}
	switch m {
	case msgPintar:
		err := t.pintar()
		select {
		case t.feito <- err:
		default:
		}
	case msgFechar:
		pDestroi.Call(h)
	case 0x0002: // destruída
		pSai.Call(0)
	case 0x0021: // clicar aqui não tira o foco do programa em uso
		return 3
	case 0x0020:
		t.mu.Lock()
		id := uintptr(32512)
		if t.mao {
			id = 32649
		}
		t.mu.Unlock()
		c, _, _ := pLoadCursor.Call(0, id)
		pPoeCursor.Call(c)
		return 1
	case 0x0200:
		if !t.dentro {
			t.dentro = true
			seg := struct {
				tam, flags uint32
				h          uintptr
				tempo      uint32
			}{flags: 2, h: h}
			seg.tam = uint32(unsafe.Sizeof(seg))
			pSegueMouse.Call(uintptr(unsafe.Pointer(&seg)))
		}
		t.mandar(ponto('m'))
	case 0x02A3:
		t.dentro = false
		t.mandar(toqueIlha{tipo: 's'})
	case 0x0201:
		pCaptMouse.Call(h)
		t.mandar(ponto('b'))
	case 0x0202:
		pLargaMouse.Call()
		t.mandar(ponto('c'))
	default:
		r, _, _ := pDefProc.Call(h, m, w, l)
		return r
	}
	return 0
}

func (t *telaWin) Mao(sim bool) { t.mu.Lock(); t.mao = sim; t.mu.Unlock() }

func (t *telaWin) Mostrar(img *image.RGBA, miolo image.Rectangle, dx, dy int) error {
	t.mu.Lock()
	t.img, t.dx, t.dy = img, dx, dy
	t.mu.Unlock()
	for len(t.feito) > 0 {
		<-t.feito
	}
	if r, _, e := pPosta.Call(t.h, msgPintar, 0, 0); r == 0 {
		return e
	}
	select {
	case err := <-t.feito:
		return err
	case <-time.After(2 * time.Second):
		return errors.New("a janela não respondeu")
	}
}

func (t *telaWin) pintar() error {
	t.mu.Lock()
	img, dx, dy := t.img, t.dx, t.dy
	t.mu.Unlock()
	w, h := img.Rect.Dx(), img.Rect.Dy()
	tela, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, tela)
	mem, _, _ := pCompatDC.Call(tela)
	bi := bmiHeader{size: 40, w: int32(w), h: -int32(h), planes: 1, bpp: 32}
	var bits unsafe.Pointer
	bmp, _, _ := pDIB.Call(mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if mem == 0 || bmp == 0 {
		return errors.New("sem memória para desenhar")
	}
	defer pDelDC.Call(mem)
	defer pDelObj.Call(bmp)
	d := unsafe.Slice((*byte)(bits), w*h*4)
	for y := 0; y < h; y++ {
		s := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w*4; x += 4 {
			o := y*w*4 + x
			d[o], d[o+1], d[o+2], d[o+3] = s[x+2], s[x+1], s[x], s[x+3]
		}
	}
	velho, _, _ := pSelect.Call(mem, bmp)
	defer pSelect.Call(mem, velho)
	t.x, t.y = int(t.area.l)+(int(t.area.r-t.area.l)-w)/2+dx, int(t.area.t)+dy
	pos, tam, zero := [2]int32{int32(t.x), int32(t.y)}, [2]int32{int32(w), int32(h)}, [2]int32{}
	mistura := [4]byte{0, 0, 255, 1}
	r, _, e := pCamada.Call(t.h, tela, uintptr(unsafe.Pointer(&pos)), uintptr(unsafe.Pointer(&tam)), mem, uintptr(unsafe.Pointer(&zero)),
		0, uintptr(unsafe.Pointer(&mistura)), 2)
	if r == 0 {
		return e
	}
	// volta para cima de tudo a cada pintura: outro programa pode ter passado na frente
	pPosJanela.Call(t.h, ^uintptr(0), 0, 0, 0, 0, 0x1|0x2|0x10|0x40)
	return nil
}

func (t *telaWin) Limites() image.Rectangle {
	return image.Rect(0, 0, int(t.area.r-t.area.l), int(t.area.b-t.area.t))
}

func (t *telaWin) Fechar() { pPosta.Call(t.h, msgFechar, 0, 0) }

func chamarAtencao() { pBipe.Call(0x40) }
