package main

import (
	"errors"
	"sync"
	"time"
)

var errTelaMk = errors.New("não consegui descobrir o tamanho da tela")

// Modo Mickey: dois computadores lado a lado, um só mouse e teclado. O cursor
// atravessa a borda da tela e passa a controlar o outro computador, sem vídeo —
// cada um usa a própria tela. Reaproveita a injeção (Entrada) e o vocabulário de
// teclas (map teclas) que já existem; a captura global do sistema é nova e fica
// nos arquivos por plataforma (mickey_windows.go, mickey_linux.go).
//
// Papéis:
//   - servidor: onde está o mouse/teclado físico. Captura, detecta a borda e,
//     quando o cursor atravessa, prende o cursor local e manda os movimentos.
//   - cliente: recebe os movimentos, anda o próprio cursor e injeta. Quando o
//     cursor volta pela borda oposta, devolve o controle ao servidor.

// Bordas da tela.
const (
	bordaDir   = 'd'
	bordaEsq   = 'e'
	bordaCima  = 'c'
	bordaBaixo = 'b'
)

// bordaDe lê a borda a partir do texto do painel ("d","e","c","b"); vazio ou
// desconhecido vira 0 (nenhuma — não atravessa).
func bordaDe(s string) byte {
	if s == "" {
		return 0
	}
	switch s[0] {
	case bordaDir:
		return bordaDir
	case bordaEsq:
		return bordaEsq
	case bordaCima:
		return bordaCima
	case bordaBaixo:
		return bordaBaixo
	default:
		return 0
	}
}

// bordaTxt devolve a letra da borda para o painel ("" quando nenhuma).
func bordaTxt(b byte) string {
	if b == 0 {
		return ""
	}
	return string(b)
}

// oposta devolve a borda por onde o cursor entra no outro computador.
func oposta(b byte) byte {
	switch b {
	case bordaDir:
		return bordaEsq
	case bordaEsq:
		return bordaDir
	case bordaCima:
		return bordaBaixo
	default:
		return bordaCima
	}
}

// eventoMk é um evento vindo da captura do sistema (lado servidor).
type eventoMk struct {
	tipo   string // "mover", "botao", "roda", "tecla", "borda"
	dx, dy int
	b      int
	baixo  bool
	cod    string // tecla no vocabulário neutro (chave do map teclas)
	borda  byte   // preenchido quando tipo == "borda"
	fx, fy int    // posição na borda, fração 0..65535 (onde o cursor saiu)
}

// capturaMickey é a captura global do sistema, implementada por plataforma.
type capturaMickey interface {
	Eventos() <-chan eventoMk // movimentos/teclas e o aviso de borda
	Remoto(ativo bool)        // true: prende e suprime o input local; false: devolve ao sistema
	SetBorda(b byte)          // muda a borda de passagem ao vivo (0 = nenhuma, não atravessa)
	Parar()
}

// mickey controla um lado do modo (servidor ou cliente).
type mickey struct {
	mu    sync.Mutex
	manda func(comando) // envia pelo canal P2P da sessão
	borda byte          // borda de passagem configurada (lado servidor)

	// servidor
	cap    capturaMickey
	remoto bool // o controle está no outro computador

	// cliente
	ent     Entrada
	w, h    int  // tela primária do cliente
	vx, vy  int  // cursor virtual do cliente
	aqui    bool // o controle está neste cliente
	entrada byte // por qual borda o cursor entra aqui (oposta à do servidor)

	// área de transferência compartilhada (os dois lados): copiou num PC, cola no outro
	clipMu    sync.Mutex
	clipMarca string // marca do último texto que escrevemos/mandamos, para não ecoar

	parar chan struct{}
}

// ---- Servidor (onde está o mouse/teclado físico) ----

func iniciarServidorMk(manda func(comando), borda byte) (*mickey, error) {
	cap, err := novaCapturaMickey(borda)
	if err != nil {
		return nil, err
	}
	m := &mickey{manda: manda, borda: borda, cap: cap, parar: make(chan struct{})}
	go m.lacoServidor()
	go m.vigiarClip()
	return m, nil
}

func (m *mickey) lacoServidor() {
	ev := m.cap.Eventos()
	// junta os micro-movimentos do mouse e envia num ritmo fixo (~120 Hz), senão
	// um mouse rápido manda centenas de comandos por segundo e trava.
	t := time.NewTicker(8 * time.Millisecond)
	defer t.Stop()
	var adx, ady int
	esvaziar := func() {
		if adx != 0 || ady != 0 {
			m.manda(comando{T: "mk-move", X: adx, Y: ady})
			adx, ady = 0, 0
		}
	}
	for {
		select {
		case <-m.parar:
			return
		case <-t.C:
			esvaziar()
		case e, ok := <-ev:
			if !ok {
				return
			}
			m.mu.Lock()
			if !m.remoto {
				if e.tipo == "borda" {
					m.remoto = true
					m.cap.Remoto(true)
					m.manda(comando{T: "mk-entra", C: string(oposta(e.borda)), X: e.fx, Y: e.fy})
				}
				m.mu.Unlock()
				continue
			}
			m.mu.Unlock()
			switch e.tipo {
			case "mover":
				adx += e.dx
				ady += e.dy
				// movimento grande (flick rápido): manda na hora, sem esperar o tick,
				// pra não acumular atraso justamente quando mais se nota
				if adx > 48 || adx < -48 || ady > 48 || ady < -48 {
					esvaziar()
				}
			case "botao":
				esvaziar() // garante que o clique chega depois do movimento
				m.manda(comando{T: "mk-btn", B: e.b, V: e.baixo})
			case "roda":
				m.manda(comando{T: "mk-roda", X: e.dx, Y: e.dy})
			case "tecla":
				esvaziar()
				m.manda(comando{T: "mk-key", C: e.cod, V: e.baixo})
			case "voltar": // tecla de emergência no servidor
				esvaziar()
				m.mu.Lock()
				if m.remoto {
					m.remoto = false
					m.cap.Remoto(false)
					m.manda(comando{T: "mk-volta"})
				}
				m.mu.Unlock()
			}
		}
	}
}

// ---- Cliente (recebe e injeta) ----

func iniciarClienteMk(manda func(comando)) (*mickey, error) {
	e, err := novaEntrada()
	if err != nil {
		return nil, err
	}
	w, h := telaVirtual() // a área inteira: assim o cursor alcança todos os monitores
	if w < 2 || h < 2 {
		e.Fechar()
		return nil, errTelaMk
	}
	// a borda de entrada é definida a cada passagem, pela mensagem mk-entra
	m := &mickey{manda: manda, ent: e, w: w, h: h, parar: make(chan struct{})}
	m.vx, m.vy = w/2, h/2
	go m.vigiarClip()
	return m, nil
}

// vigiarClip espelha a área de transferência (texto) entre os dois computadores:
// quando algo é copiado aqui, manda para o outro lado; o que chega é escrito aqui.
// Vale para os dois papéis (quem captura e quem injeta).
func (m *mickey) vigiarClip() {
	cb, err := clip()
	if err != nil {
		return // sem área de transferência disponível (ex.: Wayland sem suporte): segue sem
	}
	for len(cb.Mudou()) > 0 {
		<-cb.Mudou()
	}
	for cb.Viva() {
		select {
		case <-m.parar:
			return
		case <-cb.Mudou():
		case <-time.After(3 * time.Second):
			continue
		}
		time.Sleep(80 * time.Millisecond) // deixa o sistema assentar o conteúdo
		t, err := lerClip()
		if err != nil || t.oculto || t.tipo != "texto" || len(t.dados) == 0 || len(t.dados) > 256<<10 {
			continue
		}
		mc := t.marca()
		m.clipMu.Lock()
		repetido := mc == m.clipMarca
		if !repetido {
			m.clipMarca = mc
		}
		m.clipMu.Unlock()
		if !repetido {
			m.manda(comando{T: "mk-clip", C: string(t.dados)})
		}
	}
}

// setBorda muda ao vivo a borda de passagem no lado que captura (0 = nenhuma).
func (m *mickey) setBorda(b byte) {
	m.mu.Lock()
	m.borda = b
	m.mu.Unlock()
	if m.cap != nil {
		m.cap.SetBorda(b)
	}
}

// entrarCursor coloca o cursor virtual na borda de entrada, na posição da fração.
func (m *mickey) entrarCursor(fx, fy int) {
	switch m.entrada {
	case bordaEsq:
		m.vx, m.vy = 1, fy*m.h/65535
	case bordaDir:
		m.vx, m.vy = m.w-2, fy*m.h/65535
	case bordaCima:
		m.vx, m.vy = fx*m.w/65535, 1
	case bordaBaixo:
		m.vx, m.vy = fx*m.w/65535, m.h-2
	}
	m.injetarPos()
}

// moverCursor aplica o deslocamento; se o cursor voltar pela borda de entrada,
// devolve o controle ao servidor.
func (m *mickey) moverCursor(dx, dy int) {
	m.vx += dx
	m.vy += dy
	volta := false
	switch m.entrada {
	case bordaEsq:
		volta = m.vx <= 0
	case bordaDir:
		volta = m.vx >= m.w-1
	case bordaCima:
		volta = m.vy <= 0
	case bordaBaixo:
		volta = m.vy >= m.h-1
	}
	if volta {
		m.aqui = false
		m.manda(comando{T: "mk-sai"})
		return
	}
	// prende nas outras bordas (só volta pela borda de entrada)
	m.vx = max(0, min(m.w-1, m.vx))
	m.vy = max(0, min(m.h-1, m.vy))
	m.injetarPos()
}

func (m *mickey) injetarPos() {
	x := uint16(m.vx * 65535 / max(1, m.w-1))
	y := uint16(m.vy * 65535 / max(1, m.h-1))
	m.ent.MoverVirtual(x, y) // área inteira: alcança o segundo monitor
}

// Receber trata um comando vindo do outro computador (vale para os dois papéis).
func (m *mickey) Receber(c comando) {
	switch c.T {
	case "mk-sai": // servidor: o cliente devolveu o controle
		m.mu.Lock()
		if m.remoto {
			m.remoto = false
			m.cap.Remoto(false)
		}
		m.mu.Unlock()
	case "mk-entra": // cliente: assume o controle, entrando pela borda informada
		m.mu.Lock()
		m.aqui = true
		m.entrada = bordaDe(c.C)
		m.entrarCursor(c.X, c.Y)
		m.mu.Unlock()
	case "mk-volta": // cliente: o servidor retomou o controle (tecla de emergência)
		m.mu.Lock()
		m.aqui = false
		m.mu.Unlock()
	case "mk-clip": // chegou texto copiado no outro computador: escreve aqui
		t := conteudo{tipo: "texto", dados: []byte(c.C)}
		m.clipMu.Lock()
		m.clipMarca = t.marca() // marca antes de escrever, para o vigia não devolver
		m.clipMu.Unlock()
		escreverClip(t)
	case "mk-move":
		m.mu.Lock()
		if m.aqui {
			m.moverCursor(c.X, c.Y)
		}
		m.mu.Unlock()
	case "mk-btn":
		if m.ativoCliente() && c.B >= 0 && c.B <= 2 {
			m.ent.Botao(c.B, c.V)
		}
	case "mk-roda":
		if m.ativoCliente() {
			m.ent.Roda(max(-10, min(10, c.X)), max(-10, min(10, c.Y)))
		}
	case "mk-key":
		if m.ativoCliente() {
			if t, ok := teclas[c.C]; ok {
				m.ent.Tecla(t, c.V)
			}
		}
	}
}

func (m *mickey) ativoCliente() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.aqui
}

// Fechar encerra o modo e solta tudo.
func (m *mickey) Fechar() {
	select {
	case <-m.parar:
	default:
		close(m.parar)
	}
	if m.cap != nil {
		m.cap.Remoto(false)
		m.cap.Parar()
	}
	if m.ent != nil {
		m.ent.Fechar()
	}
}
