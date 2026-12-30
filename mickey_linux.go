package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// No Linux o modo Mickey captura o mouse e o teclado lendo direto de /dev/input
// (evdev). Isso funciona tanto no X11 quanto no Wayland, porque é abaixo do
// servidor gráfico — o Wayland não deixa capturar pelo compositor, mas os
// eventos brutos do kernel ficam acessíveis a quem tem permissão. Enquanto o
// controle está no outro computador, os dispositivos são pegos em exclusivo
// (EVIOCGRAB), o que some com o input local, e os movimentos relativos viram
// deltas enviados pela sessão. Precisa de permissão de leitura em
// /dev/input/event* — normalmente estar no grupo "input".

const (
	evSyn = 0x00
	evKey = 0x01
	evRel = 0x02

	relX      = 0x00
	relY      = 0x01
	relHWheel = 0x06
	relWheel  = 0x08

	btnLeft   = 0x110
	btnRight  = 0x111
	btnMiddle = 0x112

	keyPause = 119 // tecla de emergência: traz o controle de volta

	eviocgrab = 0x40044590 // _IOW('E', 0x90, int)
	tamEvento = 24         // struct input_event (amd64/arm64: timeval 16 + type 2 + code 2 + value 4)
)

var errSemInput = errors.New("não consegui ler o mouse/teclado em /dev/input. No Arch, rode uma vez: sudo usermod -aG input $USER — e reinicie a sessão")

// evdevParaCod inverte o map teclas: do código evdev para o nome neutro da tecla,
// que o outro lado reconverte para a sua plataforma. É tardio (OnceValue) porque
// o "teclas" só é preenchido num init(), que roda depois dos vars de pacote —
// construir na hora deixaria este mapa vazio e o teclado não funcionaria.
var evdevParaCod = sync.OnceValue(func() map[uint32]string {
	m := map[uint32]string{}
	for nome, t := range teclas {
		if _, existe := m[t.evdev]; !existe {
			m[t.evdev] = nome
		}
	}
	return m
})

// telaPrimaria devolve o tamanho da tela primária, reaproveitando a captura de
// tela que já existe (serve para posicionar o cursor e detectar a borda).
func telaPrimaria() (int, int) {
	cap, err := novaCaptura()
	if err != nil {
		return 0, 0
	}
	defer cap.Fechar()
	ms := cap.Monitores()
	if len(ms) == 0 {
		return 0, 0
	}
	return ms[0].W, ms[0].H
}

// telaVirtual aproxima a área de trabalho inteira. Sem a posição de cada monitor,
// assume o arranjo mais comum (lado a lado): soma as larguras e pega a maior altura.
func telaVirtual() (int, int) {
	cap, err := novaCaptura()
	if err != nil {
		return 0, 0
	}
	defer cap.Fechar()
	ms := cap.Monitores()
	if len(ms) == 0 {
		return 0, 0
	}
	if len(ms) == 1 {
		return ms[0].W, ms[0].H
	}
	w, h := 0, 0
	for _, m := range ms {
		w += m.W
		if m.H > h {
			h = m.H
		}
	}
	return w, h
}

type capLinuxMk struct {
	ev   chan eventoMk
	w, h int
	arqs []*os.File

	mu     sync.Mutex
	borda  byte
	remoto bool
	sx, sy int // posição sombra do cursor (estimada, em pixels), para achar a borda
	parado bool
}

func novaCapturaMickey(borda byte) (capturaMickey, error) {
	paths := dispositivosMk()
	if len(paths) == 0 {
		return nil, errSemInput
	}
	w, h := telaPrimaria()
	if w < 2 || h < 2 {
		return nil, errTelaMk
	}
	c := &capLinuxMk{ev: make(chan eventoMk, 256), w: w, h: h, borda: borda}
	c.sx, c.sy = w/2, h/2
	for _, p := range paths {
		if f, err := os.OpenFile(p, os.O_RDONLY, 0); err == nil {
			c.arqs = append(c.arqs, f)
		}
	}
	if len(c.arqs) == 0 {
		return nil, errSemInput
	}
	registrar("Mickey: capturando %d dispositivos de entrada: %v", len(c.arqs), paths)
	for _, f := range c.arqs {
		go c.ler(f)
	}
	return c, nil
}

func (c *capLinuxMk) Eventos() <-chan eventoMk { return c.ev }

func (c *capLinuxMk) envia(e eventoMk) {
	select {
	case c.ev <- e:
	default: // nunca bloqueia a leitura do dispositivo
	}
}

// ler lê os eventos de um dispositivo. Cada dispositivo tem sua própria goroutine
// e seu acumulador de movimento (juntado até o EV_SYN) para não picotar o cursor.
func (c *capLinuxMk) ler(f *os.File) {
	buf := make([]byte, tamEvento*16)
	var adx, ady int
	for {
		n, err := f.Read(buf)
		if err != nil {
			return
		}
		for i := 0; i+tamEvento <= n; i += tamEvento {
			tipo := binary.LittleEndian.Uint16(buf[i+16:])
			cod := binary.LittleEndian.Uint16(buf[i+18:])
			val := int32(binary.LittleEndian.Uint32(buf[i+20:]))
			switch tipo {
			case evRel:
				switch cod {
				case relX:
					adx += int(val)
				case relY:
					ady += int(val)
				case relWheel:
					if c.ehRemoto() {
						c.envia(eventoMk{tipo: "roda", dx: 0, dy: -int(val)})
					}
				case relHWheel:
					if c.ehRemoto() {
						c.envia(eventoMk{tipo: "roda", dx: int(val), dy: 0})
					}
				}
			case evKey:
				c.tecla(cod, val)
			case evSyn:
				if adx != 0 || ady != 0 {
					c.mover(adx, ady)
					adx, ady = 0, 0
				}
			}
		}
	}
}

func (c *capLinuxMk) ehRemoto() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.remoto
}

func (c *capLinuxMk) tecla(cod uint16, val int32) {
	if !c.ehRemoto() {
		return // input local só é interceptado quando o controle está no outro PC
	}
	if uint32(cod) == keyPause {
		if val == 1 {
			c.envia(eventoMk{tipo: "voltar"})
		}
		return
	}
	switch cod {
	case btnLeft:
		c.envia(eventoMk{tipo: "botao", b: 0, baixo: val == 1})
		return
	case btnRight:
		c.envia(eventoMk{tipo: "botao", b: 2, baixo: val == 1})
		return
	case btnMiddle:
		c.envia(eventoMk{tipo: "botao", b: 1, baixo: val == 1})
		return
	}
	if cod >= 0x110 && cod <= 0x117 {
		return // outros botões de mouse: ignora
	}
	if nome, ok := evdevParaCod()[uint32(cod)]; ok {
		// val: 1 = apertou, 0 = soltou, 2 = repetição (manda como apertou de novo)
		c.envia(eventoMk{tipo: "tecla", cod: nome, baixo: val != 0})
	}
}

// mover aplica o deslocamento: manda o delta quando o controle está no outro PC,
// ou acompanha a posição sombra e detecta a passagem pela borda quando está aqui.
func (c *capLinuxMk) mover(dx, dy int) {
	c.mu.Lock()
	if c.remoto {
		c.mu.Unlock()
		c.envia(eventoMk{tipo: "mover", dx: dx, dy: dy})
		return
	}
	c.sx = max(0, min(c.w-1, c.sx+dx))
	c.sy = max(0, min(c.h-1, c.sy+dy))
	borda := c.borda
	cruzou := false
	var fx, fy int
	switch borda {
	case bordaDir:
		if c.sx >= c.w-1 {
			cruzou, fy = true, c.sy*65535/c.h
		}
	case bordaEsq:
		if c.sx <= 0 {
			cruzou, fy = true, c.sy*65535/c.h
		}
	case bordaCima:
		if c.sy <= 0 {
			cruzou, fx = true, c.sx*65535/c.w
		}
	case bordaBaixo:
		if c.sy >= c.h-1 {
			cruzou, fx = true, c.sx*65535/c.w
		}
	}
	c.mu.Unlock()
	if cruzou {
		c.envia(eventoMk{tipo: "borda", borda: borda, fx: fx, fy: fy})
	}
}

func (c *capLinuxMk) Remoto(a bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a == c.remoto {
		return
	}
	c.remoto = a
	c.grabTodos(a)
	if a {
		c.sx, c.sy = c.w/2, c.h/2
		return
	}
	// voltou: posiciona a sombra uma borda para dentro, para não recruzar na hora
	switch c.borda {
	case bordaDir:
		c.sx, c.sy = c.w-2, c.h/2
	case bordaEsq:
		c.sx, c.sy = 1, c.h/2
	case bordaCima:
		c.sx, c.sy = c.w/2, 1
	case bordaBaixo:
		c.sx, c.sy = c.w/2, c.h-2
	default:
		c.sx, c.sy = c.w/2, c.h/2
	}
}

// grabTodos pega (ou solta) todos os dispositivos em exclusivo. Com o grab ligado,
// o input não chega ao desktop — é o que suprime o mouse/teclado local.
func (c *capLinuxMk) grabTodos(on bool) {
	val := uintptr(0)
	if on {
		val = 1
	}
	for _, f := range c.arqs {
		if rc, err := f.SyscallConn(); err == nil {
			rc.Control(func(fd uintptr) {
				syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(eviocgrab), val)
			})
		}
	}
}

func (c *capLinuxMk) SetBorda(b byte) {
	c.mu.Lock()
	c.borda = b
	c.mu.Unlock()
}

func (c *capLinuxMk) Parar() {
	c.mu.Lock()
	if c.parado {
		c.mu.Unlock()
		return
	}
	c.parado = true
	if c.remoto {
		c.grabTodos(false)
		c.remoto = false
	}
	arqs := c.arqs
	c.mu.Unlock()
	for _, f := range arqs {
		f.Close() // faz o Read das goroutines retornar
	}
}

// dispositivosMk acha os /dev/input/eventN do mouse e do teclado lendo
// /proc/bus/input/devices: pega quem tem EV_REL (ponteiro) ou o handler "kbd".
func dispositivosMk() []string {
	f, err := os.Open("/proc/bus/input/devices")
	if err != nil {
		return nil
	}
	defer f.Close()
	var paths []string
	vistos := map[string]bool{}
	var handlers string
	var ev uint64
	flush := func() {
		defer func() { handlers, ev = "", 0 }()
		pointer := ev&0x4 != 0                                      // EV_REL: mouse
		teclado := ev&0x2 != 0 || strings.Contains(handlers, "kbd") // EV_KEY ou handler de teclado
		if !pointer && !teclado {
			return
		}
		for _, tok := range strings.Fields(handlers) {
			if strings.HasPrefix(tok, "event") {
				p := "/dev/input/" + tok
				if !vistos[p] {
					vistos[p] = true
					paths = append(paths, p)
				}
			}
		}
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.TrimSpace(line) == "":
			flush()
		case strings.HasPrefix(line, "H: Handlers="):
			handlers = strings.TrimPrefix(line, "H: Handlers=")
		case strings.HasPrefix(line, "B: EV="):
			ev, _ = strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(line, "B: EV=")), 16, 64)
		}
	}
	flush()
	return paths
}
