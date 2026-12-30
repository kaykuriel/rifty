package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/xgb"
	"github.com/BurntSushi/xgb/randr"
	"github.com/BurntSushi/xgb/shm"
	"github.com/BurntSushi/xgb/xfixes"
	"github.com/BurntSushi/xgb/xproto"
	"github.com/BurntSushi/xgb/xtest"
	"golang.org/x/sys/unix"
)

func prepararSistema() {}

func terminalComCor() bool {
	i, err := os.Stdout.Stat()
	return err == nil && i.Mode()&os.ModeCharDevice != 0 && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
}

func noWayland() bool { return os.Getenv("WAYLAND_DISPLAY") != "" }

func novaCaptura() (Captura, error) {
	acharTela()
	if !noWayland() && os.Getenv("DISPLAY") == "" {
		return nil, errors.New("ninguém entrou na área de trabalho do outro computador ainda, então não há tela para mostrar")
	}
	if noWayland() {
		return novaCapWl()
	}
	return novaCapX()
}

func novaEntrada() (Entrada, error) {
	acharTela()
	if noWayland() {
		return novaEntWl()
	}
	return novaEntX()
}

func abrirNavegador(u string) error {
	c := exec.Command("xdg-open", u)
	err := c.Start()
	if err == nil {
		go c.Wait() // sem isso, fica um processo morto pendurado
	}
	return err
}

// navegadorApp devolve o navegador padrão, se for da família do Chrome.
func navegadorApp() string {
	ctx, c := context.WithTimeout(context.Background(), 2*time.Second)
	defer c()
	b, _ := exec.CommandContext(ctx, "xdg-settings", "get", "default-web-browser").Output()
	n := strings.TrimSuffix(strings.TrimSpace(string(b)), ".desktop")
	if !deChromium(n) {
		return ""
	}
	for _, x := range []string{n, n + "-stable", strings.TrimSuffix(n, "-browser"), strings.TrimSuffix(n, "-stable")} {
		if p, err := exec.LookPath(x); err == nil {
			return p
		}
	}
	return ""
}

// no Linux, quem arruma as janelas é o ambiente
func conversasAbertas() map[uintptr]bool { return nil }
func arrumarConversa(map[uintptr]bool)   {}

// classeApp marca a janela do navegador como "Rifty" (WM_CLASS / app_id), pro
// compositor casar com o rifty.desktop e mostrar o ícone do Rifty na barra/dock.
func classeApp(conversa bool) []string {
	if conversa {
		return []string{"--class=RiftyConversa"}
	}
	return []string{"--class=Rifty"}
}

func avisar(titulo, texto string, importante bool) {
	u := "normal"
	if importante {
		u = "critical"
	}
	if c := exec.Command("notify-send", "-a", "Rifty", "-u", u, "--", titulo, texto); c.Start() == nil {
		go c.Wait()
	}
}

// ---------- X11 ----------

type monX struct {
	Monitor
	x, y int
}

func conectarX() (*xgb.Conn, xproto.ScreenInfo, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, xproto.ScreenInfo{}, fmt.Errorf("não consegui abrir a tela (X11): %w", err)
	}
	return c, *xproto.Setup(c).DefaultScreen(c), nil
}

func monitoresX(c *xgb.Conn, s xproto.ScreenInfo) []monX {
	var r []monX
	if res, err := randr.GetScreenResourcesCurrent(c, s.Root).Reply(); err == nil {
		for _, cr := range res.Crtcs {
			i, err := randr.GetCrtcInfo(c, cr, 0).Reply()
			if err != nil || i.Width == 0 || len(i.Outputs) == 0 {
				continue
			}
			nome := fmt.Sprintf("Monitor %d", len(r)+1)
			if o, err := randr.GetOutputInfo(c, i.Outputs[0], 0).Reply(); err == nil {
				nome = string(o.Name)
			}
			r = append(r, monX{Monitor{nome, int(i.Width), int(i.Height)}, int(i.X), int(i.Y)})
		}
	}
	if len(r) == 0 {
		g, err := xproto.GetGeometry(c, xproto.Drawable(s.Root)).Reply()
		if err == nil {
			r = append(r, monX{Monitor{"Tela", int(g.Width), int(g.Height)}, 0, 0})
		}
	}
	return r
}

func escolherX(ms []monX, i int) (monX, error) {
	if len(ms) == 0 {
		return monX{}, errors.New("sem monitor")
	}
	if i < 0 || i >= len(ms) {
		i = 0
	}
	return ms[i], nil
}

// listaX guarda os monitores por um segundo: perguntar ao X a cada quadro e a
// cada movimento do mouse custa várias idas e voltas.
type listaX struct {
	l     []monX
	desde time.Time
}

func (m *listaX) ver(c *xgb.Conn, s xproto.ScreenInfo) []monX {
	if len(m.l) == 0 || time.Since(m.desde) > time.Second {
		m.l, m.desde = monitoresX(c, s), time.Now()
	}
	return m.l
}

type capX struct {
	c        *xgb.Conn
	s        xproto.ScreenInfo
	mons     listaX
	xfixes   bool
	olhado   time.Time
	ponteiro string

	seg    shm.Seg
	mem    []byte
	semShm error // por que não dá para dividir memória
}

func novaCapX() (Captura, error) {
	c, s, err := conectarX()
	if err != nil {
		return nil, err
	}
	if s.RootDepth != 24 && s.RootDepth != 32 {
		c.Close()
		return nil, fmt.Errorf("profundidade de cor %d não suportada", s.RootDepth)
	}
	randr.Init(c)
	x := &capX{c: c, s: s}
	if xfixes.Init(c) == nil {
		_, err := xfixes.QueryVersion(c, 4, 0).Reply()
		x.xfixes = err == nil
	}
	return x, nil
}

func (c *capX) Fechar() {
	c.c.Close()
	c.soltarMem()
}

func (c *capX) soltarMem() {
	if c.mem != nil {
		unix.SysvShmDetach(c.mem)
		c.mem = nil
	}
}

// preparar divide uma memória com o servidor X, para a imagem não atravessar o
// soquete inteira a cada quadro. Não dá em X remoto: aí fica o jeito comum.
func (c *capX) preparar(tam int) error {
	if c.semShm != nil || len(c.mem) >= tam {
		return c.semShm
	}
	if c.semShm = shm.Init(c.c); c.semShm != nil {
		return c.semShm
	}
	if c.mem != nil {
		shm.Detach(c.c, c.seg)
		c.soltarMem()
	}
	id, err := unix.SysvShmGet(unix.IPC_PRIVATE, tam, unix.IPC_CREAT|0o600)
	if err == nil {
		c.mem, err = unix.SysvShmAttach(id, 0, unix.SHM_RDONLY)
		if err == nil {
			if c.seg, err = shm.NewSegId(c.c); err == nil {
				err = shm.AttachChecked(c.c, c.seg, uint32(id), false).Check()
			}
		}
		unix.SysvShmCtl(id, unix.IPC_RMID, nil) // some quando os dois lados soltarem
	}
	if err != nil {
		c.soltarMem()
		c.semShm = err
	}
	return err
}

func (c *capX) Monitores() []Monitor {
	var r []Monitor
	for _, m := range monitoresX(c.c, c.s) {
		r = append(r, m.Monitor)
	}
	return r
}

func (c *capX) Capturar(i int, q *Quadro) error {
	m, err := escolherX(c.mons.ver(c.c, c.s), i)
	if err != nil {
		return err
	}
	if err := c.preparar(m.W * m.H * 4); err == nil {
		if _, err := shm.GetImage(c.c, xproto.Drawable(c.s.Root), int16(m.x), int16(m.y), uint16(m.W), uint16(m.H), 0xffffffff,
			xproto.ImageFormatZPixmap, c.seg, 0).Reply(); err != nil {
			return err
		}
		q.usar(c.mem, m.W, m.H, m.W*4)
		return nil
	}
	r, err := xproto.GetImage(c.c, xproto.ImageFormatZPixmap, xproto.Drawable(c.s.Root),
		int16(m.x), int16(m.y), uint16(m.W), uint16(m.H), 0xffffffff).Reply()
	if err != nil {
		return err
	}
	if len(r.Data) < m.W*m.H*4 {
		return errors.New("formato de tela não suportado")
	}
	q.usar(r.Data, m.W, m.H, m.W*4)
	return nil
}

// formasX liga os nomes de ponteiro do X11 aos do CSS.
var formasX = map[string]string{"left_ptr": "default", "default": "default", "arrow": "default", "xterm": "text", "text": "text", "ibeam": "text",
	"hand1": "pointer", "hand2": "pointer", "pointer": "pointer", "pointing_hand": "pointer", "watch": "wait", "wait": "wait",
	"left_ptr_watch": "progress", "progress": "progress", "crosshair": "crosshair", "cross": "crosshair", "tcross": "crosshair",
	"fleur": "move", "move": "move", "grab": "grab", "grabbing": "grabbing", "sb_h_double_arrow": "ew-resize", "ew-resize": "ew-resize",
	"col-resize": "ew-resize", "left_side": "ew-resize", "right_side": "ew-resize", "sb_v_double_arrow": "ns-resize", "ns-resize": "ns-resize",
	"row-resize": "ns-resize", "top_side": "ns-resize", "bottom_side": "ns-resize", "top_left_corner": "nwse-resize",
	"bottom_right_corner": "nwse-resize", "nwse-resize": "nwse-resize", "top_right_corner": "nesw-resize", "bottom_left_corner": "nesw-resize",
	"nesw-resize": "nesw-resize", "not-allowed": "not-allowed", "crossed_circle": "not-allowed", "question_arrow": "help", "help": "help"}

func (c *capX) Cursor() string {
	if !c.xfixes || time.Since(c.olhado) < 60*time.Millisecond {
		return c.ponteiro
	}
	c.olhado = time.Now()
	r, err := xfixes.GetCursorImageAndName(c.c).Reply()
	if err != nil {
		return ""
	}
	if c.ponteiro = formasX[r.Name]; c.ponteiro == "" {
		c.ponteiro = "default"
	}
	return c.ponteiro
}

// manterAcordado pede ao sistema para não ficar ocioso durante o acesso (hypridle,
// swayidle e afins respeitam). O ajudante sai junto com o Rifty.
func manterAcordado() func() {
	c := exec.Command("systemd-inhibit", "--what=idle", "--who=Rifty", "--why=Acesso remoto em andamento", "--mode=block",
		"tail", "--pid="+strconv.Itoa(os.Getpid()), "-f", "/dev/null")
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if c.Start() != nil {
		return func() {}
	}
	go c.Wait()
	return func() { syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
}

type entX struct {
	c    *xgb.Conn
	s    xproto.ScreenInfo
	mons listaX
}

func novaEntX() (Entrada, error) {
	c, s, err := conectarX()
	if err != nil {
		return nil, err
	}
	if err := xtest.Init(c); err != nil {
		c.Close()
		return nil, fmt.Errorf("o X11 não aceita controle (XTEST): %w", err)
	}
	randr.Init(c)
	return &entX{c: c, s: s}, nil
}

func (e *entX) falso(tipo, det byte, x, y int) {
	xtest.FakeInput(e.c, tipo, det, 0, e.s.Root, int16(x), int16(y), 0)
}

func (e *entX) Mover(i int, x, y uint16) {
	m, err := escolherX(e.mons.ver(e.c, e.s), i)
	if err == nil {
		e.falso(6, 0, m.x+int(x)*m.W/65536, m.y+int(y)*m.H/65536)
	}
}

// MoverVirtual move na tela raiz inteira do X11, que já abrange todos os monitores.
func (e *entX) MoverVirtual(x, y uint16) {
	e.falso(6, 0, int(x)*int(e.s.WidthInPixels)/65535, int(y)*int(e.s.HeightInPixels)/65535)
}

func pressionar(b bool, sim, nao byte) byte {
	if b {
		return sim
	}
	return nao
}

func (e *entX) Botao(b int, baixo bool) { e.falso(pressionar(baixo, 4, 5), byte(b+1), 0, 0) }

func (e *entX) Roda(dx, dy int) {
	gira := func(n int, mais, menos byte) {
		b := mais
		if n < 0 {
			n, b = -n, menos
		}
		for ; n > 0; n-- {
			e.falso(4, b, 0, 0)
			e.falso(5, b, 0, 0)
		}
	}
	gira(dy, 5, 4)
	gira(dx, 7, 6)
}

func (e *entX) Tecla(t tecla, baixo bool) { e.falso(pressionar(baixo, 2, 3), byte(t.evdev+8), 0, 0) }

func (e *entX) Fechar() { xproto.GetInputFocus(e.c).Reply(); e.c.Close() }

func sistemaDetalhado() string {
	b, _ := os.ReadFile("/etc/os-release")
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
			return limpar(strings.Trim(v, `"'`), 60)
		}
	}
	return "Linux"
}
