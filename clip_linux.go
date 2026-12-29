package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/xgb"
	"github.com/BurntSushi/xgb/xfixes"
	"github.com/BurntSushi/xgb/xproto"
	"golang.org/x/sys/unix"
)

func novaAreaTransf() (areaTransf, error) {
	acharTela()
	if noWayland() {
		return novoClipWl()
	}
	return novoClipX()
}

const (
	mimeGnome  = "x-special/gnome-copied-files"
	mimeURI    = "text/uri-list"
	mimeOculto = "x-kde-passwordManagerHint"
)

// formatos em que oferecemos um conteúdo, e os bytes de cada um.
func formatos(c conteudo) ([]string, map[string][]byte) {
	switch c.tipo {
	case "texto":
		o := []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "STRING", "TEXT"}
		m := map[string][]byte{}
		for _, f := range o {
			m[f] = c.dados
		}
		return o, m
	case "imagem":
		return []string{"image/png"}, map[string][]byte{"image/png": c.dados}
	case "arquivos":
		u := paraURIs(c.lista)
		g := "copy\n" + strings.TrimRight(strings.ReplaceAll(u, "\r", ""), "\n")
		return []string{mimeURI, mimeGnome, "text/plain;charset=utf-8", "UTF8_STRING", "text/plain"}, map[string][]byte{
			mimeURI: []byte(u), mimeGnome: []byte(g), "text/plain;charset=utf-8": []byte(strings.Join(c.lista, "\n")),
			"UTF8_STRING": []byte(strings.Join(c.lista, "\n")), "text/plain": []byte(strings.Join(c.lista, "\n"))}
	}
	return nil, nil
}

// escolher lê, entre os formatos oferecidos, o mais completo.
func escolher(tem []string, ler func(string) ([]byte, error)) (conteudo, error) {
	h := map[string]bool{}
	for _, t := range tem {
		h[t] = true
	}
	oculto := h[mimeOculto]
	for _, f := range []string{mimeGnome, mimeURI} {
		if h[f] {
			b, err := ler(f)
			if err != nil {
				return conteudo{}, err
			}
			if l := deURIs(string(b)); len(l) > 0 {
				return conteudo{tipo: "arquivos", lista: l}, nil
			}
		}
	}
	// editores oferecem texto e imagem juntos: o texto ganha
	for _, f := range []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "STRING"} {
		if h[f] {
			b, err := ler(f)
			if err != nil {
				return conteudo{}, err
			}
			if len(b) > 0 {
				return conteudo{tipo: "texto", dados: b, oculto: oculto}, nil
			}
		}
	}
	if h["image/png"] {
		b, err := ler("image/png")
		if err != nil {
			return conteudo{}, err
		}
		if len(b) > 0 {
			return conteudo{tipo: "imagem", dados: b}, nil
		}
	}
	return conteudo{}, errVazia
}

// ---------- Wayland: ext-data-control ou wlr-data-control ----------

type clipWl struct {
	w     *wl
	mu    sync.Mutex
	mgr   uint32
	disp  uint32
	ofer  map[uint32][]string // oferta -> formatos
	atual uint32
	fonte uint32 // != 0: o conteúdo atual é nosso
	meu   conteudo
	bytes map[string][]byte
	muda  chan struct{}
	viva  bool
	ini   bool
}

func novoClipWl() (areaTransf, error) {
	w, err := conectarWl()
	if err != nil {
		return nil, err
	}
	c := &clipWl{w: w, ofer: map[uint32][]string{}, muda: make(chan struct{}, 1), viva: true}
	seat, _ := w.global("wl_seat", 1)
	if c.mgr, _ = w.global("ext_data_control_manager_v1", 1); c.mgr == 0 {
		c.mgr, _ = w.global("zwlr_data_control_manager_v1", 1)
	}
	if c.mgr == 0 || seat == 0 {
		w.c.Close()
		return nil, errors.New("este ambiente Wayland não libera a área de transferência para apps")
	}
	c.disp = w.novo()
	w.enviar(c.mgr, 1, c.disp, seat)
	w.outro = c.evento
	if err := w.volta(); err != nil {
		w.c.Close()
		return nil, err
	}
	c.ini = true
	go func() {
		for {
			m, err := w.ler()
			if err != nil {
				c.mu.Lock()
				c.viva = false
				c.mu.Unlock()
				w.c.Close()
				return
			}
			c.evento(m)
		}
	}()
	return c, nil
}

func (c *clipWl) Viva() bool             { c.mu.Lock(); defer c.mu.Unlock(); return c.viva }
func (c *clipWl) Mudou() <-chan struct{} { return c.muda }

func (c *clipWl) evento(m *wlMsg) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case m.obj == c.disp:
		switch m.op {
		case 0: // data_offer
			c.ofer[m.u32()] = []string{}
		case 1: // selection
			n := m.u32()
			for id := range c.ofer { // as ofertas antigas não servem mais
				if id != n {
					c.w.enviar(id, 1)
					delete(c.ofer, id)
				}
			}
			c.atual = n
			if c.ini && c.fonte == 0 {
				select {
				case c.muda <- struct{}{}:
				default:
				}
			}
		case 2:
			c.viva = false
		}
	case m.obj == c.fonte && c.fonte != 0:
		switch m.op {
		case 0: // alguém está colando o que é nosso
			mime := m.str()
			fd := c.w.pegarFD()
			if fd < 0 {
				return
			}
			b := c.bytes[mime]
			go func() {
				unix.SetNonblock(fd, true)
				f := os.NewFile(uintptr(fd), "colar")
				f.SetWriteDeadline(time.Now().Add(20 * time.Second))
				f.Write(b)
				f.Close()
			}()
		case 1: // outro programa copiou algo
			c.w.enviar(c.fonte, 1)
			c.fonte, c.bytes, c.meu = 0, nil, conteudo{}
			if c.ini {
				select {
				case c.muda <- struct{}{}:
				default:
				}
			}
		}
	case c.ofer[m.obj] != nil && m.op == 0:
		if l := c.ofer[m.obj]; len(l) < 200 {
			c.ofer[m.obj] = append(l, m.str())
		}
	}
}

func (c *clipWl) Ler() (conteudo, error) {
	c.mu.Lock()
	if c.fonte != 0 {
		m := c.meu
		c.mu.Unlock()
		return m, nil
	}
	id := c.atual
	tem := append([]string(nil), c.ofer[id]...)
	c.mu.Unlock()
	if id == 0 {
		return conteudo{}, errVazia
	}
	return escolher(tem, func(mime string) ([]byte, error) {
		var p [2]int
		if err := unix.Pipe2(p[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
			return nil, err
		}
		c.mu.Lock()
		ok := c.atual == id
		if ok {
			// a ponta de escrita vai para outro programa: precisa ser bloqueante
			unix.SetNonblock(p[1], false)
			c.w.enviarFD(id, 0, p[1], mime)
		}
		c.mu.Unlock()
		unix.Close(p[1])
		r := os.NewFile(uintptr(p[0]), "ler")
		defer r.Close()
		if !ok {
			return nil, errVazia
		}
		r.SetReadDeadline(time.Now().Add(2500 * time.Millisecond))
		b, err := io.ReadAll(io.LimitReader(r, maxImagem+1))
		if err == nil && len(b) > maxImagem {
			err = errors.New("o que foi copiado é grande demais")
		}
		return b, err
	})
}

func (c *clipWl) Escrever(t conteudo) error {
	o, b := formatos(t)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.viva {
		return errors.New("a sessão gráfica foi encerrada")
	}
	s := c.w.novo()
	c.w.enviar(c.mgr, 0, s)
	for _, f := range o {
		c.w.enviar(s, 0, f)
	}
	velha := c.fonte
	c.fonte, c.meu, c.bytes = s, t, b
	err := c.w.enviar(c.disp, 0, s)
	if velha != 0 {
		c.w.enviar(velha, 1)
	}
	return err
}

// ---------- X11 ----------

type clipX struct {
	c     *xgb.Conn
	jan   xproto.Window
	mu    sync.Mutex
	at    map[string]xproto.Atom
	nomes map[xproto.Atom]string
	dono  bool
	meu   conteudo
	ordem []string
	bytes map[string][]byte
	muda  chan struct{}
	viva  bool

	lerMu  sync.Mutex
	chegou chan xproto.SelectionNotifyEvent
	prop   chan struct{} // nova parte (INCR)
	envios map[xproto.Atom]map[xproto.Window]*[]byte
}

const parteX = 200 << 10

func novoClipX() (areaTransf, error) {
	x, s, err := conectarX()
	if err != nil {
		return nil, err
	}
	if err := xfixes.Init(x); err != nil {
		x.Close()
		return nil, err
	}
	xfixes.QueryVersion(x, 5, 0).Reply()
	w, err := xproto.NewWindowId(x)
	if err != nil {
		x.Close()
		return nil, err
	}
	xproto.CreateWindow(x, s.RootDepth, w, s.Root, 0, 0, 1, 1, 0, xproto.WindowClassInputOutput, s.RootVisual,
		xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange})
	c := &clipX{c: x, jan: w, at: map[string]xproto.Atom{}, nomes: map[xproto.Atom]string{}, muda: make(chan struct{}, 1), viva: true,
		chegou: make(chan xproto.SelectionNotifyEvent, 4), prop: make(chan struct{}, 64), envios: map[xproto.Atom]map[xproto.Window]*[]byte{}}
	xfixes.SelectSelectionInput(x, w, c.atomo("CLIPBOARD"), xfixes.SelectionEventMaskSetSelectionOwner)
	if _, err := xproto.GetInputFocus(x).Reply(); err != nil {
		x.Close()
		return nil, err
	}
	go c.eventos()
	return c, nil
}

func (c *clipX) atomo(n string) xproto.Atom {
	c.mu.Lock()
	a, ok := c.at[n]
	c.mu.Unlock()
	if ok {
		return a
	}
	r, err := xproto.InternAtom(c.c, false, uint16(len(n)), n).Reply()
	if err != nil {
		return 0
	}
	c.mu.Lock()
	c.at[n], c.nomes[r.Atom] = r.Atom, n
	c.mu.Unlock()
	return r.Atom
}

func (c *clipX) nome(a xproto.Atom) string {
	c.mu.Lock()
	n, ok := c.nomes[a]
	c.mu.Unlock()
	if ok {
		return n
	}
	r, err := xproto.GetAtomName(c.c, a).Reply()
	if err != nil {
		return ""
	}
	c.mu.Lock()
	c.nomes[a], c.at[r.Name] = r.Name, a
	c.mu.Unlock()
	return r.Name
}

func (c *clipX) Viva() bool             { c.mu.Lock(); defer c.mu.Unlock(); return c.viva }
func (c *clipX) Mudou() <-chan struct{} { return c.muda }

func (c *clipX) eventos() {
	for {
		e, err := c.c.WaitForEvent()
		if e == nil && err == nil {
			c.mu.Lock()
			c.viva = false
			c.mu.Unlock()
			return
		}
		switch e := e.(type) {
		case xfixes.SelectionNotifyEvent:
			if e.Owner != c.jan {
				c.mu.Lock()
				c.dono, c.meu, c.bytes = false, conteudo{}, nil
				c.mu.Unlock()
				select {
				case c.muda <- struct{}{}:
				default:
				}
			}
		case xproto.SelectionNotifyEvent:
			select {
			case c.chegou <- e:
			default:
			}
		case xproto.PropertyNotifyEvent:
			if e.Window == c.jan {
				if e.State == xproto.PropertyNewValue {
					select {
					case c.prop <- struct{}{}:
					default:
					}
				}
			} else if e.State == xproto.PropertyDelete {
				c.parte(e.Window, e.Atom)
			}
		case xproto.SelectionRequestEvent:
			go c.entregar(e)
		}
	}
}

// parte manda o próximo pedaço de um conteúdo grande (protocolo INCR).
func (c *clipX) parte(w xproto.Window, p xproto.Atom) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.envios[p][w]
	if r == nil {
		return
	}
	n := min(parteX, len(*r))
	xproto.ChangeProperty(c.c, xproto.PropModeReplace, w, p, c.at["UTF8_STRING"], 8, uint32(n), (*r)[:n])
	*r = (*r)[n:]
	if n == 0 {
		delete(c.envios[p], w)
	}
}

func (c *clipX) entregar(e xproto.SelectionRequestEvent) {
	p := e.Property
	if p == 0 {
		p = e.Target
	}
	alvo := c.nome(e.Target)
	incr, tg, at := c.atomo("INCR"), c.atomo("TARGETS"), c.atomo("ATOM")
	c.atomo("UTF8_STRING")
	c.mu.Lock()
	dono, ordem, b := c.dono, c.ordem, c.bytes[alvo]
	c.mu.Unlock()
	switch {
	case !dono:
		p = 0
	case e.Target == tg:
		var l []byte
		for _, f := range append([]string{"TARGETS"}, ordem...) {
			a := c.atomo(f)
			l = append(l, byte(a), byte(a>>8), byte(a>>16), byte(a>>24))
		}
		xproto.ChangeProperty(c.c, xproto.PropModeReplace, e.Requestor, p, at, 32, uint32(len(l)/4), l)
	case b == nil:
		p = 0
	case len(b) <= parteX:
		xproto.ChangeProperty(c.c, xproto.PropModeReplace, e.Requestor, p, e.Target, 8, uint32(len(b)), b)
	default:
		xproto.ChangeWindowAttributes(c.c, e.Requestor, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange})
		r := b
		c.mu.Lock()
		if c.envios[p] == nil {
			c.envios[p] = map[xproto.Window]*[]byte{}
		}
		c.envios[p][e.Requestor] = &r
		c.mu.Unlock()
		n := uint32(len(b))
		xproto.ChangeProperty(c.c, xproto.PropModeReplace, e.Requestor, p, incr, 32, 1, []byte{byte(n), byte(n >> 8), byte(n >> 16), byte(n >> 24)})
	}
	ev := xproto.SelectionNotifyEvent{Time: e.Time, Requestor: e.Requestor, Selection: e.Selection, Target: e.Target, Property: p}
	xproto.SendEvent(c.c, false, e.Requestor, 0, string(ev.Bytes()))
}

func (c *clipX) pedir(alvo string) ([]byte, xproto.Atom, error) {
	p := c.atomo("RIFTY_COLAR")
	incr := c.atomo("INCR")
	a := c.atomo(alvo)
	for len(c.chegou) > 0 {
		<-c.chegou
	}
	xproto.DeleteProperty(c.c, c.jan, p)
	xproto.ConvertSelection(c.c, c.jan, c.atomo("CLIPBOARD"), a, p, xproto.TimeCurrentTime)
	fim := time.After(2500 * time.Millisecond)
	select {
	case e := <-c.chegou:
		if e.Property == 0 {
			return nil, 0, errVazia
		}
	case <-fim:
		return nil, 0, errors.New("o programa de onde você copiou não respondeu")
	}
	ler := func() (*xproto.GetPropertyReply, error) {
		return xproto.GetProperty(c.c, true, c.jan, p, xproto.GetPropertyTypeAny, 0, 1<<24).Reply()
	}
	for len(c.prop) > 0 {
		<-c.prop
	}
	r, err := ler()
	if err != nil {
		return nil, 0, err
	}
	if r.Type != incr {
		return r.Value, r.Type, nil
	}
	var b []byte
	for {
		select {
		case <-c.prop:
		case <-time.After(2500 * time.Millisecond):
			return nil, 0, errors.New("o programa de onde você copiou parou no meio")
		}
		r, err := ler()
		if err != nil {
			return nil, 0, err
		}
		if r.Type == 0 { // aviso repetido, sem parte nova
			continue
		}
		if len(r.Value) == 0 {
			return b, r.Type, nil
		}
		if b = append(b, r.Value...); len(b) > maxImagem {
			return nil, 0, errors.New("o que foi copiado é grande demais")
		}
	}
}

func (c *clipX) Ler() (conteudo, error) {
	c.mu.Lock()
	if c.dono {
		m := c.meu
		c.mu.Unlock()
		return m, nil
	}
	c.mu.Unlock()
	c.lerMu.Lock()
	defer c.lerMu.Unlock()
	b, _, err := c.pedir("TARGETS")
	if err != nil {
		return conteudo{}, err
	}
	var tem []string
	for i := 0; i+4 <= len(b) && i < 800; i += 4 {
		tem = append(tem, c.nome(xproto.Atom(uint32(b[i])|uint32(b[i+1])<<8|uint32(b[i+2])<<16|uint32(b[i+3])<<24)))
	}
	return escolher(tem, func(f string) ([]byte, error) { b, _, err := c.pedir(f); return b, err })
}

func (c *clipX) Escrever(t conteudo) error {
	o, b := formatos(t)
	sel := c.atomo("CLIPBOARD")
	c.mu.Lock()
	c.dono, c.meu, c.ordem, c.bytes = true, t, o, b
	c.mu.Unlock()
	xproto.SetSelectionOwner(c.c, c.jan, sel, xproto.TimeCurrentTime)
	r, err := xproto.GetSelectionOwner(c.c, sel).Reply()
	if err != nil {
		return err
	}
	if r.Owner != c.jan {
		return errors.New("não consegui usar a área de transferência")
	}
	return nil
}
