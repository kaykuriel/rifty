package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"runtime/debug"
	"time"
)

// A ilha é a janelinha que o Rifty põe por cima de tudo neste computador, mesmo
// sem navegador aberto: mostra o pedido de acesso, avisa quem está conectado e
// entrega os recados do chat.

type botaoIlha struct {
	x, y, w, h float64
	acao       string
}

func (b botaoIlha) dentro(x, y float64) bool {
	return x >= b.x && x < b.x+b.w && y >= b.y && y < b.y+b.h
}

// vista diz o que a ilha precisa mostrar agora.
type vista struct {
	pedido   bool
	mickey   bool // pedido do modo mouse e teclado: só aceitar/recusar
	aviso    bool // alguém entrou no acesso normal
	nome, so string
	controle bool
	ligando  bool    // aceito, mas ainda sem imagem
	resta    float64 // quanto falta do tempo para responder, de 1 a 0
	chat     bool    // o outro lado tem chat
	recado   string
	novas    int
	adeus    string // "Rodrigo desconectou"
	bolha    bool   // bolinha flutuante do chat (fechado, mas com conversa)
}

func (v vista) vazia() bool {
	return !v.pedido && !v.aviso && v.recado == "" && v.adeus == "" && !v.bolha
}

// cartao é a vista já desenhada.
type cartao struct {
	f      *folha
	botoes []botaoIlha
	w, h   float64 // sem a sombra
	margem float64
}

const folgaSombra = 28

// montar desenha a vista. sobre é o botão com o mouse em cima.
func montar(v vista, esc float64, sombra bool, sobre string) *cartao {
	m := 0.0
	if sombra {
		m = folgaSombra
	}
	if v.bolha {
		return montarBolha(v, esc, m)
	}
	if v.pedido {
		return montarPedido(v, esc, m, sobre)
	}
	if v.adeus != "" {
		t := caber(legivel(v.adeus), 500, 14, 0, 420)
		c := base(largura(t, 500, 14, 0)+16+36, 44, 22, esc, m)
		c.f.bola(m+22, m+22, 4, corBorda)
		c.f.texto(m+34, m+27, t, 500, 14, 0, corNevoa)
		return c
	}
	return montarAviso(v, esc, m, sobre)
}

func base(w, h, r, esc, m float64) *cartao {
	c := &cartao{f: novaFolha(w+2*m, h+2*m, esc), w: w, h: h, margem: m}
	if m > 0 {
		c.f.sombra(m, m+4, w, h, r, m-4, .42)
	}
	c.f.caixa(m, m, w, h, r, corBorda)
	c.f.caixa(m+1, m+1, w-2, h-2, r-1, corFundo)
	return c
}

// botao desenha e registra. tipo: "forte", "comum" ou "leve".
func (c *cartao) botao(x, y, w, h float64, texto, acao, tipo, sobre string) {
	c.botaoRedondo(x, y, w, h, 8, texto, acao, tipo, sobre)
}

func (c *cartao) botaoRedondo(x, y, w, h, r float64, texto, acao, tipo, sobre string) {
	em := sobre == acao
	fundo, letra := corFundo, corGelo
	switch {
	case tipo == "forte" && em:
		fundo, letra = corAzul, corEscuro
	case tipo == "forte":
		fundo, letra = corGelo, corEscuro
	case em:
		fundo = corAlto
	}
	if tipo == "comum" {
		c.f.caixa(x, y, w, h, r, corBorda)
		c.f.caixa(x+1, y+1, w-2, h-2, r-1, fundo)
	} else if tipo == "forte" || em {
		c.f.caixa(x, y, w, h, r, fundo)
	}
	l := largura(texto, 500, 14, 0)
	c.f.texto(x+(w-l)/2, y+h/2+5, texto, 500, 14, 0, letra)
	c.botoes = append(c.botoes, botaoIlha{x, y, w, h, acao})
}

func montarPedido(v vista, esc, m float64, sobre string) *cartao {
	const w, pad = 460.0, 24.0
	oque := " quer acessar este computador"
	if v.mickey {
		oque = " quer usar o mouse e o teclado neste computador"
	}
	titulo := quebrar(legivel(v.nome)+oque, 600, 19, w-2*pad, 2)
	ajuda := quebrar("Só aceite se você conhece essa pessoa e combinou o acesso. Dá para encerrar quando quiser.", 400, 14, w-2*pad, 3)
	h := pad + 24 + 18 + float64(len(titulo))*26 + 6 + float64(len(ajuda))*21 + 22 + 40 + pad
	c := base(w, h, 16, esc, m)
	x, y := m+pad, m+pad
	c.f.marca(x, y, 20)
	c.f.texto(x+26, y+15.5, "Rifty", 600, 15, -.02, corGelo)
	if so := legivel(v.so); so != "" {
		l := largura(so, 500, 12, 0)
		c.f.caixa(m+w-pad-l-20, y-2, l+20, 24, 12, corAlto)
		c.f.texto(m+w-pad-l-10, y+14.5, so, 500, 12, 0, corNevoa)
	}
	y += 24 + 18
	for _, t := range titulo {
		c.f.texto(x, y+19, t, 600, 19, -.025, corGelo)
		y += 26
	}
	y += 6
	for _, t := range ajuda {
		c.f.texto(x, y+15, t, 400, 14, 0, corNevoa)
		y += 21
	}
	y += 22
	c.botao(x, y, largura("Recusar", 500, 14, 0)+32, 40, "Recusar", "recusar", "comum", sobre)
	if v.mickey { // mouse e teclado só controla: só faz sentido aceitar ou recusar
		la := largura("Aceitar", 500, 14, 0) + 32
		c.botao(m+w-pad-la, y, la, 40, "Aceitar", "controlar", "forte", sobre)
	} else {
		lv, lc := largura("Só ver a tela", 500, 14, 0)+32, largura("Ver e controlar", 500, 14, 0)+32
		c.botao(m+w-pad-lc-8-lv, y, lv, 40, "Só ver a tela", "ver", "comum", sobre)
		c.botao(m+w-pad-lc, y, lc, 40, "Ver e controlar", "controlar", "forte", sobre)
	}
	// o tempo para responder vai se esgotando na base
	if r := max(0, min(1, v.resta)); r > 0 {
		c.f.caixa(m+16, m+h-3, (w-32)*r, 2, 1, corAzul)
	}
	return c
}

func montarAviso(v vista, esc, m float64, sobre string) *cartao {
	const alt, pad = 52.0, 18.0
	nome := caber(legivel(v.nome), 600, 14, 0, 200)
	if nome == "" {
		nome = "Alguém"
	}
	resto := " está vendo esta tela"
	if v.ligando {
		resto = " está se conectando"
	} else if v.controle {
		resto = " está vendo e controlando"
	}
	lfim, lchat := largura("Encerrar", 500, 14, 0)+28, 0.0
	if v.chat {
		lchat = largura("Chat", 500, 14, 0) + 16 + 8 + 24
		if v.novas > 0 {
			lchat += 24
		}
	}
	w := 0.0
	if v.aviso {
		w = pad + 16 + largura(nome, 600, 14, 0) + largura(resto, 400, 14, 0) + 20 + lchat + 6 + lfim + 8
	}
	var linhas []string
	h := 0.0
	if v.aviso {
		h = alt
	}
	const wrec = 380.0
	if v.recado != "" {
		w = max(w, wrec)
		linhas = quebrar(v.recado, 400, 15, w-2*pad, 5)
		h += 14 + float64(len(linhas))*22 + 14 + 36 + 14
		if !v.aviso {
			h += 24 + 6
		}
	}
	r := 16.0
	if v.recado == "" {
		r = h / 2
	}
	c := base(w, h, r, esc, m)
	x, y := m+pad, m
	if v.aviso {
		meio := y + alt/2
		c.f.bola(x+4, meio, 7, comAlfa(corAzul, .22))
		c.f.bola(x+4, meio, 4, corAzul)
		px := x + 16
		px += c.f.texto(px, meio+5, nome, 600, 14, 0, corGelo)
		c.f.texto(px, meio+5, resto, 400, 14, 0, corNevoa)
		rb := 8.0
		if v.recado == "" {
			rb = (alt - 16) / 2 // acompanha a curva da pílula
		}
		bx := m + w - 8 - lfim
		c.botaoRedondo(bx, y+8, lfim, alt-16, rb, "Encerrar", "encerrar", "forte", sobre)
		if v.chat {
			bx -= 6 + lchat
			if sobre == "chat" {
				c.f.caixa(bx, y+8, lchat, alt-16, rb, corAlto)
			}
			c.f.figBalao(bx+12, meio-8, corGelo)
			l := c.f.texto(bx+12+16+8, meio+5, "Chat", 500, 14, 0, corGelo)
			if v.novas > 0 {
				n := "9+"
				if v.novas < 10 {
					n = string(rune('0' + v.novas))
				}
				cx := bx + 12 + 16 + 8 + l + 14
				c.f.bola(cx, meio, 9, corAzul)
				c.f.texto(cx-largura(n, 600, 11, 0)/2, meio+4, n, 600, 11, 0, corEscuro)
			}
			c.botoes = append(c.botoes, botaoIlha{bx, y + 8, lchat, alt - 16, "chat"})
		}
		y += alt
		if v.recado != "" {
			c.f.caixa(m+1, y, w-2, 1, 0, corLinha)
		}
	}
	if v.recado != "" {
		y += 14
		if !v.aviso {
			c.f.figBalao(x, y+4, corAzul)
			c.f.texto(x+24, y+17, nome, 600, 14, 0, corGelo)
			y += 24 + 6
		}
		for _, t := range linhas {
			c.f.texto(x, y+16, t, 400, 15, 0, corGelo)
			y += 22
		}
		y += 14
		c.botao(x, y, largura("Responder", 500, 14, 0)+32, 36, "Responder", "chat", "forte", sobre)
		lf := largura("Dispensar", 500, 14, 0) + 28
		c.botao(x+largura("Responder", 500, 14, 0)+32+6, y, lf, 36, "Dispensar", "dispensar", "leve", sobre)
	}
	return c
}

// montarBolha desenha a bolinha flutuante do chat: um círculo escuro com o
// balão branco (o mesmo ícone do app) e, se houver, o contador de não-lidas.
func montarBolha(v vista, esc, m float64) *cartao {
	const d = 54.0
	c := base(d, d, d/2, esc, m) // sombra + círculo escuro com borda
	cx, cy := m+d/2, m+d/2
	const s = 1.9
	c.f.figBalaoEsc(cx-8*s, cy-8*s, s, corGelo) // balão branco, centrado
	if v.novas > 0 {
		n := "9+"
		if v.novas < 10 {
			n = string(rune('0' + v.novas))
		}
		bx, by := m+d-11, m+11.0
		c.f.bola(bx, by, 9, corAzul)
		c.f.texto(bx-largura(n, 600, 11, 0)/2, by+4, n, 600, 11, 0, corEscuro)
	}
	c.botoes = append(c.botoes, botaoIlha{m, m, d, d, "bolha"})
	return c
}

// comAlfa deixa a cor translúcida (já multiplicada, como a imagem espera).
func comAlfa(c color.RGBA, k float64) color.RGBA {
	m := func(v uint8) uint8 { return uint8(float64(v) * k) }
	return color.RGBA{R: m(c.R), G: m(c.G), B: m(c.B), A: m(255)}
}

// qual botão está sob o ponto (em pixels da imagem).
func (c *cartao) qual(x, y float64) string {
	for _, b := range c.botoes {
		if b.dentro(x/c.f.esc, y/c.f.esc) {
			return b.acao
		}
	}
	return ""
}

// miolo é a área que recebe o mouse, sem a sombra, em pixels.
func (c *cartao) miolo() image.Rectangle {
	e := c.f.esc
	return image.Rect(int(c.margem*e), int(c.margem*e), int(math.Ceil((c.margem+c.w)*e)), int(math.Ceil((c.margem+c.h)*e)))
}

// ---------- na tela ----------

// toqueIlha é o que o sistema conta sobre o mouse (ou dedo) em cima da ilha.
type toqueIlha struct {
	tipo   byte    // m: mexeu, s: saiu, b: apertou, c: soltou, e: mudou a escala, x: a janela sumiu
	x, y   float64 // na imagem, em pixels
	gx, gy int     // na tela
}

// telaIlha é o que cada sistema precisa saber fazer.
type telaIlha interface {
	Escala() float64
	Sombra() bool // aceita transparência
	Limites() image.Rectangle
	// Mostrar troca a imagem. miolo é a parte que recebe o mouse; dx e dy movem
	// a partir do centro do topo da tela.
	Mostrar(img *image.RGBA, miolo image.Rectangle, dx, dy int) error
	Mao(sim bool)
	Toques() <-chan toqueIlha
	Fechar()
}

const (
	prazoPedido   = 90 * time.Second
	tempoRecado   = 20 * time.Second
	tempoDespedir = 4 * time.Second
)

// estadoIlha guarda o que não está na sessão: recado na tela, despedida e se a
// ilha está conseguindo aparecer. Protegido por app.mu.
type estadoIlha struct {
	mudou      chan struct{}
	semTela    bool // não deu para desenhar: o pedido vai para o navegador
	recado     string
	ate        time.Time
	adeus      string
	adeusAte   time.Time
	bolhaLado  string // de qual conversa é a bolinha mostrada agora ("entrada"/"saida")
	bolhaDx    int    // onde a pessoa deixou a bolinha (se bolhaPosta)
	bolhaDy    int
	bolhaPosta bool
}

func (a *app) mexerIlha() { tocar(a.ilha.mudou) }

// guardarBolha lembra onde a pessoa deixou a bolinha, para ela voltar ali.
func (a *app) guardarBolha(dx, dy int) {
	a.mu.Lock()
	a.ilha.bolhaDx, a.ilha.bolhaDy, a.ilha.bolhaPosta = dx, dy, true
	a.mu.Unlock()
}

// vistaIlha junta o que mostrar agora.
func (a *app) vistaIlha() vista {
	a.mu.Lock()
	agora := time.Now()
	s, i := a.entrada, &a.ilha
	var v vista
	conteudo := false // há aviso/pedido/recado próprio (não é só bolinha)
	if s != nil {
		// o botão de chat na janelinha só aparece depois que quem acessa manda a primeira mensagem
		v = vista{nome: s.nome, so: s.so, controle: s.controle, chat: s.chat && a.conversas["entrada"].chamada()}
		if s.estado == "pedido" {
			v.pedido = true
			v.mickey = s.soMickey
			v.resta = 1 - agora.Sub(s.nasceu).Seconds()/prazoPedido.Seconds()
			a.mu.Unlock()
			return v
		}
		v.aviso = s.avisa
		v.ligando = s.estado != "ativo"
		v.novas = a.conversas["entrada"].porLer()
		if i.recado != "" && agora.Before(i.ate) {
			v.recado = i.recado
		} else {
			i.recado = ""
		}
		conteudo = v.aviso || v.recado != ""
	} else if i.adeus != "" && agora.Before(i.adeusAte) {
		a.mu.Unlock()
		return vista{adeus: i.adeus}
	} else {
		i.adeus = ""
	}
	// Candidatos a bolinha: conversa já começada numa sessão ativa. A bolinha só
	// aparece quando não há aviso/recado próprio ocupando a ilha.
	type cand struct {
		lado  string
		novas int
	}
	var cands []cand
	if !conteudo {
		for _, lado := range []string{"saida", "entrada"} {
			ativa := (lado == "saida" && a.saida != nil) || (lado == "entrada" && a.entrada != nil)
			if ativa && a.conversas[lado].comecou() {
				cands = append(cands, cand{lado, a.conversas[lado].porLer()})
			}
		}
	}
	a.mu.Unlock()
	// Escolhe a conversa que ninguém está mostrando. Fora do a.mu para não cruzar
	// com o lock do hub.
	for _, cd := range cands {
		if !a.hub.algumAberto(cd.lado) {
			a.mu.Lock()
			a.ilha.bolhaLado = cd.lado
			a.mu.Unlock()
			return vista{bolha: true, novas: cd.novas}
		}
	}
	return v
}

// cuidarIlha não deixa um defeito na janelinha derrubar o resto do Rifty.
func (a *app) cuidarIlha(ctx context.Context) {
	for ctx.Err() == nil {
		func() {
			defer func() {
				if e := recover(); e != nil {
					registrar("defeito na janela de aviso: %v\n%s", e, debug.Stack())
					a.ilhaFalhou(fmt.Errorf("%v", e))
					time.Sleep(3 * time.Second)
				}
			}()
			a.rodarIlha(ctx)
		}()
	}
}

// rodarIlha mantém a janelinha igual ao que está acontecendo. Não gasta nada
// enquanto não há o que mostrar.
func (a *app) rodarIlha(ctx context.Context) {
	var (
		t            telaIlha
		c            *cartao
		atual        vista
		sobre, baixo string
		dx, dy       int // quanto a pessoa arrastou
		pega         *[4]int
		arrastou     bool // já passou do limiar: é arrasto, não toque
		nasceu       time.Time
		falhou       time.Time
	)
	fechar := func() {
		if t != nil {
			t.Fechar()
		}
		t, c, sobre, baixo, pega = nil, nil, "", "", nil
	}
	defer fechar()
	pintar := func(v vista) {
		nova := t == nil
		if nova {
			if time.Since(falhou) < 3*time.Second {
				return
			}
			var err error
			if os.Getenv("RIFTY_SEM_JANELA") != "" {
				err = errors.New("desligada por RIFTY_SEM_JANELA")
			} else {
				t, err = novaTelaIlha()
			}
			if err != nil {
				t, falhou = nil, time.Now()
				a.ilhaFalhou(err)
				return
			}
			dx, dy = 0, 0
		}
		if nova || v.pedido != atual.pedido {
			nasceu = time.Now()
		}
		eraBolha := atual.bolha
		atual = v
		c = montar(v, t.Escala(), t.Sombra(), sobre)
		e := t.Escala()
		topo := int((14 - c.margem) * e)
		// arrastada, a ilha não pode sair da tela
		lim, w, h := t.Limites(), c.f.img.Rect.Dx(), c.f.img.Rect.Dy()
		m := int(c.margem * e)
		fora := (lim.Dx() - w) / 2
		if v.bolha && (nova || !eraBolha) {
			a.mu.Lock()
			posta, bdx, bdy := a.ilha.bolhaPosta, a.ilha.bolhaDx, a.ilha.bolhaDy
			a.mu.Unlock()
			if posta { // volta para onde a pessoa deixou
				dx, dy = bdx, bdy
			} else { // ou nasce no canto de baixo à direita
				dx = fora + m - int(10*e)
				dy = lim.Dy() - h + m - topo - int(10*e)
			}
		}
		dx = max(-fora-m, min(fora+m, dx))
		dy = max(-topo-m, min(lim.Dy()-h+m-topo, dy))
		quadros := 1
		if nova {
			quadros = 9
		}
		for q := 1; q <= quadros; q++ { // chega deslizando
			f := float64(q) / float64(quadros)
			img, desce := c.f.img, 0
			if q < quadros {
				f = 1 - (1-f)*(1-f)*(1-f)
				desce = int((f - 1) * 14 * e)
				if t.Sombra() {
					img = esmaecer(img, f)
				}
			}
			if err := t.Mostrar(img, c.miolo(), dx, topo+dy+desce); err != nil {
				registrar("janela de aviso: %v", err)
				fechar()
				falhou = time.Now()
				a.ilhaFalhou(err)
				return
			}
			if q < quadros {
				time.Sleep(14 * time.Millisecond)
			}
		}
		if nova {
			a.ilhaApareceu()
			if v.pedido {
				chamarAtencao()
			}
		}
	}
	for {
		v := a.vistaIlha()
		if v.vazia() {
			fechar()
		} else if t == nil || v != atual {
			pintar(v)
		}
		var toques <-chan toqueIlha
		passo := time.Hour
		if t != nil {
			toques = t.Toques()
			passo = time.Second
			if atual.pedido {
				passo = 250 * time.Millisecond // a barra do tempo anda
			}
		} else if !v.vazia() {
			passo = 3 * time.Second // tenta de novo: a tela pode ter aberto agora
		}
		tq := time.NewTimer(passo)
		select {
		case <-ctx.Done():
			tq.Stop()
			return
		case <-a.ilha.mudou:
		case <-tq.C:
		case q := <-toques:
			antes := sobre
			switch q.tipo {
			case 'x':
				fechar()
				falhou = time.Now()
			case 'e':
				pintar(atual)
			case 's':
				if pega == nil {
					sobre, baixo = "", ""
				}
			case 'm':
				if pega == nil {
					sobre = c.qual(q.x, q.y)
					break
				}
				mover := func(p toqueIlha) {
					ndx, ndy := pega[2]+p.gx-pega[0], pega[3]+p.gy-pega[1]
					// só vira arrasto depois de um limiar: assim um toque não escorrega
					if !arrastou && (ndx-pega[2])*(ndx-pega[2])+(ndy-pega[3])*(ndy-pega[3]) < 64 {
						return
					}
					arrastou, baixo = true, "" // passou a arrastar: não conta como clique
					dx, dy = ndx, ndy
				}
				mover(q)
				for len(toques) > 0 { // fica só com a posição mais nova
					p := <-toques
					if p.tipo != 'm' {
						q = p
						break
					}
					mover(p)
				}
				if arrastou {
					pintar(atual)
				}
				if q.tipo == 'c' {
					if atual.bolha && arrastou {
						a.guardarBolha(dx, dy)
					}
					if acao := c.qual(q.x, q.y); !arrastou && acao != "" && acao == baixo {
						go a.agirIlha(acao)
					}
					pega, baixo, arrastou = nil, "", false
				}
			case 'b':
				// um clique que já vinha a caminho quando a ilha apareceu não vale como resposta
				if time.Since(nasceu) < 600*time.Millisecond {
					break
				}
				baixo, arrastou = c.qual(q.x, q.y), false
				if baixo == "" || atual.bolha { // a bolinha arrasta mesmo clicando em cima dela
					pega = &[4]int{q.gx, q.gy, dx, dy}
				}
			case 'c':
				if atual.bolha && arrastou { // guarda onde a bolinha ficou
					a.guardarBolha(dx, dy)
				}
				if acao := c.qual(q.x, q.y); !arrastou && acao != "" && acao == baixo {
					go a.agirIlha(acao)
				}
				pega, baixo, arrastou = nil, "", false
			}
			if t != nil && sobre != antes {
				t.Mao(sobre != "")
				pintar(atual)
			}
		}
		tq.Stop()
	}
}

func (a *app) agirIlha(acao string) {
	switch acao {
	case "recusar":
		a.decidir(false, false)
	case "ver":
		a.decidir(true, false)
	case "controlar":
		a.decidir(true, true)
	case "encerrar":
		a.mu.Lock()
		s := a.entrada
		a.mu.Unlock()
		if s != nil {
			s.encerrar("Desconectado pelo outro computador.")
		}
	case "chat":
		a.dispensarRecado()
		a.abrirConversa("entrada")
	case "bolha":
		a.mu.Lock()
		lado := a.ilha.bolhaLado
		a.mu.Unlock()
		if lado == "entrada" && a.hub.aberto() {
			// quem é acessado, com painel aberto: abre o chat ali mesmo
			a.hub.mandar(map[string]string{"t": "abrirchat", "lado": lado})
		} else {
			// quem acessa (saida), ou nada aberto: janela própria flutuante (não na aba)
			a.abrirConversa(lado)
		}
	case "dispensar":
		a.dispensarRecado()
	}
}

func (a *app) dispensarRecado() {
	a.mu.Lock()
	a.ilha.recado = ""
	a.mu.Unlock()
	a.mexerIlha()
}

func (a *app) ilhaApareceu() {
	a.mu.Lock()
	mudou := a.ilha.semTela
	a.ilha.semTela = false
	a.mu.Unlock()
	if mudou {
		a.estadoTudo()
	}
}

// ilhaFalhou: sem janela própria, o pedido precisa aparecer de outro jeito.
func (a *app) ilhaFalhou(err error) {
	a.mu.Lock()
	primeira := !a.ilha.semTela
	a.ilha.semTela = true
	s := a.entrada
	pedido := s != nil && s.estado == "pedido" && !s.porFora
	nome := ""
	if pedido {
		nome, s.porFora = s.nome, true
	}
	a.mu.Unlock()
	if primeira {
		registrar("sem janela de aviso: %v", err)
		a.estadoTudo()
	}
	if pedido {
		avisar("Pedido de acesso remoto", nome+" quer acessar este computador. Responda na janela do Rifty.", true)
		if !a.hub.aberto() {
			a.abrirPainel()
		}
	}
}

// esmaecer devolve uma cópia mais transparente.
func esmaecer(img *image.RGBA, k float64) *image.RGBA {
	n := image.NewRGBA(img.Rect)
	q := uint32(k * 256)
	for i, v := range img.Pix {
		n.Pix[i] = uint8(uint32(v) * q >> 8)
	}
	return n
}
