package main

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// Captura global do Windows para o modo Mickey: hooks de baixo nível (WH_MOUSE_LL
// e WH_KEYBOARD_LL) que leem o mouse e o teclado do sistema inteiro. Enquanto o
// controle está no outro computador, o cursor fica preso no centro, o input local
// é suprimido e os movimentos viram deltas enviados pela sessão.

var (
	pSetHook    = user32.NewProc("SetWindowsHookExW")
	pUnhook     = user32.NewProc("UnhookWindowsHookEx")
	pCallNext   = user32.NewProc("CallNextHookEx")
	pSetCursor  = user32.NewProc("SetCursorPos")
	pPostThread = user32.NewProc("PostThreadMessageW")
	pCurThread  = kernel32.NewProc("GetCurrentThreadId")
)

const (
	whMouseLL = 14
	whKeyLL   = 13

	wmMouseMove = 0x0200
	wmLDown     = 0x0201
	wmLUp       = 0x0202
	wmRDown     = 0x0204
	wmRUp       = 0x0205
	wmMDown     = 0x0207
	wmMUp       = 0x0208
	wmWheel     = 0x020A
	wmHWheel    = 0x020E
	wmQuit      = 0x0012

	llkhfExtended = 0x01
	llkhfUp       = 0x80
	vkPause       = 0x13 // tecla de emergência: traz o controle de volta
)

type pontoMk struct{ X, Y int32 }

type msllhook struct {
	Pt        pontoMk
	MouseData uint32
	Flags     uint32
	Time      uint32
	Extra     uintptr
}

type kbdllhook struct {
	VkCode   uint32
	ScanCode uint32
	Flags    uint32
	Time     uint32
	Extra    uintptr
}

type msgWin struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      pontoMk
}

// scanParaCod inverte o map teclas: do scan code (set 1, com marca de estendido no
// bit 16) para o nome neutro da tecla, que o outro lado reconverte para a sua plataforma.
// tardio (OnceValue): o "teclas" só é preenchido num init(), depois dos vars de
// pacote — construir na hora deixaria este mapa vazio e o teclado não funcionaria.
var scanParaCod = sync.OnceValue(func() map[uint32]string {
	m := map[uint32]string{}
	for nome, t := range teclas {
		k := uint32(t.scan)
		if t.ext {
			k |= 0x10000
		}
		if _, existe := m[k]; !existe {
			m[k] = nome
		}
	}
	return m
})

type capWinMk struct {
	borda byte
	ev    chan eventoMk
	w, h  int32
	tid   uint32

	mu     sync.Mutex
	remoto bool
	park   pontoMk
}

// um de cada vez: só existe um servidor Mickey ativo.
var (
	capMkMu    sync.Mutex
	capMkAtual *capWinMk
)

func capMkAtivo() *capWinMk {
	capMkMu.Lock()
	defer capMkMu.Unlock()
	return capMkAtual
}

func telaPrimaria() (int, int) {
	return metrica(0), metrica(1) // SM_CXSCREEN, SM_CYSCREEN
}

// telaVirtual é a área de trabalho inteira (todos os monitores juntos).
func telaVirtual() (int, int) {
	w, h := metrica(78), metrica(79) // SM_CXVIRTUALSCREEN, SM_CYVIRTUALSCREEN
	if w < 2 || h < 2 {
		return telaPrimaria()
	}
	return w, h
}

func novaCapturaMickey(borda byte) (capturaMickey, error) {
	c := &capWinMk{borda: borda, ev: make(chan eventoMk, 256)}
	c.w, c.h = int32(metrica(0)), int32(metrica(1))
	if c.w < 2 || c.h < 2 {
		return nil, errTelaMk
	}
	pronto := make(chan error, 1)
	go c.laco(pronto)
	if err := <-pronto; err != nil {
		return nil, err
	}
	capMkMu.Lock()
	capMkAtual = c
	capMkMu.Unlock()
	return c, nil
}

func (c *capWinMk) Eventos() <-chan eventoMk { return c.ev }

func (c *capWinMk) envia(e eventoMk) {
	select {
	case c.ev <- e:
	default: // nunca bloqueia o hook do sistema
	}
}

// laco instala os hooks e roda o laço de mensagens na mesma thread (exigência dos
// hooks de baixo nível). Fica preso a uma thread do SO até Parar().
func (c *capWinMk) laco(pronto chan error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	tid, _, _ := pCurThread.Call()
	c.tid = uint32(tid)
	hMod, _, _ := pModulo.Call(0)

	hM, _, err := pSetHook.Call(whMouseLL, syscall.NewCallback(mkMouseProc), hMod, 0)
	if hM == 0 {
		pronto <- err
		return
	}
	hK, _, err := pSetHook.Call(whKeyLL, syscall.NewCallback(mkKeyProc), hMod, 0)
	if hK == 0 {
		pUnhook.Call(hM)
		pronto <- err
		return
	}
	pronto <- nil

	var msg msgWin
	for {
		r, _, _ := pGetMsg.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 { // 0 = WM_QUIT, -1 = erro
			break
		}
	}
	pUnhook.Call(hM)
	pUnhook.Call(hK)
}

func (c *capWinMk) Remoto(a bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a == c.remoto {
		return
	}
	c.remoto = a
	if a {
		c.park = pontoMk{c.w / 2, c.h / 2}
		pSetCursor.Call(uintptr(c.park.X), uintptr(c.park.Y))
		return
	}
	// devolve o cursor para a borda de passagem (o meio dela)
	var x, y int32
	switch c.borda {
	case bordaDir:
		x, y = c.w-2, c.h/2
	case bordaEsq:
		x, y = 1, c.h/2
	case bordaCima:
		x, y = c.w/2, 1
	case bordaBaixo:
		x, y = c.w/2, c.h-2
	default:
		x, y = c.w/2, c.h/2
	}
	pSetCursor.Call(uintptr(x), uintptr(y))
}

func (c *capWinMk) Parar() {
	capMkMu.Lock()
	if capMkAtual == c {
		capMkAtual = nil
	}
	capMkMu.Unlock()
	if c.tid != 0 {
		pPostThread.Call(uintptr(c.tid), wmQuit, 0, 0)
	}
}

func (c *capWinMk) SetBorda(b byte) {
	c.mu.Lock()
	c.borda = b
	c.mu.Unlock()
}

func naBordaDe(p pontoMk, borda byte, w, h int32) (int, int, bool) {
	switch borda {
	case bordaDir:
		if p.X >= w-1 {
			return 0, int(p.Y) * 65535 / int(h), true
		}
	case bordaEsq:
		if p.X <= 0 {
			return 0, int(p.Y) * 65535 / int(h), true
		}
	case bordaCima:
		if p.Y <= 0 {
			return int(p.X) * 65535 / int(w), 0, true
		}
	case bordaBaixo:
		if p.Y >= h-1 {
			return int(p.X) * 65535 / int(w), 0, true
		}
	}
	return 0, 0, false
}

func chamarProximo(nCode, w, l uintptr) uintptr {
	r, _, _ := pCallNext.Call(0, nCode, w, l)
	return r
}

func mkMouseProc(nCode, wParam, lParam uintptr) uintptr {
	c := capMkAtivo()
	if c == nil || int32(nCode) < 0 {
		return chamarProximo(nCode, wParam, lParam)
	}
	ms := (*msllhook)(unsafe.Pointer(lParam))
	c.mu.Lock()
	rem := c.remoto
	park := c.park
	borda := c.borda
	c.mu.Unlock()

	if !rem {
		if wParam == wmMouseMove && borda != 0 {
			if fx, fy, ok := naBordaDe(ms.Pt, borda, c.w, c.h); ok {
				c.envia(eventoMk{tipo: "borda", borda: borda, fx: fx, fy: fy})
			}
		}
		return chamarProximo(nCode, wParam, lParam)
	}

	switch wParam {
	case wmMouseMove:
		dx := int(ms.Pt.X - park.X)
		dy := int(ms.Pt.Y - park.Y)
		if dx != 0 || dy != 0 {
			c.envia(eventoMk{tipo: "mover", dx: dx, dy: dy})
			pSetCursor.Call(uintptr(park.X), uintptr(park.Y))
		}
	case wmLDown:
		c.envia(eventoMk{tipo: "botao", b: 0, baixo: true})
	case wmLUp:
		c.envia(eventoMk{tipo: "botao", b: 0, baixo: false})
	case wmRDown:
		c.envia(eventoMk{tipo: "botao", b: 2, baixo: true})
	case wmRUp:
		c.envia(eventoMk{tipo: "botao", b: 2, baixo: false})
	case wmMDown:
		c.envia(eventoMk{tipo: "botao", b: 1, baixo: true})
	case wmMUp:
		c.envia(eventoMk{tipo: "botao", b: 1, baixo: false})
	case wmWheel:
		d := int(int16(uint16(ms.MouseData >> 16)))
		c.envia(eventoMk{tipo: "roda", dx: 0, dy: -d / 120})
	case wmHWheel:
		d := int(int16(uint16(ms.MouseData >> 16)))
		c.envia(eventoMk{tipo: "roda", dx: d / 120, dy: 0})
	}
	return 1 // suprime o evento local
}

func mkKeyProc(nCode, wParam, lParam uintptr) uintptr {
	c := capMkAtivo()
	if c == nil || int32(nCode) < 0 {
		return chamarProximo(nCode, wParam, lParam)
	}
	c.mu.Lock()
	rem := c.remoto
	c.mu.Unlock()
	if !rem {
		return chamarProximo(nCode, wParam, lParam)
	}
	kb := (*kbdllhook)(unsafe.Pointer(lParam))
	baixo := kb.Flags&llkhfUp == 0

	// tecla de emergência: Pause/Break traz o controle de volta na hora
	if kb.VkCode == vkPause {
		if baixo {
			c.envia(eventoMk{tipo: "voltar"})
		}
		return 1
	}

	k := kb.ScanCode & 0xFF
	if kb.Flags&llkhfExtended != 0 {
		k |= 0x10000
	}
	if cod, ok := scanParaCod()[k]; ok {
		c.envia(eventoMk{tipo: "tecla", cod: cod, baixo: baixo})
	}
	return 1 // suprime o evento local
}
