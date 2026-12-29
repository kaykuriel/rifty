package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pion/stun"
)

// infoPC é o que um computador conta de si para quem tem o código dele.
type infoPC struct {
	Nome   string `json:"nome"`
	SO     string `json:"so"`
	Versao string `json:"versao"`
	IPPub  string `json:"ip_pub"`
	IPLoc  string `json:"ip_loc"`
	Senha  bool   `json:"senha"` // aceita entrada com senha
	Uso    bool   `json:"uso"`   // alguém está acessando agora

	SemPedido bool `json:"sem_pedido,omitempty"` // não aceita o acesso normal
}

type computador struct {
	ID     string    `json:"id"`
	Nome   string    `json:"nome"`
	Codigo string    `json:"codigo"`
	Grupo  string    `json:"grupo,omitempty"` // id do grupo; vazio: sem grupo
	Obs    string    `json:"obs,omitempty"`
	Fixo   bool      `json:"fixo,omitempty"`  // favorito
	Senha  *senha    `json:"senha,omitempty"` // só o resultado do Argon2id
	Info   infoPC    `json:"info"`
	Visto  time.Time `json:"visto"`
	Acesso time.Time `json:"acesso"`

	k        *chaves
	sid      []byte
	cancelar func()
	pong     time.Time
	desde    time.Time // início desta rodada de verificação
	estado   string    // "", on, uso, off
}

type grupo struct {
	ID      string `json:"id"`
	Nome    string `json:"nome"`
	Fechado bool   `json:"fechado,omitempty"`
}

type agenda struct {
	a     *app
	mu    sync.Mutex
	l     []*computador
	g     []*grupo // na ordem em que aparecem
	sujo  bool
	acord chan struct{}
}

const (
	intervaloPing = 10 * time.Second
	semResposta   = 25 * time.Second
)

func novaAgenda(a *app) *agenda {
	g := &agenda{a: a, acord: make(chan struct{}, 1)}
	b, err := os.ReadFile(arquivo("computadores.json"))
	if err == nil {
		var t arquivoPCs
		if strings.HasPrefix(strings.TrimSpace(string(b)), "[") { // formato da 0.6, sem grupos
			err = json.Unmarshal(b, &t.Computadores)
		} else {
			err = json.Unmarshal(b, &t)
		}
		if err == nil {
			for _, pc := range t.Computadores {
				if pc != nil {
					g.l = append(g.l, pc)
				}
			}
			for _, grupo := range t.Grupos {
				if grupo != nil {
					g.g = append(g.g, grupo)
				}
			}
		} else {
			registrar("computadores.json com problema: %v", err)
			os.Rename(arquivo("computadores.json"), arquivo("computadores.json.ruim"))
			g.l, g.g = nil, nil
		}
	}
	return g
}

type arquivoPCs struct {
	Grupos       []*grupo      `json:"grupos"`
	Computadores []*computador `json:"computadores"`
}

func (g *agenda) gravar() error {
	b, err := json.MarshalIndent(arquivoPCs{g.g, g.l}, "", "  ")
	if err == nil {
		err = gravar("computadores.json", append(b, '\n'))
	}
	g.sujo = err != nil
	return err
}

// esquecerSenhas tira da lista salva as senhas guardadas. Se não der para
// regravar, a lista sai inteira: senha não pode sobrar.
func esquecerSenhas() error {
	g := novaAgenda(nil)
	os.Remove(arquivo("computadores.json.ruim"))
	if len(g.l) == 0 && len(g.g) == 0 {
		os.Remove(arquivo("computadores.json"))
		return nil
	}
	for _, c := range g.l {
		c.Senha = nil
	}
	err := g.gravar()
	if err != nil {
		os.Remove(arquivo("computadores.json"))
	}
	return err
}

func (g *agenda) acordar() {
	select {
	case g.acord <- struct{}{}:
	default:
	}
}

func (g *agenda) achar(id string) *computador {
	for _, c := range g.l {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (g *agenda) porCodigo(cod string) *computador {
	for _, c := range g.l {
		if c.Codigo == cod {
			return c
		}
	}
	return nil
}

// lista é o que o painel mostra. A senha nunca sai daqui.
func (g *agenda) lista() map[string]interface{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	r := []map[string]interface{}{}
	ms := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}
		return t.UnixMilli()
	}
	for _, c := range g.l {
		r = append(r, map[string]interface{}{"id": c.ID, "nome": c.Nome, "codigo": c.Codigo, "guardada": c.Senha != nil,
			"grupo": c.Grupo, "obs": c.Obs, "fixo": c.Fixo,
			"info": c.Info, "visto": ms(c.Visto), "acesso": ms(c.Acesso), "estado": c.estado})
	}
	sort.SliceStable(r, func(i, j int) bool {
		return strings.ToLower(r[i]["nome"].(string)) < strings.ToLower(r[j]["nome"].(string))
	})
	gs := []grupo{}
	for _, x := range g.g {
		gs = append(gs, *x)
	}
	return map[string]interface{}{"t": "pcs", "l": r, "g": gs}
}

func (g *agenda) avisar() { g.a.hub.json(agora(g.lista)) }

// salvar cria (id vazio) ou muda um computador.
func (g *agenda) salvar(id, nome, codigo, grupoID, obs string, s *senha, esquecer bool) (string, error) {
	cod, err := normalizarCodigo(codigo)
	if err != nil {
		return "", err
	}
	if nome = limpar(strings.TrimSpace(nome), 60); nome == "" {
		return "", errors.New("dê um nome para o computador")
	}
	g.a.mu.Lock()
	meu := g.a.codigo
	g.a.mu.Unlock()
	if cod == meu {
		return "", errors.New("esse é o código deste computador")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if o := g.porCodigo(cod); o != nil && o.ID != id {
		return "", fmt.Errorf("esse código já está salvo como %s", o.Nome)
	}
	c := g.achar(id)
	if c == nil {
		if len(g.l) >= 500 {
			return "", errors.New("a lista está cheia")
		}
		c = &computador{ID: hex.EncodeToString(aleatorio(8))}
		g.l = append(g.l, c)
	}
	if c.Codigo != cod {
		c.soltar()
		c.Senha, c.Info, c.Visto, c.Acesso = nil, infoPC{}, time.Time{}, time.Time{}
	}
	if g.grupo(grupoID) == nil {
		grupoID = ""
	}
	c.Nome, c.Codigo, c.Grupo, c.Obs = nome, cod, grupoID, limparTexto(obs, 2000)
	if s != nil {
		c.Senha = s
	} else if esquecer {
		c.Senha = nil
	}
	g.acordar()
	return c.ID, g.gravar()
}

func limparTexto(s string, n int) string {
	var l []string
	for _, x := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		l = append(l, limpar(x, n))
	}
	r := []rune(strings.TrimSpace(strings.Join(l, "\n")))
	return string(r[:min(len(r), n)])
}

func (g *agenda) grupo(id string) *grupo {
	for _, x := range g.g {
		if x.ID == id {
			return x
		}
	}
	return nil
}

func (g *agenda) grupoPorNome(nome string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, x := range g.g {
		if strings.EqualFold(x.Nome, strings.TrimSpace(nome)) {
			return x.ID
		}
	}
	return ""
}

// salvarGrupo cria (id vazio) ou renomeia; devolve o id.
func (g *agenda) salvarGrupo(id, nome string) (string, error) {
	if nome = limpar(strings.TrimSpace(nome), 60); nome == "" {
		return "", errors.New("dê um nome para o grupo")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, x := range g.g {
		if x.ID != id && strings.EqualFold(x.Nome, nome) {
			return "", errors.New("já existe um grupo com esse nome")
		}
	}
	x := g.grupo(id)
	if x == nil {
		if len(g.g) >= 100 {
			return "", errors.New("há grupos demais")
		}
		x = &grupo{ID: hex.EncodeToString(aleatorio(8))}
		g.g = append(g.g, x)
	}
	x.Nome = nome
	return x.ID, g.gravar()
}

// removerGrupo não apaga computadores: eles ficam sem grupo.
func (g *agenda) removerGrupo(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i, x := range g.g {
		if x.ID == id {
			g.g = append(g.g[:i:i], g.g[i+1:]...)
			for _, c := range g.l {
				if c.Grupo == id {
					c.Grupo = ""
				}
			}
			return g.gravar()
		}
	}
	return nil
}

// moverGrupo sobe (-1) ou desce (1) um grupo na lista.
func (g *agenda) moverGrupo(id string, d int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i, x := range g.g {
		if j := i + d; x.ID == id && j >= 0 && j < len(g.g) {
			g.g[i], g.g[j] = g.g[j], g.g[i]
			return g.gravar()
		}
	}
	return nil
}

func (g *agenda) fecharGrupo(id string, sim bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if x := g.grupo(id); x != nil {
		x.Fechado, g.sujo = sim, true
	}
}

// exportado é a lista em arquivo, para levar a outro PC. Não leva senhas.
type exportado struct {
	Rifty        int      `json:"rifty"`
	Grupos       []string `json:"grupos"`
	Computadores []struct {
		Nome   string `json:"nome"`
		Codigo string `json:"codigo"`
		Grupo  string `json:"grupo"`
		Obs    string `json:"obs"`
		Fixo   bool   `json:"fixo"`
	} `json:"computadores"`
}

// importar soma a lista de um arquivo à daqui. O que já existe não muda.
func (g *agenda) importar(b []byte) (novos, iguais, gruposNovos int, err error) {
	var e exportado
	if json.Unmarshal(b, &e) != nil || e.Rifty < 1 {
		return 0, 0, 0, errors.New("esse arquivo não é uma lista do Rifty")
	}
	g.a.mu.Lock()
	meu := g.a.codigo
	g.a.mu.Unlock()
	g.mu.Lock()
	defer g.mu.Unlock()
	grupoDe := func(nome string) string {
		if nome = limpar(strings.TrimSpace(nome), 60); nome == "" {
			return ""
		}
		for _, x := range g.g {
			if strings.EqualFold(x.Nome, nome) {
				return x.ID
			}
		}
		if len(g.g) >= 100 {
			return ""
		}
		x := &grupo{ID: hex.EncodeToString(aleatorio(8)), Nome: nome}
		g.g = append(g.g, x)
		gruposNovos++
		return x.ID
	}
	for _, n := range e.Grupos {
		grupoDe(n)
	}
	for _, x := range e.Computadores {
		cod, err := normalizarCodigo(x.Codigo)
		nome := limpar(strings.TrimSpace(x.Nome), 60)
		if err != nil || nome == "" || cod == meu || len(g.l) >= 500 {
			continue
		}
		if g.porCodigo(cod) != nil {
			iguais++
			continue
		}
		g.l = append(g.l, &computador{ID: hex.EncodeToString(aleatorio(8)), Nome: nome, Codigo: cod, Grupo: grupoDe(x.Grupo),
			Obs: limparTexto(x.Obs, 2000), Fixo: x.Fixo})
		novos++
	}
	g.acordar()
	return novos, iguais, gruposNovos, g.gravar()
}

func (c *computador) soltar() {
	if c.cancelar != nil {
		c.cancelar()
	}
	c.k, c.sid, c.cancelar, c.estado, c.pong, c.desde = nil, nil, nil, "", time.Time{}, time.Time{}
}

func (g *agenda) remover(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i, c := range g.l {
		if c.ID == id {
			c.soltar()
			g.l = append(g.l[:i:i], g.l[i+1:]...)
			return g.gravar()
		}
	}
	return nil
}

func (g *agenda) mudar(id string, f func(*computador)) {
	g.mu.Lock()
	c := g.achar(id)
	if c != nil {
		f(c)
		g.gravar()
	}
	g.mu.Unlock()
	if c != nil {
		g.avisar()
	}
}

// ciclo pergunta aos computadores salvos se estão ligados, só com o painel aberto.
func (g *agenda) ciclo(ctx context.Context) {
	ultima, salvo := time.Time{}, time.Now()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		forcar := false
		select {
		case <-ctx.Done():
			g.mu.Lock()
			if g.sujo {
				g.gravar()
			}
			g.mu.Unlock()
			return
		case <-g.acord:
			forcar = true
		case <-t.C:
		}
		if !g.a.hub.aberto() {
			ultima = time.Time{}
			continue
		}
		if forcar || time.Since(ultima) >= intervaloPing {
			if time.Since(ultima) > 2*intervaloPing { // painel ficou fechado: recomeça do zero
				g.mu.Lock()
				for _, c := range g.l {
					c.estado, c.desde, c.pong = "", time.Now(), time.Time{}
				}
				g.mu.Unlock()
			}
			ultima = time.Now()
			g.perguntar(false)
		} else if time.Since(ultima) >= 2*time.Second && time.Since(ultima) < 6*time.Second {
			g.perguntar(true) // um recado pode se perder: não espera a próxima rodada
		}
		if g.vencer() {
			g.avisar()
		}
		g.mu.Lock()
		if g.sujo && time.Since(salvo) > time.Minute {
			g.gravar()
			salvo = time.Now()
		}
		g.mu.Unlock()
	}
}

// perguntar manda um ping a cada computador; com soCalados, só a quem ainda não respondeu.
func (g *agenda) perguntar(soCalados bool) {
	g.mu.Lock()
	var l []*computador
	for _, c := range g.l {
		if !soCalados || c.estado == "" {
			l = append(l, c)
		}
	}
	g.mu.Unlock()
	for _, c := range l {
		g.mu.Lock()
		cod, k, sid := c.Codigo, c.k, c.sid
		g.mu.Unlock()
		if k == nil {
			k, sid = chavesDoCodigo(cod), aleatorio(16) // lento de propósito: fora da trava
			c := c
			canc := g.a.bus.assinar(topicoResposta(k, sid), k, func(b []byte) { g.respondeu(c, sid, b) })
			g.mu.Lock()
			if c.Codigo != cod || g.achar(c.ID) != c {
				g.mu.Unlock()
				canc()
				continue
			}
			c.k, c.sid, c.cancelar, c.desde = k, sid, canc, time.Now()
			g.mu.Unlock()
		}
		g.a.enviar(k, k.topico, recado{T: "ping", Sid: sid})
	}
}

func (g *agenda) respondeu(c *computador, sid []byte, b []byte) {
	var r recado
	if json.Unmarshal(b, &r) != nil || r.T != "pong" || r.Info == nil || string(r.Sid) != string(sid) {
		return
	}
	i := infoPC{limpar(r.Info.Nome, 60), limpar(r.Info.SO, 60), limpar(r.Info.Versao, 12), "", "", r.Info.Senha, r.Info.Uso, r.Info.SemPedido}
	for _, x := range [][2]*string{{&i.IPPub, &r.Info.IPPub}, {&i.IPLoc, &r.Info.IPLoc}} {
		if ip := net.ParseIP(*x[1]); ip != nil {
			*x[0] = ip.String()
		}
	}
	e := "on"
	if i.Uso {
		e = "uso"
	}
	g.mu.Lock()
	if string(c.sid) != string(sid) {
		g.mu.Unlock()
		return
	}
	mudou := c.estado != e || c.Info != i
	c.Info, c.estado, c.pong, c.Visto, g.sujo = i, e, time.Now(), time.Now(), true
	g.mu.Unlock()
	if mudou {
		g.avisar()
	}
}

func (g *agenda) vencer() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	mudou := false
	for _, c := range g.l {
		if c.k == nil || c.estado == "off" {
			continue
		}
		if c.pong.IsZero() && time.Since(c.desde) > 6*time.Second || !c.pong.IsZero() && time.Since(c.pong) > semResposta {
			c.estado, mudou = "off", true
		}
	}
	return mudou
}

// ---------- o que este computador conta de si ----------

func (a *app) minhaInfo() *infoPC {
	a.mu.Lock()
	defer a.mu.Unlock()
	return &infoPC{Nome: a.nome, SO: a.sistema, Versao: versao, IPPub: a.ipPub, IPLoc: ipLocal(),
		Senha: a.cfg.Senha != nil, Uso: a.entrada != nil && a.entrada.estado != "pedido", SemPedido: a.cfg.SemPedido}
}

// ipLocal descobre por qual endereço este PC sai. Nada é enviado.
func ipLocal() string {
	c, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}

func ipPublico(servidores []string) string {
	for _, s := range servidores {
		c, err := net.DialTimeout("udp4", s, 3*time.Second)
		if err != nil {
			continue
		}
		k, err := stun.NewClient(c)
		if err != nil {
			c.Close()
			continue
		}
		var ip stun.XORMappedAddress
		ok := false
		k.Do(stun.MustBuild(stun.TransactionID, stun.BindingRequest), func(e stun.Event) {
			ok = e.Error == nil && ip.GetFrom(e.Message) == nil
		})
		k.Close()
		if ok {
			return ip.IP.String()
		}
	}
	return ""
}

// cuidarIP mantém o IP público em dia: a cada 5 min e quando a rede muda.
func (a *app) cuidarIP(ctx context.Context, servidores []string) {
	if len(servidores) == 0 {
		return
	}
	antes, quando := "?", time.Time{}
	for {
		l := ipLocal()
		if l != antes || time.Since(quando) > 5*time.Minute {
			ip := ipPublico(servidores)
			a.mu.Lock()
			mudou := a.ipPub != ip
			a.ipPub = ip
			a.mu.Unlock()
			if mudou {
				a.estadoTudo()
			}
			if ip != "" || l == "" {
				antes, quando = l, time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Second):
		}
	}
}
