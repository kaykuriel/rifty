package main

import (
	"crypto/hmac"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/pion/ice/v2"
	"github.com/pion/webrtc/v3"
)

// recado é o que passa pelo ponto de encontro (sempre cifrado).
type recado struct {
	T      string  `json:"t"` // ola, espera, aceito, recusado, ocupado, oferta, resposta
	Sid    []byte  `json:"sid"`
	Rnd    []byte  `json:"rnd,omitempty"`
	Nome   string  `json:"nome,omitempty"`
	SO     string  `json:"so,omitempty"`
	SDP    string  `json:"sdp,omitempty"`
	Modo   string  `json:"modo,omitempty"` // "senha" pede entrada sem ninguém aceitar
	Sal    []byte  `json:"sal,omitempty"`
	Mac    []byte  `json:"mac,omitempty"`
	Info   *infoPC `json:"info,omitempty"`
	Chat   bool    `json:"chat,omitempty"` // sabe conversar (0.9 ou mais novo)
	Mickey bool    `json:"mk,omitempty"`   // conexão do modo mouse e teclado (sem vídeo)
	// depois de recusas seguidas: em quantos segundos dá para pedir de novo
	Espera int `json:"espera,omitempty"`
}

// comando passa direto entre os dois PCs.
type comando struct {
	T        string    `json:"t"`
	N        uint32    `json:"n,omitempty"`
	X        int       `json:"x,omitempty"`
	Y        int       `json:"y,omitempty"`
	B        int       `json:"b,omitempty"`
	V        bool      `json:"v,omitempty"`
	C        string    `json:"c,omitempty"`
	Telas    []Monitor `json:"telas,omitempty"`
	Controle bool      `json:"controle,omitempty"`
	Arq      bool      `json:"arq,omitempty"` // aceita arquivos e área de transferência
	Chat     bool      `json:"chat,omitempty"`
	Tam      int64     `json:"tam,omitempty"`
	Nome     string    `json:"nome,omitempty"`
}

type app struct {
	bus   *barramento
	nome  string
	ice   []webrtc.ICEServer
	hub   *hub
	usoMu sync.Mutex // um de cada vez mexe no ícone da bandeja

	mu     sync.Mutex
	codigo string
	k      *chaves
	sair   func() // cancela a assinatura do código atual
	cfg    config
	sempre bool // começa junto com o computador

	falhas   int
	bloqueio time.Time
	desafios map[string]*desafio
	pongs    int // respostas neste segundo
	ipPub    string
	sistema  string
	pcs      *agenda

	entrada *anfitriao // alguém me acessando
	saida   *visitante // eu acessando alguém
	antigos map[string]string

	ilha      estadoIlha
	conversas map[string]*conversa
	acessos   *historico
	bilhete   func(destino string) string // endereço de uso único para abrir uma página
	recusas   int                         // pedidos recusados em seguida
	pausa     time.Time                   // até quando recusar sem perguntar
}

func nomeSO() string {
	if runtime.GOOS == "windows" {
		return "Windows"
	}
	return "Linux"
}

func limpar(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > n {
		s = string(r[:n])
	}
	return s
}

func topicoResposta(k *chaves, sid []byte) string {
	return "rifty/v1/" + hex.EncodeToString(derivar(k.raiz, "resposta", sid))[:40]
}

func (a *app) trocarCodigo() { a.usarCodigo(novoCodigo()) }

func (a *app) usarCodigo(c string) {
	k := chavesDoCodigo(c)
	a.mu.Lock()
	velho := a.sair
	a.codigo, a.k, a.cfg.Codigo = c, k, c
	err := a.cfg.salvar()
	if e := gravar("codigo", []byte(c+"\n")); err == nil {
		err = e
	}
	a.mu.Unlock()
	if err != nil {
		registrar("não consegui salvar a configuração: %v", err)
	}
	if velho != nil {
		velho()
	}
	s := a.bus.assinar(k.topico, k, func(b []byte) { a.recebido(k, b) })
	a.mu.Lock()
	a.sair = s
	a.mu.Unlock()
	a.estadoTudo()
}

func (a *app) enviar(k *chaves, topico string, r recado) {
	b, _ := json.Marshal(r)
	a.bus.publicar(topico, k, b)
}

func (a *app) novaPC() (*webrtc.PeerConnection, error) {
	var se webrtc.SettingEngine
	se.SetICETimeouts(6*time.Second, 15*time.Second, 2*time.Second)
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	se.SetSrflxAcceptanceMinWait(200 * time.Millisecond)
	se.SetInterfaceFilter(func(n string) bool {
		return !strings.HasPrefix(n, "docker") && !strings.HasPrefix(n, "veth") && !strings.HasPrefix(n, "br-")
	})
	se.SetSCTPMaxReceiveBufferSize(4 << 20) // com 1 MB, arquivos ficam lentos em redes distantes
	se.SetIncludeLoopbackCandidate(os.Getenv("RIFTY_LOOPBACK") != "")
	return webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{ICEServers: a.ice})
}

// sdpCompleta espera (com limite) os endereços possíveis deste PC.
func sdpCompleta(pc *webrtc.PeerConnection, d webrtc.SessionDescription) (string, error) {
	ok := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(d); err != nil {
		return "", err
	}
	select {
	case <-ok:
	case <-time.After(4 * time.Second):
	}
	return pc.LocalDescription().SDP, nil
}

// enlace é a conexão direta já com a cifra própria por cima da do WebRTC.
type enlace struct {
	pc       *webrtc.PeerConnection
	ctl, tel *webrtc.DataChannel
	ctlEnv   *fluxo
	ctlRec   *fluxo
	telF     *fluxo
	arqEnv   *fluxo
	arqRec   *fluxo
	arq      *canalArq
}

func (e *enlace) cifrar(k *chaves, sid, rv, rh, pk []byte, anfitriao bool) {
	extra := [][]byte{sid, rv, rh}
	if pk != nil { // com senha, só quem sabe a senha chega às chaves da sessão
		extra = append(extra, pk)
	}
	f := func(r string) *fluxo { return &fluxo{aead: novoAEAD(derivar(k.raiz, r, extra...))} }
	v, h := f("ctl visitante"), f("ctl anfitriao")
	e.ctlEnv, e.ctlRec = v, h
	if anfitriao {
		e.ctlEnv, e.ctlRec = h, v
	}
	e.telF = f("tela")
	e.arqEnv, e.arqRec = f("arq visitante"), f("arq anfitriao")
	if anfitriao {
		e.arqEnv, e.arqRec = e.arqRec, e.arqEnv
	}
}

func (e *enlace) comando(c comando) {
	if e.ctl == nil {
		return
	}
	b, _ := json.Marshal(c)
	e.ctlEnv.selarEnviar(b, e.ctl.Send)
}

// ---------- quem é acessado ----------

type anfitriao struct {
	enlace
	a          *app
	k          *chaves
	sid        []byte
	rv, rh     []byte
	pk, mac    []byte // só na entrada com senha
	nome, so   string
	estado     string // pedido, conectando, ativo
	controle   bool
	chat       bool      // quem acessa sabe conversar
	avisa      bool      // mostra na tela que há alguém conectado
	porFora    bool      // o pedido já foi avisado sem a janelinha
	nasceu     time.Time // quando pediu
	visto      time.Time // última vez que repetiu o pedido
	hist       *acesso
	resposta   string
	negociando bool

	fim      chan struct{}
	umaVez   sync.Once
	ritmo    *ritmo
	mk       *mickey // modo Mickey (este lado injeta)
	mkMu     sync.Mutex
	soMickey bool // o pedido veio do modo mouse e teclado (só aceitar/recusar)
	telaMu   sync.Mutex
	monitor  int
	refazer  bool
	png      bool // quem vê entende PNG
	meia     bool // quem vê tem uma tela pequena: manda na metade do tamanho
	comecou  sync.Once
	pronto   chan struct{}

	clipMu        sync.Mutex
	clipMarca     string // o que nós mesmos pusemos na área de transferência
	ultimaEntrada time.Time
}

func novoAnfitriao(a *app, k *chaves, sid, rv, rh []byte, nome, so string, mickey bool) *anfitriao {
	return &anfitriao{a: a, k: k, sid: sid, rv: rv, rh: rh, nome: nome, so: so, soMickey: mickey,
		estado: "pedido", avisa: true, nasceu: time.Now(), visto: time.Now(), fim: make(chan struct{}), ritmo: novoRitmo(), pronto: make(chan struct{})}
}

// vigiar desiste se a conexão direta não abrir a tempo.
func (s *anfitriao) vigiar() {
	time.AfterFunc(45*time.Second, func() {
		select {
		case <-s.pronto:
		case <-s.fim:
		default:
			s.encerrar("a conexão direta não foi possível")
		}
	})
}

func (a *app) recebido(k *chaves, b []byte) {
	var r recado
	if json.Unmarshal(b, &r) != nil || len(r.Sid) != 16 {
		return
	}
	sid := string(r.Sid)
	resp := topicoResposta(k, r.Sid)
	a.mu.Lock()
	s := a.entrada
	antigo := a.antigos[sid]
	a.mu.Unlock()

	if r.T == "ping" {
		a.mu.Lock()
		a.pongs++
		n := a.pongs
		a.mu.Unlock()
		if n <= 20 {
			a.enviar(k, resp, recado{T: "pong", Sid: r.Sid, Info: a.minhaInfo()})
		}
		return
	}
	if r.T == "prova" || r.T == "ola" && r.Modo == "senha" {
		if antigo != "" {
			a.enviar(k, resp, recado{T: antigo, Sid: r.Sid})
			return
		}
		a.entrarComSenha(k, r, resp)
		return
	}
	switch r.T {
	case "desisti": // cancelou antes de conectar
		if s != nil && string(s.sid) == sid {
			a.mu.Lock()
			e := s.estado
			a.mu.Unlock()
			if e != "ativo" {
				go s.encerrar("desistiu")
			}
		}
	case "ola":
		if s != nil && string(s.sid) == sid {
			a.mu.Lock()
			e := s.estado
			s.visto = time.Now()
			a.mu.Unlock()
			if e == "pedido" {
				a.enviar(k, resp, recado{T: "espera", Sid: r.Sid, Nome: a.nome, SO: nomeSO()})
			} else {
				a.enviar(k, resp, recado{T: "aceito", Sid: r.Sid, Rnd: s.rh, Nome: a.nome, SO: nomeSO()})
			}
			return
		}
		if antigo != "" {
			a.enviar(k, resp, recado{T: antigo, Sid: r.Sid})
			return
		}
		if len(r.Rnd) != 32 {
			return
		}
		n := novoAnfitriao(a, k, r.Sid, r.Rnd, aleatorio(32), limpar(r.Nome, 40), limpar(r.SO, 20), r.Mickey)
		n.chat = r.Chat
		a.mu.Lock()
		if falta := time.Until(a.pausa); falta > 0 { // acabaram de recusar: não fica insistindo na tela
			a.mu.Unlock()
			a.enviar(k, resp, recado{T: "recusado", Sid: r.Sid, Espera: int(falta.Seconds()) + 1})
			return
		}
		if a.cfg.SemPedido { // só aceita entrada com senha
			a.mu.Unlock()
			t := "recusado"
			if r.Chat { // versões antigas não conhecem este aviso
				t = "sem_pedido"
			}
			a.enviar(k, resp, recado{T: t, Sid: r.Sid})
			return
		}
		if a.entrada != nil {
			a.mu.Unlock()
			a.enviar(k, resp, recado{T: "ocupado", Sid: r.Sid})
			return
		}
		a.entrada = n
		a.mu.Unlock()
		a.enviar(k, resp, recado{T: "espera", Sid: r.Sid, Nome: a.nome, SO: nomeSO()})
		registrar("%s (%s) pediu acesso", n.nome, n.so)
		a.mexerIlha()
		a.estadoTudo()
		go n.esperarResposta()
	case "oferta":
		if s == nil || string(s.sid) != sid {
			if antigo != "" { // caiu aqui antes de conectar: avisa logo
				a.enviar(k, resp, recado{T: antigo, Sid: r.Sid})
			}
			return
		}
		a.mu.Lock()
		if s.estado == "pedido" {
			a.mu.Unlock()
			return
		}
		pronta := s.resposta
		comecar := !s.negociando
		s.negociando = true
		a.mu.Unlock()
		if pronta != "" {
			a.enviar(k, resp, recado{T: "resposta", Sid: r.Sid, SDP: pronta})
		} else if comecar {
			go s.negociar(r.SDP)
		}
	}
}

// esperarResposta recolhe o pedido se ninguém responder ou se quem pediu sumir.
func (s *anfitriao) esperarResposta() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.fim:
			return
		case <-t.C:
		}
		s.a.mu.Lock()
		vale := s.a.entrada == s && s.estado == "pedido"
		sumiu, venceu := time.Since(s.visto) > 12*time.Second, time.Since(s.nasceu) > prazoPedido
		s.a.mu.Unlock()
		switch {
		case !vale:
			return
		case sumiu:
			s.encerrar("desistiu")
			return
		case venceu:
			s.a.decidir(false, false)
			return
		}
	}
}

func esperaCurta(s int) string {
	if s < 60 {
		return fmt.Sprintf("%d s", s)
	}
	return fmt.Sprintf("%d min", (s+59)/60)
}

func (a *app) lembrar(sid []byte, como string) {
	if len(a.antigos) > 200 {
		a.antigos = map[string]string{}
	}
	a.antigos[string(sid)] = como
}

// decidir responde ao pedido que está na tela.
func (a *app) decidir(aceita, controle bool) {
	a.mu.Lock()
	s := a.entrada
	if s == nil || s.estado != "pedido" {
		a.mu.Unlock()
		return
	}
	resp := topicoResposta(s.k, s.sid)
	if !aceita {
		a.entrada = nil
		a.lembrar(s.sid, "recusado")
		if time.Since(a.pausa) > 10*time.Minute {
			a.recusas = 0
		}
		a.pausa = time.Now().Add([]time.Duration{0, 10 * time.Second, time.Minute, 5 * time.Minute}[min(a.recusas, 3)])
		a.recusas++
		a.mu.Unlock()
		s.umaVez.Do(func() { close(s.fim) })
		a.enviar(s.k, resp, recado{T: "recusado", Sid: s.sid})
		a.mexerIlha()
		a.estadoTudo()
		return
	}
	s.estado, s.controle = "conectando", controle
	a.recusas = 0
	a.mu.Unlock()
	a.enviar(s.k, resp, recado{T: "aceito", Sid: s.sid, Rnd: s.rh, Nome: a.nome, SO: nomeSO()})
	a.mexerIlha()
	a.estadoTudo()
	s.vigiar()
}

func (s *anfitriao) negociar(sdp string) {
	pc, err := s.a.novaPC()
	if err != nil {
		s.encerrar(err.Error())
		return
	}
	s.cifrar(s.k, s.sid, s.rv, s.rh, s.pk, true)
	s.a.mu.Lock()
	s.pc = pc
	s.a.mu.Unlock()
	var mu sync.Mutex
	abertos := 0
	pc.OnDataChannel(func(d *webrtc.DataChannel) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case d.Label() == "ctl" && s.ctl == nil:
			s.ctl = d
			d.OnMessage(func(m webrtc.DataChannelMessage) {
				b, err := s.ctlRec.abrir(m.Data)
				if err != nil {
					s.encerrar("mensagem inválida")
					return
				}
				s.comando2(b)
			})
		case d.Label() == "tela" && s.tel == nil:
			s.tel = d
		case d.Label() == "arq" && s.arq == nil && s.controle:
			s.arq = novoCanalArq(d, s.arqEnv, s.arqRec, s.fim, 0)
			s.prepararArq()
			s.arq.ligar(func() { s.encerrar("mensagem inválida") })
			return
		default:
			return
		}
		d.OnOpen(func() {
			mu.Lock()
			abertos++
			t := abertos == 2
			mu.Unlock()
			if t {
				s.comecou.Do(func() { close(s.pronto); go s.transmitir() })
			}
		})
	})
	pc.OnConnectionStateChange(func(e webrtc.PeerConnectionState) {
		if e == webrtc.PeerConnectionStateFailed || e == webrtc.PeerConnectionStateClosed {
			go s.encerrar(caiuARede)
		}
	})
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sdp}); err != nil {
		s.encerrar(err.Error())
		return
	}
	r, err := pc.CreateAnswer(nil)
	if err == nil {
		sdp, err = sdpCompleta(pc, r)
	}
	if err != nil {
		s.encerrar(err.Error())
		return
	}
	s.a.mu.Lock()
	s.resposta = sdp
	s.a.mu.Unlock()
	s.a.enviar(s.k, topicoResposta(s.k, s.sid), recado{T: "resposta", Sid: s.sid, SDP: sdp})
}

const (
	saiuPorLa = "o outro lado desconectou"
	caiuARede = "a conexão caiu"
)

func (s *anfitriao) encerrar(motivo string) {
	s.umaVez.Do(func() {
		close(s.fim)
		registrar("acesso de %s encerrado: %s", s.nome, motivo)
		s.fecharMickey()
		s.a.conversas["entrada"].desligar(s)
		s.a.mu.Lock()
		if s.avisa && s.estado == "ativo" && s.a.entrada == s {
			t := "Acesso encerrado"
			switch motivo {
			case saiuPorLa:
				t = s.nome + " desconectou"
			case caiuARede:
				t = "A conexão com " + s.nome + " caiu"
			}
			s.a.ilha.adeus, s.a.ilha.adeusAte = t, time.Now().Add(tempoDespedir)
		}
		s.a.ilha.recado = ""
		h := s.hist
		if s.a.entrada == s {
			s.a.entrada = nil
		}
		s.a.lembrar(s.sid, "recusado")
		pc := s.pc
		s.a.mu.Unlock()
		if h != nil {
			s.a.acessos.terminar(h)
			s.a.hub.json(agora(s.a.acessos.lista))
		}
		s.a.mexerIlha()
		s.a.estadoTudo()
		s.arq.encerrar()
		if pc != nil {
			select {
			case <-s.pronto:
				s.enlace.comando(comando{T: "fim", C: motivo})
				time.Sleep(200 * time.Millisecond)
			default:
			}
			pc.Close()
		}
	})
}

var filaCmd = 256

func (s *anfitriao) comando2(b []byte) {
	var c comando
	if json.Unmarshal(b, &c) != nil {
		return
	}
	if s.a.conversas["entrada"].recebeu(c) {
		return
	}
	if strings.HasPrefix(c.T, "mk-") {
		s.tratarMickey(c)
		return
	}
	switch c.T {
	case "ack":
		s.ritmo.confirmar(c.N)
	case "monitor":
		s.telaMu.Lock()
		s.monitor = int(c.N)
		s.telaMu.Unlock()
		s.ritmo.mexeu(true)
	case "refazer": // a janela de quem vê foi reaberta
		s.telaMu.Lock()
		s.refazer = true
		s.telaMu.Unlock()
		s.ritmo.refazer()
	case "reduzir":
		s.telaMu.Lock()
		s.meia = c.V
		s.telaMu.Unlock()
		s.ritmo.mexeu(true)
	case "qualidade":
		s.telaMu.Lock()
		s.png = c.V
		s.telaMu.Unlock()
		s.ritmo.escolher(c.C)
	case "fim":
		go s.encerrar(saiuPorLa)
	case "trazer":
		if s.controle && s.arq.aberto() {
			go s.entregarCopiado()
		}
	default:
		if s.controle {
			s.clipMu.Lock()
			s.ultimaEntrada = time.Now()
			s.clipMu.Unlock()
			s.a.controle(s, c)
		}
	}
}

// tratarMickey cuida do modo Mickey no lado controlado (que injeta).
func (s *anfitriao) tratarMickey(c comando) {
	switch c.T {
	case "mk-iniciar":
		if !s.controle {
			s.enlace.comando(comando{T: "mk-erro", C: "Para compartilhar o mouse e o teclado, aceite o acesso com Controlar (não só ver a tela)."})
			return
		}
		s.mkMu.Lock()
		if s.mk == nil {
			if m, err := iniciarClienteMk(s.enlace.comando); err == nil {
				s.mk = m
				s.a.conversas["entrada"].desligar(s) // no modo Mickey não há chat
				s.enlace.comando(comando{T: "mk-pronto"})
			} else {
				s.enlace.comando(comando{T: "mk-erro", C: err.Error()})
			}
		} else {
			s.enlace.comando(comando{T: "mk-pronto"})
		}
		s.mkMu.Unlock()
	case "mk-fim":
		s.fecharMickey()
	default:
		s.mkMu.Lock()
		m := s.mk
		s.mkMu.Unlock()
		if m != nil {
			m.Receber(c)
		}
	}
}

func (s *anfitriao) mickeyLigado() bool {
	s.mkMu.Lock()
	defer s.mkMu.Unlock()
	return s.mk != nil
}

func (s *anfitriao) fecharMickey() {
	s.mkMu.Lock()
	m := s.mk
	s.mk = nil
	s.mkMu.Unlock()
	if m != nil {
		m.Fechar()
	}
}

// controle aplica mouse e teclado; tudo passa por uma goroutine só.
type controlador struct {
	c chan comando
}

var (
	ctlMu sync.Mutex
	ctls  = map[*anfitriao]*controlador{}
)

func (a *app) controle(s *anfitriao, c comando) {
	ctlMu.Lock()
	k := ctls[s]
	if k == nil {
		select {
		case <-s.fim:
			ctlMu.Unlock()
			return
		default:
		}
		k = &controlador{make(chan comando, filaCmd)}
		ctls[s] = k
		go s.controlar(k)
	}
	ctlMu.Unlock()
	select {
	case k.c <- c:
	case <-s.fim:
	}
}

func (s *anfitriao) controlar(k *controlador) {
	defer func() { ctlMu.Lock(); delete(ctls, s); ctlMu.Unlock() }()
	runtime.LockOSThread() // o Windows liga alças de tela e teclado à thread
	defer runtime.UnlockOSThread()
	e, err := teimar(s.fim, novaEntrada)
	if err != nil {
		s.enlace.comando(comando{T: "erro", C: "Dá pra ver, mas não controlar: " + err.Error()})
		for {
			select {
			case <-k.c:
			case <-s.fim:
				return
			}
		}
	}
	baixas := map[string]bool{}
	botoes := map[int]bool{}
	soltar := func() {
		for t := range baixas {
			e.Tecla(teclas[t], false)
		}
		for b := range botoes {
			e.Botao(b, false)
		}
		baixas, botoes = map[string]bool{}, map[int]bool{}
	}
	// nada pode ficar "preso" quando a sessão acaba
	defer func() { soltar(); e.Fechar() }()
	for {
		var c comando
		select {
		case c = <-k.c:
		case <-s.fim:
			return
		}
		switch c.T {
		case "mover":
			s.telaMu.Lock()
			m := s.monitor
			s.telaMu.Unlock()
			e.Mover(m, uint16(max(0, min(65535, c.X))), uint16(max(0, min(65535, c.Y))))
		case "botao":
			if c.B < 0 || c.B > 2 || botoes[c.B] == c.V {
				continue
			}
			if c.V {
				botoes[c.B] = true
			} else {
				delete(botoes, c.B)
			}
			e.Botao(c.B, c.V)
		case "roda":
			e.Roda(max(-10, min(10, c.X)), max(-10, min(10, c.Y)))
		case "tecla":
			t, ok := teclas[c.C]
			if !ok || !c.V && !baixas[c.C] {
				continue
			}
			if c.V && baixas[c.C] && runtime.GOOS == "linux" {
				continue // no Linux o próprio sistema repete a tecla
			}
			if c.V {
				baixas[c.C] = true
			} else {
				delete(baixas, c.C)
			}
			e.Tecla(t, c.V)
		case "soltar":
			soltar()
			continue
		}
		s.ritmo.mexeu(c.T != "mover")
	}
}

// teimar tenta abrir a tela ou o controle por alguns segundos: logo depois de
// ligar o PC ou trocar de sessão, o sistema pode recusar por um instante.
func teimar[T any](fim <-chan struct{}, abrir func() (T, error)) (T, error) {
	for i := 0; ; i++ {
		x, err := abrir()
		if err == nil || i == 8 {
			return x, err
		}
		select {
		case <-fim:
			return x, err
		case <-time.After(400 * time.Millisecond):
		}
	}
}

func (s *anfitriao) transmitir() {
	h := s.a.acessos.comecar(acesso{Nome: s.nome, SO: s.so, Senha: s.pk != nil, Controle: s.controle, Ini: time.Now()})
	s.a.mu.Lock()
	s.estado, s.hist = "ativo", h
	s.a.mu.Unlock()
	registrar("%s conectou neste computador (acesso %s)", s.nome, map[string]string{"senha": "não supervisionado", "normal": "normal"}[modoDe(s.pk != nil)])
	if s.chat {
		s.a.conversas["entrada"].ligar(s, s.nome, s.so, modoDe(s.pk != nil), s.nome+"|"+s.so, s.enlace.comando)
	}
	s.a.hub.json(agora(s.a.acessos.lista))
	s.a.mexerIlha()
	s.a.estadoTudo()
	runtime.LockOSThread() // no Windows, quem pega a tela é a mesma thread que devolve
	defer runtime.UnlockOSThread()
	defer manterAcordado()()
	cap, err := teimar(s.fim, novaCaptura)
	if err != nil {
		s.enlace.comando(comando{T: "erro", C: err.Error()})
		time.Sleep(300 * time.Millisecond)
		s.encerrar(err.Error())
		return
	}
	defer func() { cap.Fechar() }()
	if s.controle { // liga mouse e teclado já, para não perder a primeira tecla
		s.a.controle(s, comando{T: "soltar"})
		go s.vigiarClip()
	}
	info := func() {
		s.enlace.comando(comando{T: "info", Telas: cap.Monitores(), Controle: s.controle, Arq: s.controle, Chat: true})
	}
	info()

	var q, menor Quadro
	var cod codificador
	var falhou, reabriu time.Time
	avisei, mon, forma := false, 0, ""
	for {
		if s.mickeyLigado() { // modo Mickey: não transmite vídeo, só injeta
			select {
			case <-s.fim:
				return
			case <-time.After(200 * time.Millisecond):
			}
			continue
		}
		// em rede lenta cai o ritmo, não acumula atraso. Se a confirmação demora,
		// libera uma vaga em vez de congelar — recupera rápido de um ack perdido.
		if s.ritmo.cheio() {
			select {
			case <-s.ritmo.ack:
			case <-s.fim:
				return
			case <-time.After(400 * time.Millisecond):
				s.ritmo.destravar()
			}
			continue
		}
		ini := time.Now()
		s.telaMu.Lock()
		if s.monitor != mon || s.refazer {
			mon, s.refazer = s.monitor, false
			cod.reiniciar()
		}
		png, meia := s.png, s.meia
		s.telaMu.Unlock()
		qj, final, _ := s.ritmo.ajuste()
		if err := cap.Capturar(mon, &q); err != nil {
			if falhou.IsZero() {
				falhou, reabriu = ini, ini
			}
			if time.Since(reabriu) > 3*time.Second {
				if reabriu == falhou {
					registrar("captura: %v; reabrindo", err)
				}
				reabriu = time.Now()
				if c2, e2 := novaCaptura(); e2 == nil {
					cap.Fechar()
					cap = c2
				}
			}
			if !avisei && time.Since(falhou) > 2500*time.Millisecond {
				avisei = true
				s.enlace.comando(comando{T: "aviso", C: "A tela do outro computador está apagada ou bloqueada. Mexa o mouse; se não voltar, alguém precisa desbloquear lá."})
			}
			select {
			case <-s.fim:
				return
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		if avisei {
			avisei = false
			s.enlace.comando(comando{T: "aviso"})
			info()
		}
		falhou = time.Time{}
		quadro := &q
		if meia && q.W > 640 {
			q.metade(&menor)
			quadro = &menor
		}
		if b := cod.quadro(quadro, qj, final, png); b != nil {
			if err := s.mandarQuadro(s.ritmo.proximo(), b); err != nil {
				s.encerrar("falha no envio")
				return
			}
		}
		if f := cap.Cursor(); f != forma && f != "" {
			forma = f
			s.enlace.comando(comando{T: "cursor", C: f})
		}
		if !s.ritmo.esperar(ini, s.fim) {
			return
		}
	}
}

const pedaco = 16000

func (s *anfitriao) mandarQuadro(n uint32, b []byte) error {
	b = append(binary.BigEndian.AppendUint32(nil, n), b...)
	for len(b) > 0 {
		t := min(pedaco, len(b))
		p := append([]byte{0}, b[:t]...)
		b = b[t:]
		if len(b) == 0 {
			p[0] = 1
		}
		for s.tel.BufferedAmount() > 4<<20 {
			select {
			case <-s.fim:
				return errors.New("fim")
			case <-time.After(5 * time.Millisecond):
			}
		}
		if err := s.telF.selarEnviar(p, s.tel.Send); err != nil {
			return err
		}
	}
	return nil
}

// ---------- quem acessa ----------

type visitante struct {
	enlace
	a       *app
	k       *chaves
	sid     []byte
	fase    string
	nome    string
	so      string
	fim     chan struct{}
	umaVez  sync.Once
	info    *comando
	via     string
	senha   string
	mk      *mickey // modo Mickey (este lado captura)
	mkMu    sync.Mutex
	mkModo  bool // conexão só para o modo Mickey (sem vídeo)
	mkBorda byte

	codigo    string
	salvo     string    // id na agenda, se estiver salvo
	guardada  *senha    // senha salva
	guardar   bool      // guardar a senha se ela der certo
	usada     *senha    // a que deu certo nesta sessão
	volta     time.Time // caiu e está tentando voltar até esta hora
	nomeAntes string

	tm     sync.Mutex // área de transferência e teclado
	mods   map[string]bool
	baixa  string
	segura bool
	fila   []comando
	sinc   string // o que está igual nos dois lados
	pediu  string
	mexeu  int
}

// pedidoConexao junta o que o painel manda ao conectar.
type pedidoConexao struct {
	codigo, senha, pc string
	guardada          *senha
	guardar           bool
	mickey            bool // conectar só para o modo Mickey (sem vídeo)
	borda             byte
}

func (a *app) conectar(p pedidoConexao) error {
	c, err := normalizarCodigo(p.codigo)
	if err != nil {
		return err
	}
	if p.pc == "" { // digitaram o código de um computador salvo
		a.pcs.mu.Lock()
		if o := a.pcs.porCodigo(c); o != nil {
			p.pc = o.ID
		}
		a.pcs.mu.Unlock()
	}
	a.mu.Lock()
	if a.saida != nil {
		a.mu.Unlock()
		return errors.New("você já tem uma conexão aberta")
	}
	if c == a.codigo {
		a.mu.Unlock()
		return errors.New("esse é o código deste computador; digite o do outro")
	}
	v := &visitante{a: a, senha: p.senha, sid: aleatorio(16), fase: "Procurando o outro computador…", fim: make(chan struct{}),
		codigo: c, salvo: p.pc, guardada: p.guardada, guardar: p.guardar, mkModo: p.mickey, mkBorda: p.borda, mods: map[string]bool{}}
	a.saida = v
	a.mu.Unlock()
	a.estadoTudo()
	go v.rodar(c)
	return nil
}

func (v *visitante) definir(fase string) {
	v.a.mu.Lock()
	if v.volta.IsZero() { // voltando de uma queda, o texto fica o mesmo
		v.fase = fase
	}
	v.a.mu.Unlock()
	v.a.estadoTudo()
}

func (v *visitante) encerrar(motivo string) { v.encerrarPedindo(motivo, false) }

// ligarMickey começa o modo Mickey com este computador como o que captura o
// mouse/teclado; o outro lado passa a receber e injetar.
func (v *visitante) ligarMickey(borda byte) {
	v.mkMu.Lock()
	v.mkBorda = borda
	v.mkMu.Unlock()
	// avisa o outro lado; só começo a capturar quando ele responder "pronto"
	v.enlace.comando(comando{T: "mk-iniciar"})
	v.a.hub.json(map[string]string{"t": "mickey", "fase": "aguardando"})
}

// mudarBorda troca ao vivo a borda por onde o cursor passa para o outro PC
// (0 = nenhuma: conectado mas sem compartilhar).
func (v *visitante) mudarBorda(b byte) {
	v.mkMu.Lock()
	v.mkBorda = b
	m := v.mk
	v.mkMu.Unlock()
	if m != nil {
		m.setBorda(b)
	}
	v.a.estadoTudo()
}

// mickeyPronto é chamado quando o outro lado confirma que está pronto para receber.
func (v *visitante) mickeyPronto() {
	v.mkMu.Lock()
	if v.mk != nil {
		v.mkMu.Unlock()
		return
	}
	m, err := iniciarServidorMk(v.enlace.comando, v.mkBorda)
	if err != nil {
		v.mkMu.Unlock()
		v.a.hub.json(map[string]string{"t": "mickey", "fase": "erro", "erro": err.Error()})
		v.enlace.comando(comando{T: "mk-fim"})
		return
	}
	v.mk = m
	v.mkMu.Unlock()
	v.a.hub.json(map[string]string{"t": "mickey", "fase": "ligado"})
}

func (v *visitante) desligarMickey() {
	v.mkMu.Lock()
	m := v.mk
	v.mk = nil
	v.mkMu.Unlock()
	if m != nil {
		v.enlace.comando(comando{T: "mk-fim"})
		m.Fechar()
	}
	v.a.hub.json(map[string]string{"t": "mickey", "fase": "desligado"})
}

const insistencia = 5 * time.Minute

// caiu trata falha de rede. Se a entrada foi com senha, tenta voltar sozinho por
// alguns minutos: cobre Wi-Fi que piscou, troca de rede e PC reiniciando.
func (v *visitante) caiu(motivo string) {
	v.a.mu.Lock()
	ate, senha := v.volta, v.usada
	if ate.IsZero() && v.usada != nil && v.fase == "ativo" {
		ate = time.Now().Add(insistencia)
	}
	v.a.mu.Unlock()
	if senha == nil {
		senha = v.guardada
	}
	if senha == nil || !time.Now().Before(ate) {
		v.encerrar(motivo)
		return
	}
	v.umaVez.Do(func() {
		close(v.fim)
		a := v.a
		n := &visitante{a: a, sid: aleatorio(16), fim: make(chan struct{}), codigo: v.codigo, salvo: v.salvo, guardada: senha,
			mods: map[string]bool{}, volta: ate, nomeAntes: v.nomeAntes, mkModo: v.mkModo, mkBorda: v.mkBorda}
		a.mu.Lock()
		if n.nomeAntes == "" {
			n.nomeAntes = v.nome
		}
		n.fase = "A conexão com " + n.nomeAntes + " caiu. Tentando voltar…"
		meu := a.saida == v
		if meu {
			a.saida = n
		}
		pc, antes := v.pc, v.fase != "ativo"
		a.mu.Unlock()
		a.conversas["saida"].desligar(v)
		if antes {
			v.desistir()
		}
		v.arq.encerrar()
		if pc != nil {
			go pc.Close()
		}
		if meu {
			a.estadoTudo()
			go n.rodar(n.codigo)
		}
	})
}

// encerrarPedindo avisa o painel e, se for o caso, pede a senha de novo.
func (v *visitante) encerrarPedindo(motivo string, senha bool) {
	v.umaVez.Do(func() {
		close(v.fim)
		v.mkMu.Lock()
		if v.mk != nil {
			v.mk.Fechar()
			v.mk = nil
		}
		v.mkMu.Unlock()
		v.a.mu.Lock()
		if v.a.saida == v {
			v.a.saida = nil
		}
		pc, antes := v.pc, v.fase != "ativo"
		v.a.mu.Unlock()
		v.a.conversas["saida"].desligar(v)
		if antes {
			v.desistir()
		}
		v.a.hub.json(map[string]interface{}{"t": "encerrada", "motivo": motivo, "pc": v.salvo, "senha": senha})
		v.a.estadoTudo()
		v.arq.encerrar()
		if pc != nil {
			if v.ctl != nil && v.ctl.ReadyState() == webrtc.DataChannelStateOpen {
				v.enlace.comando(comando{T: "fim"})
				time.Sleep(200 * time.Millisecond)
			}
			pc.Close()
		}
	})
}

// desistir avisa o outro lado para recolher o pedido já, em vez de deixar a
// pergunta na tela de alguém ou a vaga ocupada até o prazo acabar.
func (v *visitante) desistir() {
	v.a.mu.Lock()
	k := v.k
	v.a.mu.Unlock()
	if k != nil {
		v.a.enviar(k, k.topico, recado{T: "desisti", Sid: v.sid})
	}
}

func (v *visitante) rodar(codigo string) {
	if !v.volta.IsZero() {
		select {
		case <-v.fim:
			return
		case <-time.After(2 * time.Second):
		}
	}
	k := chavesDoCodigo(codigo) // lento de propósito
	v.a.mu.Lock()
	v.k = k
	v.a.mu.Unlock()
	select {
	case <-v.fim: // cancelaram enquanto isso
		return
	default:
	}
	rec := make(chan recado, 16)
	cancelar := v.a.bus.assinar(topicoResposta(v.k, v.sid), v.k, func(b []byte) {
		var r recado
		if json.Unmarshal(b, &r) == nil && string(r.Sid) == string(v.sid) {
			select {
			case rec <- r:
			default:
			}
		}
	})
	defer cancelar()
	rv := aleatorio(32)
	pend := recado{T: "ola", Sid: v.sid, Rnd: rv, Nome: v.a.nome, SO: nomeSO(), Chat: true, Mickey: v.mkModo}
	comSenha := v.senha != "" || v.guardada != nil
	if comSenha {
		pend.Modo = "senha"
	}
	var usada *senha
	v.a.enviar(v.k, v.k.topico, pend)
	tique := time.NewTicker(2 * time.Second)
	defer tique.Stop()
	limite := time.After(25 * time.Second)
	var rh, pk, rhs []byte
	for rh == nil {
		select {
		case <-v.fim:
			return
		case <-tique.C:
			v.a.enviar(v.k, v.k.topico, pend)
		case <-limite:
			v.a.mu.Lock()
			achou := v.nome != ""
			v.a.mu.Unlock()
			if achou {
				v.caiu("Ninguém aceitou o pedido no outro computador.")
			} else {
				v.caiu("Não achei esse código. Confira se o outro computador está ligado, com o Rifty rodando, se o código está certo e se os dois têm internet ou estão na mesma rede.")
			}
			return
		case r := <-rec:
			switch r.T {
			case "desafio":
				if !comSenha || pk != nil || len(r.Rnd) != 32 || len(r.Sal) != 16 {
					continue
				}
				v.a.mu.Lock()
				v.nome, v.so = limpar(r.Nome, 40), limpar(r.SO, 20)
				v.a.mu.Unlock()
				v.definir("Conferindo a senha…")
				if v.guardada != nil {
					if string(v.guardada.Sal) != string(r.Sal) {
						v.encerrarPedindo("A senha desse computador mudou. Digite a nova.", true)
						return
					}
					pk = v.guardada.Chave
				} else {
					pk = chaveDaSenha(v.senha, r.Sal)
				}
				rhs, v.senha = r.Rnd, "" // não precisa mais do texto
				usada = &senha{r.Sal, pk}
				pend = recado{T: "prova", Sid: v.sid, Mac: prova(pk, "visitante", v.sid, rv, rhs)}
				v.a.enviar(v.k, v.k.topico, pend)
				continue
			case "sem_senha":
				v.encerrar("O outro computador não tem acesso com senha ligado. Ligue lá no painel ou deixe a senha em branco para pedir acesso.")
				return
			case "senha_errada":
				v.encerrarPedindo("Senha errada. Depois de 5 erros seguidos, o outro computador bloqueia novas tentativas por um tempo.", true)
				return
			case "bloqueado":
				v.encerrar("Muitas senhas erradas. O outro computador bloqueou as tentativas por um tempo; espere alguns minutos.")
				return
			}
			if comSenha && (r.T == "espera" || r.T == "aceito") {
				// quem responde também precisa provar que sabe a senha
				if pk == nil {
					v.encerrar("O Rifty do outro computador é antigo e não aceita senha. Atualize ele para a versão 0.5.")
					return
				}
				if r.T != "aceito" || string(r.Rnd) != string(rhs) || !hmac.Equal(r.Mac, prova(pk, "anfitriao", v.sid, rv, rhs)) {
					continue
				}
			}
			switch r.T {
			case "espera", "aceito":
				v.a.mu.Lock()
				novo := v.nome == ""
				v.nome, v.so = limpar(r.Nome, 40), limpar(r.SO, 20)
				if v.nome == "" {
					v.nome = "Computador"
				}
				v.a.mu.Unlock()
				if r.T == "aceito" && len(r.Rnd) == 32 {
					rh = r.Rnd
				} else if novo {
					limite = time.After(100 * time.Second)
					v.definir("Encontrado! Esperando aceitarem em " + v.nome + "…")
				}
			case "recusado":
				if r.Espera > 0 {
					v.encerrar("O outro computador recusou há pouco. Dá para pedir de novo em " + esperaCurta(r.Espera) + ".")
					return
				}
				v.encerrar("O acesso foi recusado no outro computador.")
				return
			case "sem_pedido":
				v.encerrarPedindo("Esse computador só aceita o acesso não supervisionado. Entre com a senha dele.", true)
				return
			case "ocupado":
				v.caiu("O outro computador já está sendo acessado por alguém.")
				return
			}
		}
	}
	v.a.mu.Lock()
	v.usada = usada
	v.a.mu.Unlock()
	if v.salvo != "" && v.guardar && usada != nil {
		v.a.pcs.mudar(v.salvo, func(c *computador) { c.Senha = usada })
	}
	v.definir("Abrindo a conexão direta…")
	pc, err := v.a.novaPC()
	if err != nil {
		v.encerrar(err.Error())
		return
	}
	v.cifrar(v.k, v.sid, rv, rh, pk, false)
	ordenado := true
	ctl, e1 := pc.CreateDataChannel("ctl", &webrtc.DataChannelInit{Ordered: &ordenado})
	tel, e2 := pc.CreateDataChannel("tela", &webrtc.DataChannelInit{Ordered: &ordenado})
	arq, e3 := pc.CreateDataChannel("arq", &webrtc.DataChannelInit{Ordered: &ordenado})
	if e1 == nil {
		e1 = e3
	}
	if e1 != nil || e2 != nil {
		pc.Close()
		v.encerrar(fmt.Sprint(e1, e2))
		return
	}
	v.a.mu.Lock()
	v.pc, v.ctl, v.tel = pc, ctl, tel
	v.a.mu.Unlock()
	v.arq = novoCanalArq(arq, v.arqEnv, v.arqRec, v.fim, 1)
	v.prepararArq()
	v.arq.ligar(func() { v.encerrar("mensagem inválida") })
	conectado := make(chan struct{})
	var uma sync.Once
	ctl.OnMessage(func(m webrtc.DataChannelMessage) {
		b, err := v.ctlRec.abrir(m.Data)
		if err != nil {
			go v.encerrar("mensagem inválida")
			return
		}
		var c comando
		if json.Unmarshal(b, &c) != nil {
			return
		}
		switch c.T {
		case "info":
			v.a.mu.Lock()
			v.info, v.via = &c, v.caminho()
			nova := v.fase != "ativo"
			v.fase, v.volta = "ativo", time.Time{}
			nome, so, senha := v.nome, v.so, v.usada != nil
			v.a.mu.Unlock()
			if nova && c.Chat && !v.mkModo { // no modo Mickey não há chat, só mouse/teclado
				v.a.conversas["saida"].ligar(v, nome, so, modoDe(senha), v.codigo, v.enlace.comando)
			}
			if nova && v.mkModo { // conexão só para o Mickey: liga o compartilhamento
				go v.ligarMickey(v.mkBorda)
			}
			if v.salvo != "" {
				go v.a.pcs.mudar(v.salvo, func(c *computador) { c.Acesso = time.Now() })
			}
			uma.Do(func() { close(conectado) })
			v.a.estadoTudo()
		case "fim":
			m := limpar(c.C, 300)
			if m == "" {
				m = "Desconectado pelo outro computador."
			}
			go v.encerrar(m)
		case "chat", "recebi", "leu", "digitando":
			v.a.conversas["saida"].recebeu(c)
		case "copiou":
			v.copiou(c)
		case "cursor":
			v.a.hub.json(map[string]string{"t": "cursor", "c": limpar(c.C, 20)})
		case "aviso", "erro":
			v.a.hub.json(map[string]interface{}{"t": c.T, "texto": limpar(c.C, 300)})
		case "mk-pronto":
			v.mickeyPronto()
		case "mk-sai", "mk-clip":
			v.mkMu.Lock()
			m := v.mk
			v.mkMu.Unlock()
			if m != nil {
				m.Receber(c)
			}
		case "mk-erro":
			v.a.hub.json(map[string]string{"t": "mickey", "fase": "erro", "erro": limpar(c.C, 300)})
			go v.encerrar("")
		}
	})
	var quadro []byte
	tel.OnMessage(func(m webrtc.DataChannelMessage) {
		b, err := v.telF.abrir(m.Data)
		if err != nil || len(b) < 1 || len(quadro) > 64<<20 {
			go v.encerrar("imagem inválida")
			return
		}
		quadro = append(quadro, b[1:]...)
		if b[0] == 1 {
			v.a.hub.quadro(quadro)
			quadro = nil
		}
	})
	pc.OnConnectionStateChange(func(e webrtc.PeerConnectionState) {
		if e == webrtc.PeerConnectionStateFailed || e == webrtc.PeerConnectionStateClosed {
			go func() {
				select {
				case <-conectado:
					v.caiu("A conexão caiu.")
				default:
					v.caiu(semDireta)
				}
			}()
		}
		select {
		case <-conectado: // avisa antes de desistir; some se a rede voltar
			if e == webrtc.PeerConnectionStateDisconnected {
				v.a.hub.json(map[string]string{"t": "aviso", "texto": "A rede está instável. Esperando voltar…"})
			} else if e == webrtc.PeerConnectionStateConnected {
				v.a.hub.json(map[string]string{"t": "aviso", "texto": ""})
			}
		default:
		}
	})
	of, err := pc.CreateOffer(nil)
	sdp := ""
	if err == nil {
		sdp, err = sdpCompleta(pc, of)
	}
	if err != nil {
		v.encerrar(err.Error())
		return
	}
	oferta := recado{T: "oferta", Sid: v.sid, SDP: sdp}
	v.a.enviar(v.k, v.k.topico, oferta)
	limite = time.After(40 * time.Second)
	respondido := false
	for {
		select {
		case <-v.fim:
			return
		case <-conectado:
			return
		case <-tique.C:
			if !respondido {
				v.a.enviar(v.k, v.k.topico, oferta)
			}
		case <-limite:
			v.caiu(semDireta)
			return
		case r := <-rec:
			if r.T == "recusado" {
				v.caiu("O outro computador não conseguiu abrir a conexão. Tente de novo.")
				return
			}
			if r.T == "resposta" && !respondido {
				respondido = true
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: r.SDP}); err != nil {
					v.encerrar(err.Error())
					return
				}
			}
		}
	}
}

const semDireta = "Os computadores se acharam, mas as redes bloquearam a conexão direta. Isso acontece com alguns CGNATs e redes de empresa; a saída é usar um TURN (veja o LEIA-ME)."

// caminho diz se a conexão é local, direta pela internet ou via TURN.
func (v *visitante) caminho() string {
	s := v.pc.SCTP()
	if s == nil || s.Transport() == nil || s.Transport().ICETransport() == nil {
		return ""
	}
	p, err := s.Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || p == nil {
		return ""
	}
	if p.Local.Typ == webrtc.ICECandidateTypeRelay || p.Remote.Typ == webrtc.ICECandidateTypeRelay {
		return "via TURN"
	}
	if ip := net.ParseIP(p.Remote.Address); ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
		return "rede local"
	} else if meu := net.ParseIP(p.Local.Address); ip != nil && meu != nil && ip.To4() == nil && meu.To4() == nil && string(ip[:8]) == string(meu[:8]) {
		return "rede local" // IPv6 público, mas do mesmo roteador
	}
	return "direta pela internet"
}
