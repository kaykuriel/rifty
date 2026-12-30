// Rifty: acesso remoto direto entre dois computadores (Linux e Windows).
package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed web
var web embed.FS

const versao = "1.0.13"

// brokers MQTT públicos de teste: servem só de ponto de encontro e só veem dados cifrados.
const brokersPadrao = "ssl://broker.emqx.io:8883,ssl://broker.hivemq.com:8883,ssl://test.mosquitto.org:8886"

type janela struct {
	c        *websocket.Conn
	fila     chan interface{} // []byte = quadro; agora = lido na hora de mandar; resto = JSON
	conversa bool             // só o chat, aberto pela janelinha de aviso
	lendo    map[string]bool  // conversas que estão na frente da pessoa
	aberta   map[string]bool  // conversas com o chat aberto nesta janela (independe de foco)
}

// agora é um estado que só se lê na hora de mandar. Quando duas coisas mudam
// juntas, a cópia velha poderia sair por último e a janela ficaria parada nela;
// lendo na saída, a última mensagem é sempre a mais nova.
type agora func() map[string]interface{}

type hub struct {
	mu sync.Mutex
	js map[*janela]bool
}

func (h *hub) mandar(m interface{}) { h.entregar(m, false) }

// conversa manda para o painel e também para as janelas que só têm o chat.
func (h *hub) conversa(m interface{}) { h.entregar(m, true) }

func (h *hub) entregar(m interface{}, todas bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for j := range h.js {
		if j.conversa && !todas {
			continue
		}
		select {
		case j.fila <- m:
		default:
			j.c.Close() // janela travada: ela reconecta sozinha
		}
	}
}

// passageiro manda algo que pode se perder (progresso de arquivo): se a janela
// está ocupada, pula, em vez de derrubar a conexão dela.
func (h *hub) passageiro(m interface{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for j := range h.js {
		if !j.conversa && len(j.fila) < cap(j.fila)/4 {
			j.fila <- m
		}
	}
}

// aberto diz se há um painel aberto (a janela do chat não conta).
func (h *hub) aberto() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for j := range h.js {
		if !j.conversa {
			return true
		}
	}
	return false
}

// algumAberto diz se alguma janela está com o chat deste lado aberto na frente.
func (h *hub) algumAberto(lado string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for j := range h.js {
		if j.aberta[lado] {
			return true
		}
	}
	return false
}

// soEsta fecha as outras janelas de chat. Só depois que a nova chegou: se a antiga
// fechasse antes, o navegador poderia encerrar junto e a nova não abriria.
func (h *hub) soEsta(j *janela) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for o := range h.js {
		if o != j && o.conversa {
			select {
			case o.fila <- map[string]string{"t": "fechar"}:
			default:
			}
		}
	}
}

func (h *hub) lendo(lado string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for j := range h.js {
		if j.lendo[lado] {
			return true
		}
	}
	return false
}

func (h *hub) json(m interface{}) { h.mandar(m) }
func (h *hub) quadro(b []byte)    { h.mandar(b) }

func (a *app) estadoAtual() map[string]interface{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	ok, tot := a.bus.internet()
	e := map[string]interface{}{"t": "estado", "codigo": a.codigo, "nome": a.nome, "so": nomeSO(), "temSenha": a.cfg.Senha != nil, "ipPub": a.ipPub, "ipLoc": ipLocal(), "sistema": a.sistema, "sempre": a.sempre,
		"internet": ok, "brokers": tot, "lan": a.bus.lan != nil, "versao": versao, "programa": euMesmo(),
		"semPedido": a.cfg.SemPedido, "avisarSenha": a.cfg.AvisarSenha, "painel": a.cfg.Painel, "semTela": a.ilha.semTela}
	if s := a.entrada; s != nil {
		e["entrada"] = map[string]interface{}{"nome": s.nome, "so": s.so, "estado": s.estado, "controle": s.controle,
			"senha": s.pk != nil, "avisa": s.avisa, "chat": s.chat, "chatVisivel": s.chat && a.conversas["entrada"].chamada()}
	}
	if v := a.saida; v != nil {
		m := map[string]interface{}{"mickey": v.mkModo, "borda": bordaTxt(v.mkBorda), "fase": v.fase, "nome": v.nome, "so": v.so, "via": v.via, "pc": v.salvo, "comSenha": v.usada != nil, "volta": v.nomeAntes != ""}
		if v.info != nil {
			m["telas"], m["controle"], m["arq"], m["chat"] = v.info.Telas, v.info.Controle, v.info.Arq, v.info.Chat
		}
		e["saida"] = m
	}
	return e
}

func (a *app) estadoTudo() {
	a.hub.json(agora(a.estadoAtual))
	a.usoMu.Lock()
	defer a.usoMu.Unlock()
	a.mu.Lock()
	uso := ""
	if s := a.entrada; s != nil && s.estado == "ativo" {
		uso = s.nome
	}
	a.mu.Unlock()
	bandejaUso(uso)
}

func (a *app) servirWS(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 1 << 16} // confere a origem por padrão
	c, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer c.Close()
	j := &janela{c: c, fila: make(chan interface{}, 64), conversa: r.URL.Query().Has("conversa"), lendo: map[string]bool{}, aberta: map[string]bool{}}
	a.hub.mu.Lock()
	a.hub.js[j] = true
	a.hub.mu.Unlock()
	fim := make(chan struct{})
	defer func() {
		a.hub.mu.Lock()
		delete(a.hub.js, j)
		a.hub.mu.Unlock()
		close(fim)
		if !j.conversa {
			a.paraVisita(comando{T: "soltar"})
		}
		a.mexerIlha() // a janela saiu: talvez a bolinha deva aparecer
	}()
	if j.conversa {
		a.hub.soEsta(j)
		lado := r.URL.Query().Get("conversa") // ?conversa=saida abre o chat de quem acessa
		if lado != "saida" {
			lado = "entrada"
		}
		j.fila <- agora(a.conversas[lado].tudo)
	} else {
		j.fila <- agora(a.estadoAtual)
		j.fila <- agora(a.pcs.lista)
		j.fila <- agora(a.acessos.lista)
		j.fila <- agora(a.conversas["entrada"].tudo)
		j.fila <- agora(a.conversas["saida"].tudo)
		a.pcs.acordar()
	}
	go func() {
		for {
			select {
			case <-fim:
				return
			case m := <-j.fila:
				if f, ok := m.(agora); ok {
					m = f()
				}
				c.SetWriteDeadline(time.Now().Add(15 * time.Second))
				if b, ok := m.([]byte); ok {
					err = c.WriteMessage(websocket.BinaryMessage, b)
				} else {
					err = c.WriteJSON(m)
				}
				if err != nil {
					c.Close()
					return
				}
			}
		}
	}()
	c.SetReadLimit(64 * 1024)
	for {
		var m struct {
			A         string  `json:"a"`
			Codigo    string  `json:"codigo"`
			V         bool    `json:"v"`
			Senha     string  `json:"senha"`
			Controle  bool    `json:"controle"`
			M         comando `json:"m"`
			ID        string  `json:"id"`
			Nome      string  `json:"nome"`
			Guardar   bool    `json:"guardar"`
			Esquecer  bool    `json:"esquecer"`
			Grupo     string  `json:"grupo"`
			GrupoNovo string  `json:"grupoNovo"`
			Obs       string  `json:"obs"`
			Lado      string  `json:"lado"`
			Texto     string  `json:"texto"`
			Borda     string  `json:"borda"`
			N         uint32  `json:"n"`
		}
		_, b, err := c.ReadMessage()
		if err != nil {
			return
		}
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		switch m.A {
		case "chat", "digitando", "lendo":
			k := a.conversas[m.Lado]
			if k == nil {
				continue
			}
			switch m.A {
			case "chat":
				if err := k.escrever(m.Texto); err != nil {
					a.hub.conversa(map[string]string{"t": "chatErro", "lado": m.Lado, "texto": err.Error(), "volta": m.Texto})
				}
			case "digitando":
				k.digitar()
			case "lendo":
				a.hub.mu.Lock()
				j.lendo[m.Lado] = m.V
				a.hub.mu.Unlock()
				if m.V {
					k.ler()
				}
			}
		case "aberta": // o chat abriu/fechou nesta janela (some/volta a bolinha)
			a.hub.mu.Lock()
			j.aberta[m.Lado] = m.V
			a.hub.mu.Unlock()
			a.mexerIlha()
		case "abrirConversa":
			go a.abrirConversa(m.Lado)
		case "opcao":
			go a.ajuste(m.Nome, a.opcao(m.Nome, m.V))
		case "pref":
			a.preferir(m.Nome, m.Texto)
		case "conectar":
			if err := a.conectar(pedidoConexao{codigo: m.Codigo, senha: m.Senha}); err != nil {
				a.hub.json(map[string]string{"t": "encerrada", "motivo": err.Error()})
			}
		case "pcSalvar":
			go a.salvarPC(m.ID, m.Nome, m.Codigo, m.Grupo, m.GrupoNovo, m.Obs, m.Guardar, m.Esquecer)
		case "pcMover":
			a.pcs.mudar(m.ID, func(c *computador) {
				if m.Grupo == "" || a.pcs.grupo(m.Grupo) != nil {
					c.Grupo = m.Grupo
				}
			})
		case "pcFixar":
			a.pcs.mudar(m.ID, func(c *computador) { c.Fixo = m.V })
		case "grupoSalvar":
			_, err := a.pcs.salvarGrupo(m.ID, m.Nome)
			a.pcs.avisar()
			a.ajuste("grupo", err)
		case "grupoRemover":
			err := a.pcs.removerGrupo(m.ID)
			a.pcs.avisar()
			a.ajuste("grupo", err)
		case "grupoMover":
			d := 1
			if m.V {
				d = -1
			}
			a.pcs.moverGrupo(m.ID, d)
			a.pcs.avisar()
		case "grupoFechar":
			a.pcs.fecharGrupo(m.ID, m.V)
			a.pcs.avisar()
		case "pcRemover":
			err := a.pcs.remover(m.ID)
			a.pcs.avisar()
			a.ajuste("pc", err)
		case "pcAcessar": // v: pedir para alguém aceitar, sem senha
			a.pcs.mu.Lock()
			var p pedidoConexao
			if c := a.pcs.achar(m.ID); c != nil {
				p = pedidoConexao{codigo: c.Codigo, senha: m.Senha, pc: c.ID, guardar: m.Guardar}
				if m.Senha == "" && !m.V {
					p.guardada = c.Senha
				}
			}
			a.pcs.mu.Unlock()
			if err := a.conectar(p); err != nil {
				a.hub.json(map[string]string{"t": "encerrada", "motivo": err.Error()})
			}
		case "trazer":
			if v := a.visitaAtiva(); v != nil {
				v.trazer()
			}
		case "mkconectar":
			cod := m.Codigo
			go func() {
				if err := a.conectar(pedidoConexao{codigo: cod, mickey: true, borda: bordaDir}); err != nil {
					a.hub.json(map[string]string{"t": "mickey", "fase": "erro", "erro": err.Error()})
				}
			}()
		case "mkborda":
			if v := a.visitaAtiva(); v != nil {
				go v.mudarBorda(bordaDe(m.Borda))
			}
		case "cancelarArq":
			if v := a.visitaAtiva(); v != nil && v.arq != nil {
				go v.arq.cancelar(m.N)
			}
		case "responder":
			a.decidir(m.V, m.Controle)
		case "senha": // vazia desliga o acesso com senha
			go a.ajuste("senha", a.trocarSenha(m.Senha))
		case "sempre":
			go a.ajuste("sempre", a.ligarSempre(m.V))
		case "atualizar":
			a.hub.json(map[string]string{"t": "atual", "fase": "checando"})
			go func() {
				nova, err := atualizar(true)
				switch {
				case err != nil:
					a.hub.json(map[string]string{"t": "atual", "fase": "erro", "erro": err.Error()})
				case nova == "":
					a.hub.json(map[string]string{"t": "atual", "fase": "atual"})
				default:
					a.hub.json(map[string]string{"t": "atual", "fase": "instalando", "versao": nova})
				}
			}()
		case "expulsar":
			a.mu.Lock()
			s := a.entrada
			a.mu.Unlock()
			if s != nil {
				go s.encerrar("Desconectado pelo outro computador.")
			}
		case "desconectar":
			a.mu.Lock()
			v := a.saida
			a.mu.Unlock()
			if v != nil {
				go v.encerrar("")
			}
		case "cmd":
			a.paraVisita(m.M)
		}
	}
}

func (a *app) visitaAtiva() *visitante {
	a.mu.Lock()
	defer a.mu.Unlock()
	if v := a.saida; v != nil && v.fase == "ativo" {
		return v
	}
	return nil
}

func (a *app) paraVisita(c comando) {
	v := a.visitaAtiva()
	if v == nil {
		return
	}
	switch c.T {
	case "mover", "botao", "roda", "tecla", "soltar":
		v.entradaUsuario(c)
	case "ack", "monitor", "refazer", "qualidade", "reduzir":
		v.enlace.comando(c)
	}
}

// salvarPC guarda um computador. Sem código, é o que está aberto agora.
func (a *app) salvarPC(id, nome, codigo, grupoID, grupoNovo, obs string, guardar, esquecer bool) {
	var s *senha
	if v := a.visitaAtiva(); v != nil && codigo == "" {
		codigo = v.codigo
		if guardar {
			s = v.usada
		}
	}
	novo, err := a.pcs.salvar(id, nome, codigo, grupoID, obs, s, esquecer)
	if err == nil && strings.TrimSpace(grupoNovo) != "" { // grupo criado junto, só se o computador foi salvo
		g := a.pcs.grupoPorNome(grupoNovo)
		if g == "" {
			g, err = a.pcs.salvarGrupo("", grupoNovo)
		}
		if err == nil {
			a.pcs.mudar(novo, func(c *computador) { c.Grupo = g })
		}
	}
	if err == nil {
		a.mu.Lock()
		if v := a.saida; v != nil && v.fase == "ativo" && v.salvo == "" {
			if c, e := normalizarCodigo(codigo); e == nil && c == v.codigo {
				v.salvo = novo
				go a.pcs.mudar(novo, func(c *computador) { c.Acesso = time.Now() })
			}
		}
		a.mu.Unlock()
		a.pcs.avisar()
	}
	a.ajuste("pc", err)
}

// ajuste conta para a janela se uma configuração deu certo.
func (a *app) ajuste(qual string, err error) {
	m := map[string]interface{}{"t": "ajuste", "qual": qual, "erro": ""}
	if err != nil {
		m["erro"] = err.Error()
	}
	a.estadoTudo()
	a.hub.json(m)
}

func (a *app) trocarSenha(texto string) error {
	var n *senha
	if texto != "" {
		var err error
		if n, err = novaSenha(texto); err != nil {
			return err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.cfg
	c.Senha = n
	if err := c.salvar(); err != nil {
		return err
	}
	a.cfg, a.falhas, a.bloqueio, a.desafios = c, 0, time.Time{}, map[string]*desafio{}
	return nil
}

// opcao liga ou desliga uma escolha deste computador.
func (a *app) opcao(nome string, sim bool) error {
	return a.mudarCfg(func(c *config) {
		switch nome {
		case "normal":
			c.SemPedido = !sim
		case "avisarSenha":
			c.AvisarSenha = sim
		}
	})
}

// preferir guarda como a pessoa gosta de ver a tela. Fica aqui porque o endereço do
// painel muda a cada vez, e com ele a memória do navegador.
func (a *app) preferir(nome, valor string) {
	if (nome != "exibicao" && nome != "quali") || len(valor) > 20 {
		return
	}
	a.mudarCfg(func(c *config) {
		p := map[string]string{nome: limpar(valor, 20)}
		for k, v := range c.Painel {
			if k != nome {
				p[k] = v
			}
		}
		c.Painel = p
	})
}

func (a *app) mudarCfg(f func(*config)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.cfg
	f(&c)
	if err := c.salvar(); err != nil {
		return err
	}
	a.cfg = c
	return nil
}

func (a *app) ligarSempre(sim bool) error {
	var err error
	if sim {
		if err = copiarPrograma(); err == nil {
			err = ligarInicio()
		}
	} else {
		err = desligarInicio()
	}
	a.mu.Lock()
	a.sempre = inicioLigado()
	a.mu.Unlock()
	return err
}

// saidaErro é o código de quem parou por um motivo conhecido: não adianta insistir.
const saidaErro = 3

// filho: este processo está sendo vigiado por outro Rifty.
func filho() bool { return os.Getenv("RIFTY_FILHO") != "" }

func main() {
	comando := ""
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		comando, args = args[0], args[1:]
	}
	if comando != "servico" {
		prepararTerminal()
	}
	var err error
	switch comando {
	case "":
		if len(args) > 0 {
			err = fmt.Errorf("opção desconhecida: %s (veja \"rifty ajuda\")", args[0])
		} else {
			err = abrir()
		}
	case "servico":
		if err = rodarServico(args); err != nil && filho() {
			registroDoComando()
			registrar("falha ao iniciar o Rifty: %v", err)
			fmt.Fprintln(os.Stderr, err)
			os.Exit(saidaErro)
		}
	case "instalar":
		err = instalar()
	case "remover":
		err = remover(len(args) > 0 && args[0] == "tudo")
	case "parar":
		if parar() {
			dizer("O Rifty parou. Digite %s para ligar de novo.", "rifty")
		} else {
			dizer("O Rifty já estava parado.")
		}
	case "trocar-codigo":
		err = trocarCodigoCmd(args)
	case "atualizar":
		dizer("Procurando uma versão nova no GitHub...")
		nova, e := atualizar(true)
		switch {
		case e != nil:
			err = e
		case nova == "":
			dizer("O Rifty já está na versão mais nova (%s).", versao)
		default:
			dizer("Baixei a versão %s e estou instalando. Em instantes o Rifty volta atualizado.", nova)
		}
	case "status":
		status()
	case "ajuda":
		ajuda()
	default:
		err = fmt.Errorf("comando desconhecido: %s (veja \"rifty ajuda\")", comando)
	}
	if err != nil {
		dizer("Não deu certo: %v", err)
		erroVisivel("Não deu certo: " + err.Error())
		os.Exit(1)
	}
}
