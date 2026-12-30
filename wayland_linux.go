package main

import (
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Cliente Wayland mínimo, direto no protocolo. Usa as extensões wlr
// (screencopy, virtual-pointer, virtual-keyboard), que Hyprland, Sway e
// outros compositores do tipo wlroots oferecem.

//go:embed dados/br.xkb
var mapaBR []byte

type wlMsg struct {
	obj uint32
	op  uint16
	b   []byte
}

func (m *wlMsg) u32() uint32 {
	if len(m.b) < 4 {
		return 0
	}
	v := binary.LittleEndian.Uint32(m.b)
	m.b = m.b[4:]
	return v
}

func (m *wlMsg) str() string {
	n := int(m.u32())
	t := (n + 3) &^ 3
	if n == 0 || t > len(m.b) {
		return ""
	}
	s := string(m.b[:n-1])
	m.b = m.b[t:]
	return s
}

type global struct {
	nome, versao uint32
}

type saida struct {
	id   uint32
	nome string
	w, h int
	esc  int
}

type wl struct {
	c       *net.UnixConn
	idMu    sync.Mutex
	prox    uint32
	livres  []uint32 // números que o compositor devolveu
	buf     []byte
	fds     []int
	globais map[string]global
	saidas  []*saida
	wmu     sync.Mutex
	outro   func(*wlMsg) // eventos que não são do registro
}

func conectarWl() (*wl, error) {
	p := os.Getenv("WAYLAND_DISPLAY")
	if !filepath.IsAbs(p) {
		p = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), p)
	}
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: p, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("não consegui falar com o Wayland: %w", err)
	}
	w := &wl{c: c, prox: 2, globais: map[string]global{}}
	reg := w.novo()
	var lista []uint32
	var verSaida uint32
	w.outro = func(m *wlMsg) {
		if m.obj == reg && m.op == 0 {
			n, i, v := m.u32(), m.str(), m.u32()
			if i == "wl_output" {
				lista = append(lista, n)
				verSaida = v
			} else {
				w.globais[i] = global{n, v}
			}
		}
	}
	w.enviar(1, 1, reg)
	if err := w.volta(); err != nil {
		c.Close()
		return nil, err
	}
	porID := map[uint32]*saida{}
	for i, n := range lista {
		s := &saida{id: w.novo(), nome: fmt.Sprintf("Monitor %d", i+1), esc: 1}
		w.ligar(reg, n, "wl_output", min(verSaida, 4), s.id)
		w.saidas = append(w.saidas, s)
		porID[s.id] = s
	}
	w.outro = func(m *wlMsg) {
		s := porID[m.obj]
		if s == nil {
			return
		}
		switch m.op {
		case 1: // mode
			if m.u32()&1 != 0 {
				s.w, s.h = int(m.u32()), int(m.u32())
			}
		case 3:
			s.esc = max(1, int(m.u32()))
		case 4:
			s.nome = m.str()
		}
	}
	if err := w.volta(); err != nil {
		c.Close()
		return nil, err
	}
	w.outro = nil
	return w, nil
}

// novo dá um número para um objeto. Reaproveita os devolvidos: uma sessão longa
// cria milhões de quadros, e a tabela do compositor cresceria sem parar.
func (w *wl) novo() uint32 {
	w.idMu.Lock()
	defer w.idMu.Unlock()
	if n := len(w.livres); n > 0 {
		i := w.livres[n-1]
		w.livres = w.livres[:n-1]
		return i
	}
	w.prox++
	return w.prox - 1
}

func (w *wl) enviarFD(obj uint32, op uint16, fd int, args ...interface{}) error {
	b := make([]byte, 8)
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			b = binary.LittleEndian.AppendUint32(b, v)
		case int:
			b = binary.LittleEndian.AppendUint32(b, uint32(int32(v)))
		case string:
			b = binary.LittleEndian.AppendUint32(b, uint32(len(v)+1))
			b = append(b, v...)
			b = append(b, 0)
			for len(b)%4 != 0 {
				b = append(b, 0)
			}
		default:
			panic("argumento")
		}
	}
	binary.LittleEndian.PutUint32(b, obj)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b))<<16|uint32(op))
	var oob []byte
	if fd >= 0 {
		oob = syscall.UnixRights(fd)
	}
	w.wmu.Lock()
	defer w.wmu.Unlock()
	_, _, err := w.c.WriteMsgUnix(b, oob, nil)
	return err
}

func (w *wl) enviar(obj uint32, op uint16, args ...interface{}) error {
	return w.enviarFD(obj, op, -1, args...)
}

func (w *wl) ligar(reg, nome uint32, iface string, ver, id uint32) {
	w.enviar(reg, 0, nome, iface, ver, id)
}

// global liga um serviço do compositor; devolve id 0 se não existir.
func (w *wl) global(iface string, max uint32) (uint32, uint32) {
	g, ok := w.globais[iface]
	if !ok {
		return 0, 0
	}
	id := w.novo()
	v := min(g.versao, max)
	w.ligar(2, g.nome, iface, v, id)
	return id, v
}

func (w *wl) ler() (*wlMsg, error) {
	for {
		if len(w.buf) >= 8 {
			t := binary.LittleEndian.Uint32(w.buf[4:])
			n := int(t >> 16)
			if n < 8 {
				return nil, errors.New("mensagem Wayland inválida")
			}
			if len(w.buf) >= n {
				m := &wlMsg{binary.LittleEndian.Uint32(w.buf), uint16(t), append([]byte(nil), w.buf[8:n]...)}
				w.buf = w.buf[n:]
				if m.obj == 1 && m.op == 0 {
					o, c := m.u32(), m.u32()
					return nil, fmt.Errorf("erro do Wayland (objeto %d, código %d): %s", o, c, m.str())
				}
				if m.obj == 1 && m.op == 1 {
					w.idMu.Lock()
					w.livres = append(w.livres, m.u32())
					w.idMu.Unlock()
					continue
				}
				return m, nil
			}
		}
		b, oob := make([]byte, 16384), make([]byte, 256)
		n, on, _, _, err := w.c.ReadMsgUnix(b, oob)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, errors.New("o Wayland fechou a conexão")
		}
		if on > 0 {
			if cs, err := syscall.ParseSocketControlMessage(oob[:on]); err == nil {
				for i := range cs {
					if f, err := syscall.ParseUnixRights(&cs[i]); err == nil {
						w.fds = append(w.fds, f...)
					}
				}
			}
		}
		w.buf = append(w.buf, b[:n]...)
	}
}

func (w *wl) pegarFD() int {
	if len(w.fds) == 0 {
		return -1
	}
	f := w.fds[0]
	w.fds = w.fds[1:]
	return f
}

// volta espera o compositor processar tudo o que foi enviado.
func (w *wl) volta() error {
	cb := w.novo()
	if err := w.enviar(1, 0, cb); err != nil {
		return err
	}
	w.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer w.c.SetReadDeadline(time.Time{})
	for {
		m, err := w.ler()
		if err != nil {
			return err
		}
		if m.obj == cb {
			return nil
		}
		if w.outro != nil && m.obj != 1 {
			w.outro(m)
		}
	}
}

func (w *wl) saida(i int) *saida {
	if i < 0 || i >= len(w.saidas) {
		i = 0
	}
	return w.saidas[i]
}

const semWlr = "este ambiente Wayland não libera %s para apps comuns (é o caso de GNOME e KDE). Use Hyprland, Sway ou uma sessão X11"

// ---------- captura ----------

type capWl struct {
	w               *wl
	shm, mgr, ver   uint32
	fd              int
	mem             []byte
	pool, bufer     uint32
	fmt, bw, bh, st int
}

func novaCapWl() (Captura, error) {
	w, err := conectarWl()
	if err != nil {
		return nil, err
	}
	c := &capWl{w: w, fd: -1}
	c.shm, _ = w.global("wl_shm", 1)
	c.mgr, c.ver = w.global("zwlr_screencopy_manager_v1", 3)
	if c.mgr == 0 || c.shm == 0 {
		w.c.Close()
		return nil, fmt.Errorf(semWlr, "a captura de tela")
	}
	if len(w.saidas) == 0 {
		w.c.Close()
		return nil, errors.New("nenhum monitor ligado")
	}
	if err := w.volta(); err != nil {
		w.c.Close()
		return nil, err
	}
	return c, nil
}

func (c *capWl) Monitores() []Monitor {
	var r []Monitor
	for _, s := range c.w.saidas {
		r = append(r, Monitor{s.nome, s.w, s.h})
	}
	return r
}

// Cursor: o Wayland não conta a forma do ponteiro para outros programas.
func (c *capWl) Cursor() string { return "" }

func (c *capWl) Fechar() {
	c.w.c.Close()
	if c.mem != nil {
		syscall.Munmap(c.mem)
		c.mem = nil
	}
	if c.fd >= 0 {
		syscall.Close(c.fd)
		c.fd = -1
	}
}

func (c *capWl) preparar(f, w, h, st int) error {
	if c.bufer != 0 && c.fmt == f && c.bw == w && c.bh == h && c.st == st {
		return nil
	}
	if w <= 0 || h <= 0 || st < w*3 || st > 1<<17 || h > 1<<15 {
		return errors.New("tamanho de tela inválido")
	}
	if c.bufer != 0 {
		c.w.enviar(c.bufer, 0)
		c.w.enviar(c.pool, 1)
		syscall.Munmap(c.mem)
		syscall.Close(c.fd)
		c.mem, c.fd, c.bufer = nil, -1, 0
	}
	fd, err := unix.MemfdCreate("rifty", unix.MFD_CLOEXEC)
	if err != nil {
		return err
	}
	c.fd = fd
	if err := syscall.Ftruncate(fd, int64(st*h)); err != nil {
		return err
	}
	if c.mem, err = syscall.Mmap(fd, 0, st*h, syscall.PROT_READ, syscall.MAP_SHARED); err != nil {
		return err
	}
	c.pool, c.bufer = c.w.novo(), c.w.novo()
	c.w.enviarFD(c.shm, 0, fd, c.pool, st*h)
	c.w.enviar(c.pool, 0, c.bufer, 0, w, h, st, uint32(f))
	c.fmt, c.bw, c.bh, c.st = f, w, h, st
	return nil
}

func (c *capWl) Capturar(i int, q *Quadro) error {
	fr := c.w.novo()
	if err := c.w.enviar(c.mgr, 0, fr, 0, c.w.saida(i).id); err != nil {
		return err
	}
	c.w.c.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	defer c.w.c.SetReadDeadline(time.Time{})
	inverter, temBuf := false, false
	copiar := func() error { return c.w.enviar(fr, 0, c.bufer) }
	for {
		m, err := c.w.ler()
		if err != nil {
			return err
		}
		if m.obj != fr {
			continue
		}
		switch m.op {
		case 0:
			f, w, h, st := m.u32(), m.u32(), m.u32(), m.u32()
			if temBuf {
				continue
			}
			if err := c.preparar(int(f), int(w), int(h), int(st)); err != nil {
				return err
			}
			temBuf = true
			if c.ver < 3 {
				copiar()
			}
		case 6:
			if !temBuf {
				return errors.New("o compositor não ofereceu captura em memória")
			}
			copiar()
		case 1:
			inverter = m.u32()&1 != 0
		case 3:
			c.w.enviar(fr, 1)
			return errTemporario
		case 2:
			c.w.enviar(fr, 1)
			return c.converter(q, inverter)
		}
	}
}

var errTemporario = errors.New("captura falhou, tentando de novo")

func (c *capWl) converter(q *Quadro, inv bool) error {
	if f := uint32(c.fmt); f <= 1 && !inv { // ARGB/XRGB8888, o caso comum: nada a converter
		q.usar(c.mem, c.bw, c.bh, c.st)
		return nil
	}
	q.ajustar(c.bw, c.bh)
	bgr := func(k []byte) (r, g, b byte) { return k[2], k[1], k[0] }
	passo := 4
	switch uint32(c.fmt) {
	case 0, 1:
	case 0x34324258, 0x34324241: // XBGR/ABGR8888
		bgr = func(k []byte) (r, g, b byte) { return k[0], k[1], k[2] }
	case 0x30335258, 0x30335241: // XRGB/ARGB2101010 (10 bits)
		bgr = func(k []byte) (r, g, b byte) {
			v := binary.LittleEndian.Uint32(k)
			return byte(v >> 22), byte(v >> 12), byte(v >> 2)
		}
	case 0x30334258, 0x30334241: // XBGR/ABGR2101010
		bgr = func(k []byte) (r, g, b byte) {
			v := binary.LittleEndian.Uint32(k)
			return byte(v >> 2), byte(v >> 12), byte(v >> 22)
		}
	case 0x34324752: // RGB888
		passo = 3
	case 0x34324742: // BGR888
		passo = 3
		bgr = func(k []byte) (r, g, b byte) { return k[0], k[1], k[2] }
	default:
		return fmt.Errorf("formato de tela %#x não suportado", c.fmt)
	}
	faixas(c.bh, func(a, b int) {
		for y := a; y < b; y++ {
			sy := y
			if inv {
				sy = c.bh - 1 - y
			}
			l := c.mem[sy*c.st:]
			d := q.Pix[y*c.bw*4:]
			for x := 0; x < c.bw; x++ {
				d[x*4], d[x*4+1], d[x*4+2] = bgr(l[x*passo : x*passo+passo : x*passo+passo])
				d[x*4+3] = 255
			}
		}
	})
	return nil
}

// ---------- controle ----------

type entWl struct {
	w       *wl
	pmgr    uint32
	assento uint32
	pver    uint32
	ptrs    map[int]uint32
	atual   uint32
	kbd     uint32
	mods    uint32
	trava   uint32
	ini     time.Time
}

func novaEntWl() (Entrada, error) {
	w, err := conectarWl()
	if err != nil {
		return nil, err
	}
	e := &entWl{w: w, ptrs: map[int]uint32{}, ini: time.Now()}
	falha := func(err error) (Entrada, error) { w.c.Close(); return nil, err }
	e.assento, _ = w.global("wl_seat", 1)
	e.pmgr, e.pver = w.global("zwlr_virtual_pointer_manager_v1", 2)
	kmgr, _ := w.global("zwp_virtual_keyboard_manager_v1", 1)
	if e.pmgr == 0 || kmgr == 0 || e.assento == 0 || len(w.saidas) == 0 {
		return falha(fmt.Errorf(semWlr, "o controle de mouse e teclado"))
	}
	caps := uint32(0)
	w.outro = func(m *wlMsg) {
		if m.obj == e.assento && m.op == 0 {
			caps = m.u32()
		}
	}
	if err := w.volta(); err != nil {
		return falha(err)
	}
	// usa o mesmo layout de teclado que o PC já está usando
	mapa, tam := -1, uint32(0)
	if caps&2 != 0 {
		kb := w.novo()
		w.enviar(e.assento, 1, kb)
		w.outro = func(m *wlMsg) {
			if m.obj == kb && m.op == 0 {
				f, n := m.u32(), m.u32()
				fd := w.pegarFD()
				if f == 1 && fd >= 0 && mapa < 0 {
					mapa, tam = fd, n
				} else if fd >= 0 {
					syscall.Close(fd)
				}
			}
		}
		if err := w.volta(); err != nil {
			return falha(err)
		}
	}
	w.outro = nil
	if mapa < 0 {
		fd, err := unix.MemfdCreate("rifty-teclado", unix.MFD_CLOEXEC)
		if err != nil {
			return falha(err)
		}
		b := append(append([]byte(nil), mapaBR...), 0)
		syscall.Write(fd, b)
		mapa, tam = fd, uint32(len(b))
	}
	e.kbd = w.novo()
	w.enviar(kmgr, 0, e.assento, e.kbd)
	w.enviarFD(e.kbd, 0, mapa, uint32(1), tam)
	syscall.Close(mapa)
	e.ponteiro(0)
	if err := w.volta(); err != nil {
		return falha(err)
	}
	// daqui em diante só escrevemos; esta rotina descarta eventos
	go func() {
		for {
			if _, err := w.ler(); err != nil {
				return
			}
			for fd := w.pegarFD(); fd >= 0; fd = w.pegarFD() {
				syscall.Close(fd)
			}
		}
	}()
	return e, nil
}

func (e *entWl) ponteiro(i int) uint32 {
	if i < 0 || i >= len(e.w.saidas) {
		i = 0
	}
	p := e.ptrs[i]
	if p == 0 {
		p = e.w.novo()
		if e.pver >= 2 {
			e.w.enviar(e.pmgr, 2, e.assento, e.w.saidas[i].id, p)
		} else {
			e.w.enviar(e.pmgr, 0, e.assento, p)
		}
		e.ptrs[i] = p
	}
	e.atual = p
	return p
}

func (e *entWl) t() uint32 { return uint32(time.Since(e.ini).Milliseconds()) }

func b01(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

func (e *entWl) Mover(i int, x, y uint16) {
	p := e.ponteiro(i)
	e.w.enviar(p, 1, e.t(), uint32(x), uint32(y), uint32(65535), uint32(65535))
	e.w.enviar(p, 4)
}

// MoverVirtual no Wayland mira a saída primária (um ponteiro virtual é por saída;
// cobrir várias saídas de uma vez ainda não dá). Serve ao cliente de uma tela só.
func (e *entWl) MoverVirtual(x, y uint16) { e.Mover(0, x, y) }

func (e *entWl) Botao(b int, baixo bool) {
	cod := []uint32{0x110, 0x112, 0x111}[b]
	e.w.enviar(e.atual, 2, e.t(), cod, b01(baixo))
	e.w.enviar(e.atual, 4)
}

func (e *entWl) Roda(dx, dy int) {
	for eixo, n := range []int{dy, dx} {
		if n != 0 {
			e.w.enviar(e.atual, 5, uint32(0))
			e.w.enviar(e.atual, 7, e.t(), uint32(eixo), n*15*256, n)
		}
	}
	e.w.enviar(e.atual, 4)
}

func (e *entWl) Tecla(t tecla, baixo bool) {
	e.w.enviar(e.kbd, 1, e.t(), t.evdev, b01(baixo))
	// o teclado virtual precisa informar os modificadores
	bit := map[uint32]uint32{42: 1, 54: 1, 29: 4, 97: 4, 56: 8, 125: 64, 126: 64, 100: 128}[t.evdev]
	switch {
	case bit != 0 && baixo:
		e.mods |= bit
	case bit != 0:
		e.mods &^= bit
	case t.evdev == 58 && baixo:
		e.trava ^= 2
	case t.evdev == 69 && baixo:
		e.trava ^= 16
	default:
		return
	}
	e.w.enviar(e.kbd, 2, e.mods, uint32(0), e.trava, uint32(0))
}

func (e *entWl) Fechar() {
	// não deixa Caps/Num do teclado virtual presos
	e.w.enviar(e.kbd, 2, uint32(0), uint32(0), uint32(0), uint32(0))
	e.w.c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	time.Sleep(50 * time.Millisecond)
	e.w.c.Close()
}
