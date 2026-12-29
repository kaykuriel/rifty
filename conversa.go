package main

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
)

// Conversa por mensagens durante um acesso. Vai pelo mesmo canal direto e cifrado
// do teclado; nada passa por servidor nem é gravado em disco.

type mensagem struct {
	N  uint32 `json:"n"` // numerada por quem escreveu
	Eu bool   `json:"eu"`
	C  string `json:"c"`
	H  int64  `json:"h"`
}

const (
	maxRecado    = 4000
	maxConversa  = 500
	guardarConv  = 10 * time.Minute // voltou neste tempo: a conversa continua de onde parou
	ritmoRecados = 20               // por 5 segundos; acima disso, é abuso
)

type conversa struct {
	a    *app
	lado string // entrada: quem está me acessando; saida: quem eu acesso

	mu             sync.Mutex
	com, so, chave string
	modo           string
	l              []mensagem
	prox           uint32
	entregue       uint32 // até onde as minhas chegaram
	visto          uint32 // até onde o outro leu
	dele           uint32 // a última dele
	novas          int
	chamou         bool // o outro lado já mandou ao menos uma mensagem nesta sessão
	manda          func(comando)
	dono           interface{} // a sessão que está usando
	fim            time.Time
	digitei        time.Time
	chegadas       []time.Time
	minhas         []time.Time
}

// recentes fica só com os horários dos últimos cinco segundos.
func recentes(l []time.Time, agora time.Time) []time.Time {
	for len(l) > 0 && agora.Sub(l[0]) > 5*time.Second {
		l = l[1:]
	}
	return l
}

func novasConversas(a *app) map[string]*conversa {
	return map[string]*conversa{"entrada": {a: a, lado: "entrada"}, "saida": {a: a, lado: "saida"}}
}

// ligar põe uma sessão na conversa. A mesma chave pouco tempo depois continua a anterior.
func (c *conversa) ligar(dono interface{}, com, so, modo, chave string, manda func(comando)) {
	c.mu.Lock()
	if c.chave != chave || c.dono == nil && time.Since(c.fim) > guardarConv {
		c.l, c.prox, c.entregue, c.visto, c.dele, c.novas = nil, 0, 0, 0, 0, 0
		c.chamou = false
	}
	c.dono, c.com, c.so, c.modo, c.chave, c.manda = dono, com, so, modo, chave, manda
	c.mu.Unlock()
	c.mostrarTudo()
}

func (c *conversa) desligar(dono interface{}) {
	c.mu.Lock()
	meu := c.dono == dono
	if meu {
		c.dono, c.manda, c.fim = nil, nil, time.Now()
	}
	c.mu.Unlock()
	if meu {
		c.mostrar(false)
	}
}

func (c *conversa) porLer() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.novas
}

// comecou diz se a conversa já tem alguma mensagem (de qualquer lado).
func (c *conversa) comecou() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.l) > 0
}

// chamada diz se o outro lado já mandou alguma mensagem nesta sessão. Enquanto
// não mandou, o lado de quem é acessado nem vê a opção de chat.
func (c *conversa) chamada() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.chamou
}

// escrever manda um recado meu.
func (c *conversa) escrever(texto string) error {
	texto = limparTexto(texto, maxRecado)
	if texto == "" {
		return nil
	}
	c.mu.Lock()
	manda := c.manda
	if manda == nil {
		c.mu.Unlock()
		return errors.New("não há ninguém conectado agora")
	}
	agora := time.Now()
	if c.minhas = recentes(c.minhas, agora); len(c.minhas) >= ritmoRecados-2 { // o outro lado descartaria
		c.mu.Unlock()
		return errors.New("são muitas mensagens de uma vez; espere um instante")
	}
	c.minhas = append(c.minhas, agora)
	c.prox++
	m := mensagem{c.prox, true, texto, agora.UnixMilli()}
	c.guardar(m)
	c.digitei = time.Time{}
	c.mu.Unlock()
	c.a.hub.conversa(map[string]interface{}{"t": "chat", "lado": c.lado, "m": m})
	manda(comando{T: "chat", N: m.N, C: texto})
	return nil
}

func (c *conversa) guardar(m mensagem) {
	c.l = append(c.l, m)
	if len(c.l) > maxConversa {
		c.l = append([]mensagem(nil), c.l[len(c.l)-maxConversa:]...)
	}
	c.a.mexerIlha() // a conversa começou/mudou: a bolinha pode aparecer ou mudar a contagem
}

// digitar avisa o outro lado, no máximo a cada dois segundos.
func (c *conversa) digitar() {
	c.mu.Lock()
	manda := c.manda
	pode := manda != nil && time.Since(c.digitei) > 2*time.Second
	if pode {
		c.digitei = time.Now()
	}
	c.mu.Unlock()
	if pode {
		manda(comando{T: "digitando"})
	}
}

// recebeu trata o que vem do outro computador. Devolve falso se não for de conversa.
func (c *conversa) recebeu(k comando) bool {
	switch k.T {
	case "chat":
		texto := limparTexto(k.C, maxRecado)
		if texto == "" {
			return true
		}
		c.mu.Lock()
		agora := time.Now()
		if c.chegadas = recentes(c.chegadas, agora); len(c.chegadas) >= ritmoRecados || c.manda == nil {
			c.mu.Unlock()
			return true
		}
		c.chegadas = append(c.chegadas, agora)
		m := mensagem{k.N, false, texto, agora.UnixMilli()}
		c.guardar(m)
		c.dele = k.N
		c.novas++
		// o lado de quem é acessado só ganha o chat depois da primeira mensagem de quem acessou
		primeira := c.lado == "entrada" && !c.chamou
		c.chamou = true
		manda := c.manda
		c.mu.Unlock()
		if primeira {
			c.a.estadoTudo() // revela o botão de chat no painel e na janelinha
		}
		c.a.hub.conversa(map[string]interface{}{"t": "chat", "lado": c.lado, "m": m})
		if c.a.hub.lendo(c.lado) {
			c.ler()
			return true
		}
		manda(comando{T: "recebi", N: k.N})
		c.mostrar(false)
		if c.lado == "entrada" {
			c.a.recadoNaTela(texto)
		}
	case "recebi", "leu":
		c.mu.Lock()
		n := min(k.N, c.prox)
		c.entregue = max(c.entregue, n)
		if k.T == "leu" {
			c.visto = max(c.visto, n)
		}
		c.mu.Unlock()
		c.mostrar(false)
	case "digitando":
		c.mostrar(true)
	default:
		return false
	}
	return true
}

// ler: a pessoa daqui está com a conversa aberta na frente.
func (c *conversa) ler() {
	c.mu.Lock()
	n, manda, havia := c.dele, c.manda, c.novas > 0
	c.novas = 0
	c.mu.Unlock()
	if !havia {
		return
	}
	if manda != nil {
		manda(comando{T: "leu", N: n})
	}
	c.mostrar(false)
	if c.lado == "entrada" {
		c.a.dispensarRecado()
	}
}

func (c *conversa) estado(digitando bool) map[string]interface{} {
	return map[string]interface{}{"t": "chatEstado", "lado": c.lado, "com": c.com, "so": c.so, "modo": c.modo, "ativo": c.manda != nil,
		"entregue": c.entregue, "visto": c.visto, "novas": c.novas, "digitando": digitando}
}

func (c *conversa) mostrar(digitando bool) {
	c.a.hub.conversa(agora(func() map[string]interface{} {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.estado(digitando)
	}))
}

func (c *conversa) tudo() map[string]interface{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.estado(false)
	m["l"] = append([]mensagem{}, c.l...)
	return m
}

func (c *conversa) mostrarTudo() { c.a.hub.conversa(agora(c.tudo)) }

// recadoNaTela põe a mensagem na janelinha, para quem está sem o navegador aberto.
func (a *app) recadoNaTela(texto string) {
	t := legivel(texto)
	if t == "" {
		t = "Mandou uma mensagem. Abra o chat para ver."
	}
	a.mu.Lock()
	a.ilha.recado, a.ilha.ate = t, time.Now().Add(tempoRecado)
	nome, sem := "", a.ilha.semTela
	if a.entrada != nil {
		nome = a.entrada.nome
	}
	a.mu.Unlock()
	a.mexerIlha()
	if sem {
		avisar(nome, t, false)
	}
}

// ---------- histórico de quem acessou este computador ----------

type acesso struct {
	Nome     string    `json:"nome"`
	SO       string    `json:"so"`
	Senha    bool      `json:"senha"` // não supervisionado
	Controle bool      `json:"controle"`
	Ini      time.Time `json:"ini"`
	Fim      time.Time `json:"fim"`
}

type historico struct {
	mu sync.Mutex
	l  []*acesso
}

const maxAcessos = 30

func lerHistorico() *historico {
	h := &historico{}
	if b, err := os.ReadFile(arquivo("acessos.json")); err == nil {
		if json.Unmarshal(b, &h.l) != nil {
			h.l = nil
		}
	}
	return h
}

func (h *historico) gravar() {
	b, _ := json.MarshalIndent(h.l, "", "  ")
	if err := gravar("acessos.json", append(b, '\n')); err != nil {
		registrar("histórico de acessos: %v", err)
	}
}

func (h *historico) comecar(n acesso) *acesso {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.l = append([]*acesso{&n}, h.l...)
	if len(h.l) > maxAcessos {
		h.l = h.l[:maxAcessos]
	}
	h.gravar()
	return &n
}

func (h *historico) terminar(n *acesso) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n.Fim = time.Now()
	h.gravar()
}

func (h *historico) lista() map[string]interface{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := []map[string]interface{}{}
	for _, x := range h.l {
		m := map[string]interface{}{"nome": x.Nome, "so": x.SO, "senha": x.Senha, "controle": x.Controle, "ini": x.Ini.UnixMilli()}
		if !x.Fim.IsZero() {
			m["fim"] = x.Fim.UnixMilli()
		}
		r = append(r, m)
	}
	return map[string]interface{}{"t": "acessos", "l": r}
}

// modoDe dá o nome do tipo de acesso.
func modoDe(comSenha bool) string {
	if comSenha {
		return "senha"
	}
	return "normal"
}
