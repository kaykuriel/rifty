package main

import (
	"errors"
	"fmt"
	"os"

	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32 = syscall.NewLazyDLL("user32.dll")
	gdi32  = syscall.NewLazyDLL("gdi32.dll")

	pSetDpi       = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetDpiAntigo = user32.NewProc("SetProcessDPIAware")
	pEnumMon      = user32.NewProc("EnumDisplayMonitors")
	pGetDC        = user32.NewProc("GetDC")
	pReleaseDC    = user32.NewProc("ReleaseDC")
	pMetrics      = user32.NewProc("GetSystemMetrics")
	pMapaTecla    = user32.NewProc("MapVirtualKeyW")
	pSendInput    = user32.NewProc("SendInput")
	pGetCursor    = user32.NewProc("GetCursorInfo")
	pLoadCursor   = user32.NewProc("LoadCursorW")
	pAcordado     = kernel32.NewProc("SetThreadExecutionState")

	pCompatDC = gdi32.NewProc("CreateCompatibleDC")
	pDIB      = gdi32.NewProc("CreateDIBSection")
	pSelect   = gdi32.NewProc("SelectObject")
	pBitBlt   = gdi32.NewProc("BitBlt")
	pDelObj   = gdi32.NewProc("DeleteObject")
	pDelDC    = gdi32.NewProc("DeleteDC")
)

type rect struct{ l, t, r, b int32 }

var (
	muMon    sync.Mutex
	monTmp   []rect
	cbMonita = syscall.NewCallback(func(h, dc uintptr, r *rect, d uintptr) uintptr {
		monTmp = append(monTmp, *r)
		return 1
	})
)

func prepararSistema() {
	if pSetDpi.Find() == nil {
		if r, _, _ := pSetDpi.Call(^uintptr(3)); r != 0 { // PER_MONITOR_AWARE_V2 (-4)
			return
		}
	}
	pSetDpiAntigo.Call()
}

// terminalComCor liga as cores no console do Windows (10 ou mais novo).
func terminalComCor() bool {
	h, err := syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE)
	var m uint32
	if err != nil || syscall.GetConsoleMode(h, &m) != nil {
		return false
	}
	r, _, _ := kernel32.NewProc("SetConsoleMode").Call(uintptr(h), uintptr(m|4))
	return r != 0
}

func monitoresWin() []rect {
	muMon.Lock()
	defer muMon.Unlock()
	monTmp = nil
	pEnumMon.Call(0, 0, cbMonita, 0)
	return append([]rect(nil), monTmp...)
}

type capWin struct {
	mem, bmp, velho uintptr
	bits            unsafe.Pointer
	w, h            int
	formas          map[uintptr]string
}

func novaCaptura() (Captura, error) {
	if len(monitoresWin()) == 0 {
		return nil, errors.New("nenhum monitor encontrado")
	}
	return &capWin{}, nil
}

func (c *capWin) Monitores() []Monitor {
	var r []Monitor
	for i, m := range monitoresWin() {
		r = append(r, Monitor{fmt.Sprintf("Monitor %d", i+1), int(m.r - m.l), int(m.b - m.t)})
	}
	return r
}

func (c *capWin) soltar() {
	if c.mem != 0 {
		pSelect.Call(c.mem, c.velho)
		pDelObj.Call(c.bmp)
		pDelDC.Call(c.mem)
		c.mem = 0
	}
}

func (c *capWin) Fechar() { c.soltar() }

type bmiHeader struct {
	size          uint32
	w, h          int32
	planes, bpp   uint16
	comp, sizeImg uint32
	xp, yp        int32
	used, imp     uint32
}

func (c *capWin) Capturar(i int, q *Quadro) error {
	ms := monitoresWin()
	if len(ms) == 0 {
		return errors.New("sem monitor")
	}
	if i < 0 || i >= len(ms) {
		i = 0
	}
	m := ms[i]
	w, h := int(m.r-m.l), int(m.b-m.t)
	tela, _, _ := pGetDC.Call(0)
	if tela == 0 {
		return errors.New("GetDC falhou")
	}
	defer pReleaseDC.Call(0, tela)
	if c.mem == 0 || c.w != w || c.h != h {
		c.soltar()
		bi := bmiHeader{size: 40, w: int32(w), h: -int32(h), planes: 1, bpp: 32}
		mem, _, _ := pCompatDC.Call(tela)
		bmp, _, _ := pDIB.Call(mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&c.bits)), 0, 0)
		if mem == 0 || bmp == 0 {
			return errors.New("CreateDIBSection falhou")
		}
		c.velho, _, _ = pSelect.Call(mem, bmp)
		c.mem, c.bmp, c.w, c.h = mem, bmp, w, h
	}
	// Falha quando o Windows mostra a tela segura (UAC, bloqueio): tenta de novo depois.
	r, _, e := pBitBlt.Call(c.mem, 0, 0, uintptr(w), uintptr(h), tela, uintptr(int64(m.l)), uintptr(int64(m.t)), 0x00CC0020)
	if r == 0 {
		return fmt.Errorf("BitBlt: %v", e)
	}
	q.usar(unsafe.Slice((*byte)(c.bits), w*h*4), w, h, w*4)
	return nil
}

// ---------- ponteiro ----------

type infoCursor struct {
	size, flags uint32
	h           uintptr
	x, y        int32
}

// formasWin liga os ponteiros padrão do Windows aos nomes do CSS.
var formasWin = func() map[uintptr]string {
	m := map[uintptr]string{}
	for id, n := range map[uintptr]string{32512: "default", 32513: "text", 32514: "wait", 32515: "crosshair", 32642: "nwse-resize",
		32643: "nesw-resize", 32644: "ew-resize", 32645: "ns-resize", 32646: "move", 32648: "not-allowed", 32649: "pointer", 32650: "progress", 32651: "help"} {
		if h, _, _ := pLoadCursor.Call(0, id); h != 0 {
			m[h] = n
		}
	}
	return m
}

func (c *capWin) Cursor() string {
	if c.formas == nil {
		c.formas = formasWin()
	}
	var i infoCursor
	i.size = uint32(unsafe.Sizeof(i))
	if r, _, _ := pGetCursor.Call(uintptr(unsafe.Pointer(&i))); r == 0 || i.flags&1 == 0 {
		return ""
	}
	if n := c.formas[i.h]; n != "" {
		return n
	}
	return "default" // ponteiro próprio de algum programa
}

// manterAcordado impede o PC de dormir ou apagar a tela durante o acesso.
// Precisa começar e terminar na mesma thread.
func manterAcordado() func() {
	const continuo, sistema, monitor = 0x80000000, 1, 2
	pAcordado.Call(continuo | sistema | monitor)
	return func() { pAcordado.Call(continuo) }
}

type entWin struct{}

func novaEntrada() (Entrada, error) { return &entWin{}, nil }

func (*entWin) Fechar() {}

// INPUT de 64 bits: 40 bytes.
type inMouse struct {
	tipo, _            uint32
	dx, dy             int32
	dados, flags, time uint32
	_                  uint32
	extra              uintptr
}
type inTecla struct {
	tipo, _     uint32
	vk, scan    uint16
	flags, time uint32
	_           uint32
	extra       uintptr
	_           [8]byte
}

func mouse(dx, dy int32, dados, flags uint32) {
	in := inMouse{dx: dx, dy: dy, dados: dados, flags: flags}
	pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func metrica(i uintptr) int { r, _, _ := pMetrics.Call(i); return int(int32(r)) }

func (*entWin) Mover(i int, x, y uint16) {
	ms := monitoresWin()
	if len(ms) == 0 {
		return
	}
	if i < 0 || i >= len(ms) {
		i = 0
	}
	m := ms[i]
	px := int(m.l) + int(x)*int(m.r-m.l)/65536
	py := int(m.t) + int(y)*int(m.b-m.t)/65536
	vx, vy, vw, vh := metrica(76), metrica(77), metrica(78), metrica(79)
	if vw < 2 || vh < 2 {
		return
	}
	// centro do pixel, em coordenadas 0..65535 da área virtual
	ax := ((px-vx)*65536 + 32768) / vw
	ay := ((py-vy)*65536 + 32768) / vh
	mouse(int32(ax), int32(ay), 0, 0x0001|0x8000|0x4000)
}

// MoverVirtual posiciona na área de trabalho inteira: 0..65535 cobre todos os
// monitores (o flag VIRTUALDESK mapeia a faixa na tela virtual completa).
func (*entWin) MoverVirtual(x, y uint16) {
	mouse(int32(x), int32(y), 0, 0x0001|0x8000|0x4000)
}

func (*entWin) Botao(b int, baixo bool) {
	f := map[int][2]uint32{0: {0x02, 0x04}, 1: {0x20, 0x40}, 2: {0x08, 0x10}}[b]
	if baixo {
		mouse(0, 0, 0, f[0])
	} else {
		mouse(0, 0, 0, f[1])
	}
}

func (*entWin) Roda(dx, dy int) {
	if dy != 0 {
		mouse(0, 0, uint32(int32(-dy*120)), 0x0800)
	}
	if dx != 0 {
		mouse(0, 0, uint32(int32(dx*120)), 0x1000)
	}
}

func (*entWin) Tecla(t tecla, baixo bool) {
	f := uint32(0x0008) // SCANCODE
	if t.ext {
		f |= 1
	}
	if !baixo {
		f |= 2
	}
	// O Windows deduz o código virtual pelo scan code; o Wine precisa dele pronto.
	sc := uintptr(t.scan)
	if t.ext {
		sc |= 0xE000
	}
	vk, _, _ := pMapaTecla.Call(sc, 3)
	in := inTecla{tipo: 1, vk: uint16(vk), scan: t.scan, flags: f}
	pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func abrirNavegador(u string) error {
	alvo, err := syscall.UTF16PtrFromString(u)
	if err != nil {
		return err
	}
	r, _, _ := pShellExec.Call(0, uintptr(unsafe.Pointer(w16("open"))), uintptr(unsafe.Pointer(alvo)), 0, 0, 1)
	if int(r) <= 32 {
		return fmt.Errorf("o Windows não abriu o navegador padrão (ShellExecute %d)", int(r))
	}
	return nil
}

// navegadorApp devolve um navegador da família do Chrome para abrir o chat como
// janela própria (sem abas nem barra de endereço). Primeiro tenta o navegador padrão;
// se ele não for Chromium (ex.: Firefox), procura o Edge — que vem em todo Windows —
// ou o Chrome/Brave nos lugares de instalação de sempre. Assim o chat nunca cai como
// "mais uma aba" no navegador da pessoa.
func navegadorApp() string {
	if p := navegadorPadraoChromium(); p != "" {
		return p
	}
	for _, v := range []string{"ProgramFiles(x86)", "ProgramFiles", "LocalAppData"} {
		d := os.Getenv(v)
		if d == "" {
			continue
		}
		for _, rel := range []string{
			`Microsoft\Edge\Application\msedge.exe`,
			`Google\Chrome\Application\chrome.exe`,
			`BraveSoftware\Brave-Browser\Application\brave.exe`,
		} {
			p := filepath.Join(d, rel)
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

// navegadorPadraoChromium devolve o navegador padrão, se for da família do Chrome.
func navegadorPadraoChromium() string {
	id, _, err := regLer(`Software\Microsoft\Windows\Shell\Associations\UrlAssociations\http\UserChoice`, "ProgId")
	if err != nil {
		return ""
	}
	cmd, _, err := regLerDe(syscall.HKEY_CLASSES_ROOT, id+`\shell\open\command`, "")
	if err != nil {
		return ""
	}
	p := cmd
	if strings.HasPrefix(cmd, `"`) {
		p, _, _ = strings.Cut(cmd[1:], `"`)
	} else if i := strings.Index(strings.ToLower(cmd), ".exe"); i > 0 {
		p = cmd[:i+4]
	}
	if _, err := os.Stat(p); err != nil || !deChromium(p) {
		return ""
	}
	return p
}

var (
	pAchaJan    = user32.NewProc("FindWindowExW")
	pTituloJan  = user32.NewProc("GetWindowTextW")
	pPegaEstilo = user32.NewProc("GetWindowLongW")
	pPoeEstilo  = user32.NewProc("SetWindowLongW")
)

// conversasAbertas acha as janelas do chat. O título pode vir com a contagem na frente.
// classeApp: no Windows a janela --app já usa o favicon como ícone, então não
// precisa de bandeira extra.
func classeApp(bool) []string { return nil }

func conversasAbertas() map[uintptr]bool {
	r := map[uintptr]bool{}
	var h uintptr
	for i := 0; i < 5000; i++ {
		if h, _, _ = pAchaJan.Call(0, h, 0, 0); h == 0 {
			break
		}
		var t [128]uint16
		if n, _, _ := pTituloJan.Call(h, uintptr(unsafe.Pointer(&t[0])), uintptr(len(t))); n > 0 && strings.Contains(syscall.UTF16ToString(t[:n]), tituloConversa) {
			r[h] = true
		}
	}
	return r
}

// soFechar deixa a janela só com o botão de fechar: tira minimizar e maximizar.
// GWL_STYLE = -16; remove WS_MINIMIZEBOX|WS_MAXIMIZEBOX e redesenha a moldura.
func soFechar(h uintptr) {
	const gwlStyle = ^uintptr(15) // -16
	const wsMin, wsMax = 0x00020000, 0x00010000
	est, _, _ := pPegaEstilo.Call(h, gwlStyle)
	if est == 0 {
		return
	}
	pPoeEstilo.Call(h, gwlStyle, est&^uintptr(wsMin|wsMax))
	// SWP_NOSIZE|NOMOVE|NOZORDER|FRAMECHANGED: aplica a moldura nova sem mexer no resto
	pPosJanela.Call(h, 0, 0, 0, 0, 0, 0x1|0x2|0x4|0x20)
}

// arrumarConversa põe a janela nova do chat no canto e na frente, assim que ela abrir.
func arrumarConversa(antes map[uintptr]bool) {
	go func() {
		for i := 0; i < 60; i++ {
			time.Sleep(100 * time.Millisecond)
			var h uintptr
			for x := range conversasAbertas() {
				if !antes[x] {
					h = x
				}
			}
			if h == 0 {
				continue
			}
			soFechar(h) // janela do chat: só o botão de fechar, sem minimizar nem maximizar
			mon, _, _ := pMonDe.Call(0, 1)
			var p [2]int32
			if pCursor.Call(uintptr(unsafe.Pointer(&p))); true {
				mon, _, _ = pMonDe.Call(uintptr(uint32(p[0]))|uintptr(uint32(p[1]))<<32, 1)
			}
			m, esc := areaUtil(mon)
			w, a := int32(420*esc), int32(640*esc)
			w, a = min(w, m.r-m.l), min(a, m.b-m.t)
			folga := int32(16 * esc)
			pPosJanela.Call(h, 0, uintptr(m.r-w-folga), uintptr(m.b-a-folga), uintptr(w), uintptr(a), 0x40)
			pFrente.Call(h)
			return
		}
	}()
}

func sistemaDetalhado() string {
	var b [284]byte // OSVERSIONINFOEXW
	*(*uint32)(unsafe.Pointer(&b[0])) = uint32(len(b))
	if r, _, _ := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion").Call(uintptr(unsafe.Pointer(&b[0]))); r != 0 {
		return "Windows"
	}
	maior, build := *(*uint32)(unsafe.Pointer(&b[4])), *(*uint32)(unsafe.Pointer(&b[12]))
	switch {
	case b[282] != 1 && b[282] != 0:
		return fmt.Sprintf("Windows Server (%d)", build)
	case build >= 22000:
		return "Windows 11"
	case maior == 10:
		return "Windows 10"
	}
	return "Windows"
}
