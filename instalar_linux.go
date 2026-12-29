package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

func casa() string { h, _ := os.UserHomeDir(); return h }

func dirConfig() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = filepath.Join(casa(), ".config")
	}
	return d
}

func destino() string { return filepath.Join(casa(), ".local/bin/rifty") }
func unidade() string { return filepath.Join(dirConfig(), "systemd/user/rifty.service") }
func atalhoUnid() string {
	return filepath.Join(dirConfig(), "systemd/user/default.target.wants/rifty.service")
}
func autostart() string { return filepath.Join(dirConfig(), "autostart/rifty.desktop") }

func trocarArquivo(novo, d string) error { return os.Rename(novo, d) }
func arquivoEmUso(error) bool            { return false } // no Linux, trocar o arquivo em uso funciona
func renomear(de, para string) error     { return os.Rename(de, para) }
func limparVelhos()                      {}
func limparOutrosLugares()               {} // no Linux o Rifty fica num lugar só
func lugares() []string                  { return []string{destino()} }
func fixarDestino(string) error          { return nil }
func ficarAqui(string) error             { return errors.New("sem outra pasta") }

// no Linux, quem levanta o Rifty se ele cair é o systemd
func rodarServico(args []string) error { return servico(args) }

func garantirParado() {}

const instalaSozinho = false

func apagarPrograma() error {
	if err := os.Remove(destino()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func noCaminho() error {
	d := filepath.Dir(destino())
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.Clean(p) == d {
			return nil
		}
	}
	dizer("Para o comando rifty funcionar em qualquer pasta, ponha isto no seu ~/.bashrc ou ~/.zshrc:\n\n    export PATH=\"$HOME/.local/bin:$PATH\"")
	return nil
}

func temSystemd() bool { _, err := os.Stat("/run/systemd/system"); return err == nil }

func systemctl(a ...string) error {
	ctx, c := context.WithTimeout(context.Background(), 15*time.Second)
	defer c()
	b, err := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, a...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %v %s", a[0], err, bytes.TrimSpace(b))
	}
	return nil
}

// ligarInicio usa um serviço do próprio usuário: não precisa de root.
func ligarInicio() error {
	if !temSystemd() {
		os.MkdirAll(filepath.Dir(autostart()), 0o755)
		return os.WriteFile(autostart(), []byte("[Desktop Entry]\nType=Application\nName=Rifty\nComment=Acesso remoto\nExec=\""+destino()+"\" servico\n"), 0o644)
	}
	u := `[Unit]
Description=Rifty, acesso remoto

[Service]
ExecStart="` + strings.ReplaceAll(destino(), "%", "%%") + `" servico
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`
	if err := os.MkdirAll(filepath.Dir(atalhoUnid()), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(unidade(), []byte(u), 0o644); err != nil {
		return err
	}
	os.Remove(atalhoUnid())
	if err := os.Symlink(unidade(), atalhoUnid()); err != nil {
		return err
	}
	// o atalho em default.target.wants já faz o systemd ligar no próximo login; o
	// daemon-reload só serve para pegar agora, então não é motivo para a instalação falhar
	if err := systemctl("daemon-reload"); err != nil {
		registrar("instalar: systemd ainda sem sessão (%v); o Rifty roda agora e o systemd assume no próximo login", err)
	}
	return nil
}

func desligarInicio() error {
	os.Remove(autostart())
	os.Remove(atalhoUnid())
	if _, err := os.Stat(unidade()); err != nil {
		return nil
	}
	if err := os.Remove(unidade()); err != nil {
		return err
	}
	return systemctl("daemon-reload")
}

func inicioLigado() bool {
	for _, p := range []string{atalhoUnid(), autostart()} {
		if _, err := os.Lstat(p); err == nil {
			return true
		}
	}
	return false
}

func iniciar() error {
	if _, err := os.Lstat(atalhoUnid()); err == nil && temSystemd() && instalado() {
		if err := systemctl("restart", "rifty.service"); err == nil {
			return nil
		}
	}
	p := euMesmo()
	if instalado() {
		p = destino()
	}
	c := exec.Command(p, "servico")
	c.Dir = "/"
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return c.Start()
}

var arqTranca *os.File

func trancar() bool {
	f, err := os.OpenFile(arquivo("tranca"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return false
	}
	arqTranca = f
	return true
}

func prepararTerminal()    {}
func bandeja(*app, func()) {}
func bandejaUso(string)    {}

// ---------- em segundo plano, descobrir onde está a tela ----------

var (
	ambMu     sync.Mutex
	reWayland = regexp.MustCompile(`^wayland-\d+$`)
	reX       = regexp.MustCompile(`^X(\d+)$`)
)

func dirRuntime() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return d
	}
	return fmt.Sprintf("/run/user/%d", os.Getuid())
}

func waylandVivo(n string) bool {
	if n == "" {
		return false
	}
	if !filepath.IsAbs(n) {
		n = filepath.Join(dirRuntime(), n)
	}
	c, err := net.DialTimeout("unix", n, time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func xVivo(d string) bool {
	m := regexp.MustCompile(`^:(\d+)`).FindStringSubmatch(d)
	if m == nil {
		return d != "" // remoto ou outro formato: deixa o X responder
	}
	c, err := net.DialTimeout("unix", "/tmp/.X11-unix/X"+m[1], time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// acharTela é chamada a cada acesso: o serviço começa antes da sessão gráfica
// e continua vivo se ela for reiniciada.
func acharTela() {
	ambMu.Lock()
	defer ambMu.Unlock()
	os.Setenv("XDG_RUNTIME_DIR", dirRuntime())
	if waylandVivo(os.Getenv("WAYLAND_DISPLAY")) {
		return
	}
	fundo := os.Getenv("INVOCATION_ID") != "" || os.Getenv("DISPLAY") == ""
	if !fundo && xVivo(os.Getenv("DISPLAY")) {
		os.Unsetenv("WAYLAND_DISPLAY")
		return
	}
	amb := map[string]string{}
	if temSystemd() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Second)
		b, _ := exec.CommandContext(ctx, "systemctl", "--user", "show-environment").Output()
		c()
		s := bufio.NewScanner(bytes.NewReader(b))
		for s.Scan() {
			if k, v, ok := strings.Cut(s.Text(), "="); ok {
				amb[k] = v
			}
		}
	}
	cand := []string{amb["WAYLAND_DISPLAY"]}
	if l, err := os.ReadDir(dirRuntime()); err == nil {
		for _, e := range l {
			if reWayland.MatchString(e.Name()) {
				cand = append(cand, e.Name())
			}
		}
	}
	for _, w := range cand {
		if waylandVivo(w) {
			os.Setenv("WAYLAND_DISPLAY", w)
			return
		}
	}
	os.Unsetenv("WAYLAND_DISPLAY")
	if a := amb["XAUTHORITY"]; a != "" && os.Getenv("XAUTHORITY") == "" {
		os.Setenv("XAUTHORITY", a)
	}
	cand = []string{os.Getenv("DISPLAY"), amb["DISPLAY"]}
	if l, err := os.ReadDir("/tmp/.X11-unix"); err == nil {
		for _, e := range l {
			if m := reX.FindStringSubmatch(e.Name()); m != nil {
				cand = append(cand, ":"+m[1])
			}
		}
	}
	for _, d := range cand {
		if xVivo(d) {
			os.Setenv("DISPLAY", d)
			return
		}
	}
}

func erroVisivel(string) {}
func tirarIcone()        {}

// pastaDownloads respeita o nome no idioma do sistema (Transferências, Downloads...).
func pastaDownloads() string {
	b, _ := os.ReadFile(filepath.Join(dirConfig(), "user-dirs.dirs"))
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "XDG_DOWNLOAD_DIR="); ok {
			v = strings.ReplaceAll(strings.Trim(v, `"`), "$HOME", casa())
			if filepath.IsAbs(v) && filepath.Clean(v) != filepath.Clean(casa()) {
				return v
			}
		}
	}
	return filepath.Join(casa(), "Downloads")
}

// instalarApp deixa o Rifty como um app de verdade no Linux: ícone no menu de
// aplicativos e no dock (não só na aba do navegador). Tudo em ~/.local, sem sudo.
func instalarApp() {
	if svg, err := web.ReadFile("web/icone.svg"); err == nil {
		ic := filepath.Join(casa(), ".local/share/icons/hicolor/scalable/apps")
		if os.MkdirAll(ic, 0o755) == nil {
			os.WriteFile(filepath.Join(ic, "rifty.svg"), svg, 0o644)
		}
	}
	ap := filepath.Join(casa(), ".local/share/applications")
	if os.MkdirAll(ap, 0o755) != nil {
		return
	}
	entrada := "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=Rifty\n" +
		"GenericName=Acesso remoto\n" +
		"Comment=Acesse e controle outro computador\n" +
		"Exec=" + aspas(destino()) + "\n" +
		"Icon=rifty\n" +
		"Terminal=false\n" +
		"Categories=Network;RemoteAccess;Utility;\n" +
		"Keywords=acesso;remoto;anydesk;suporte;\n" +
		"StartupWMClass=Rifty\n"
	os.WriteFile(filepath.Join(ap, "rifty.desktop"), []byte(entrada), 0o644)
	// Melhor esforço: atualiza os caches pra aparecer na hora. Se a ferramenta não
	// existe ou dá erro, não tem problema — o menu lê a pasta direto.
	exec.Command("update-desktop-database", ap).Run()
	exec.Command("gtk-update-icon-cache", "-tqf", filepath.Join(casa(), ".local/share/icons/hicolor")).Run()
}

func removerApp() {
	os.Remove(filepath.Join(casa(), ".local/share/applications/rifty.desktop"))
	os.Remove(filepath.Join(casa(), ".local/share/icons/hicolor/scalable/apps/rifty.svg"))
}

// aspas protege o caminho no Exec= do .desktop se tiver espaço.
func aspas(p string) string {
	if strings.ContainsAny(p, " \t") {
		return `"` + p + `"`
	}
	return p
}
