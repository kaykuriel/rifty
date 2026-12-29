package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/pion/webrtc/v3"
)

// Canal "arq": leva texto, imagem e arquivos nos dois sentidos, em paralelo
// com a tela. Cada envio é: I (início), A (um item), D (dados)..., F (fim).
// Quem recebe responde com K (quanto já gravou, e no fim se deu certo).

type inicio struct {
	ID     uint32 `json:"id"`
	Tipo   string `json:"tipo"`   // texto, imagem, arquivos
	Motivo string `json:"motivo"` // colar, enviar, copiado
	Nome   string `json:"nome"`
	N      int    `json:"n"`
	Total  int64  `json:"total"`
}

type item struct {
	ID      uint32 `json:"id"`
	Caminho string `json:"c"`
	Tam     int64  `json:"t"`
	Pasta   bool   `json:"p,omitempty"`
}

type retorno struct {
	ID    uint32 `json:"id"`
	Feito int64  `json:"r"`
	Fim   bool   `json:"f,omitempty"`
	Erro  string `json:"e,omitempty"`
}

const (
	bloco       = 32 * 1024
	janelaArq   = 4 << 20   // enviado e ainda não gravado do outro lado
	bufferArq   = 192 << 10 // pouco, para a tela não esperar atrás dos arquivos
	maxTexto    = 4 << 20
	maxImagem   = 64 << 20
	maxItens    = 20000
	maxCaminho  = 1024
	autoTrazer  = 20 << 20 // até aqui, o que foi copiado lá vem sozinho
	validadeCol = 24 * time.Hour
)

type canalArq struct {
	dc       *webrtc.DataChannel
	env, rec *fluxo
	fim      chan struct{}

	mu       sync.Mutex
	prox     uint32
	enviando map[uint32]*envio
	chegadas map[uint32]*chegada

	// aceitar decide se um envio do outro lado pode entrar; receber conclui.
	aceitar func(inicio) error
	receber func(*chegada) error
	mostrar func(id uint32, dir string, ini inicio, feito int64, estado, texto string)
}

type envio struct {
	ini     inicio
	feito   int64
	enviado int64
	aviso   chan struct{}
	pronto  bool
	erro    string
	parar   chan struct{}
	umaVez  sync.Once
}

func (e *envio) cancelar() { e.umaVez.Do(func() { close(e.parar) }) }

type chegada struct {
	ini     inicio
	mem     []byte // texto e imagem
	pasta   string // arquivos: pasta temporária
	arq     *os.File
	falta   int64
	feito   int64
	avisado int64
	itens   int
	topo    []string
	visto   time.Time
}

func (c *canalArq) mandar(tipo byte, v interface{}) error {
	b, _ := json.Marshal(v)
	return c.env.selarEnviar(append([]byte{tipo}, b...), c.dc.Send)
}

func (c *canalArq) aberto() bool {
	return c != nil && c.dc != nil && c.dc.ReadyState() == webrtc.DataChannelStateOpen
}

var errCancelado = errors.New("cancelado")

// enviar bloqueia até o outro lado confirmar. fonte escreve os itens.
func (c *canalArq) enviar(ini inicio, fonte func(*saidaArq) error) error {
	if !c.aberto() {
		return errors.New("o outro computador ainda não aceita arquivos; atualize o Rifty dele")
	}
	e := &envio{aviso: make(chan struct{}, 1), parar: make(chan struct{})}
	c.mu.Lock()
	c.prox += 2
	ini.ID = c.prox
	e.ini = ini
	c.enviando[ini.ID] = e
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.enviando, ini.ID)
		c.mu.Unlock()
	}()
	c.mostrar(ini.ID, "envio", ini, 0, "andando", "")
	s := &saidaArq{c: c, e: e}
	err := c.mandar('I', ini)
	if err == nil {
		err = fonte(s)
	}
	if err == nil && s.falta != 0 {
		err = errors.New("um arquivo mudou de tamanho durante o envio")
	}
	if err == nil {
		err = c.mandar('F', retorno{ID: ini.ID})
	}
	for err == nil {
		c.mu.Lock()
		pronto, erro := e.pronto, e.erro
		c.mu.Unlock()
		if erro != "" {
			err = errors.New(erro)
		} else if pronto {
			break
		} else {
			err = s.esperar()
		}
	}
	if err != nil {
		if e.erro == "" {
			c.mandar('X', retorno{ID: ini.ID, Erro: "o envio foi interrompido"})
		}
		c.mostrar(ini.ID, "envio", ini, e.feito, "erro", err.Error())
		return err
	}
	c.mostrar(ini.ID, "envio", ini, ini.Total, "pronto", "")
	return nil
}

type saidaArq struct {
	c     *canalArq
	e     *envio
	falta int64
	n     int
}

func (s *saidaArq) esperar() error {
	select {
	case <-s.e.aviso:
		return nil
	case <-s.e.parar:
		return errCancelado
	case <-s.c.fim:
		return errors.New("a conexão terminou")
	case <-time.After(60 * time.Second):
		return errors.New("o outro computador parou de responder")
	}
}

func (s *saidaArq) item(caminho string, tam int64, pasta bool) error {
	if s.falta != 0 {
		return errors.New("um arquivo mudou de tamanho durante o envio")
	}
	if s.n++; s.n > maxItens {
		return fmt.Errorf("são mais de %d arquivos; compacte antes de enviar", maxItens)
	}
	s.falta = tam
	return s.c.mandar('A', item{s.e.ini.ID, caminho, tam, pasta})
}

func (s *saidaArq) Write(b []byte) (int, error) {
	n := 0
	for len(b) > 0 {
		t := min(len(b), bloco)
		if int64(t) > s.falta {
			return n, errors.New("um arquivo mudou de tamanho durante o envio")
		}
		for {
			s.c.mu.Lock()
			pend, erro := s.e.enviado-s.e.feito, s.e.erro
			s.c.mu.Unlock()
			if erro != "" {
				return n, errors.New(erro)
			}
			select {
			case <-s.e.parar:
				return n, errCancelado
			default:
			}
			if pend < janelaArq {
				break
			}
			if err := s.esperar(); err != nil {
				return n, err
			}
		}
		for s.c.dc.BufferedAmount() > bufferArq {
			select {
			case <-s.c.fim:
				return n, errors.New("a conexão terminou")
			case <-s.e.parar:
				return n, errCancelado
			case <-time.After(2 * time.Millisecond):
			}
		}
		p := binary.BigEndian.AppendUint32([]byte{'D'}, s.e.ini.ID)
		if err := s.c.env.selarEnviar(append(p, b[:t]...), s.c.dc.Send); err != nil {
			return n, err
		}
		s.c.mu.Lock()
		s.e.enviado += int64(t)
		s.c.mu.Unlock()
		s.falta -= int64(t)
		n += t
		b = b[t:]
	}
	return n, nil
}

func (s *saidaArq) copiar(r io.Reader, tam int64) error {
	n, err := io.CopyBuffer(struct{ io.Writer }{s}, io.LimitReader(r, tam), make([]byte, 4*bloco))
	if err == nil && n != tam {
		err = errors.New("um arquivo mudou de tamanho durante o envio")
	}
	return err
}

// mensagem trata o que chega no canal (uma por vez, em ordem).
func (c *canalArq) mensagem(b []byte) error {
	if len(b) < 2 {
		return errors.New("mensagem curta")
	}
	switch b[0] {
	case 'K':
		var r retorno
		if json.Unmarshal(b[1:], &r) != nil {
			return errors.New("retorno inválido")
		}
		c.mu.Lock()
		e := c.enviando[r.ID]
		if e != nil {
			e.feito = max(e.feito, min(r.Feito, e.enviado))
			e.pronto = e.pronto || r.Fim && r.Erro == ""
			if r.Erro != "" {
				e.erro = limpar(r.Erro, 200)
			}
			select {
			case e.aviso <- struct{}{}:
			default:
			}
		}
		c.mu.Unlock()
		if e != nil && !r.Fim {
			c.mostrar(r.ID, "envio", e.ini, r.Feito, "andando", "")
		}
	case 'I':
		var i inicio
		if json.Unmarshal(b[1:], &i) != nil || i.Total < 0 || i.N < 0 {
			return errors.New("início inválido")
		}
		i.Nome = limpar(i.Nome, 200)
		err := c.aceitar(i)
		c.mu.Lock()
		if err == nil && (len(c.chegadas) >= 4 || c.chegadas[i.ID] != nil) {
			err = errors.New("há envios demais ao mesmo tempo")
		}
		c.mu.Unlock()
		n := &chegada{ini: i, visto: time.Now()}
		if err == nil {
			switch i.Tipo {
			case "texto":
				if i.Total > maxTexto {
					err = errors.New("texto grande demais")
				}
			case "imagem":
				if i.Total > maxImagem {
					err = errors.New("imagem grande demais")
				}
			case "arquivos":
				n.pasta, err = novaPastaDeChegada(i.Motivo)
			default:
				err = errors.New("tipo desconhecido")
			}
		}
		if err != nil {
			c.mandar('K', retorno{ID: i.ID, Fim: true, Erro: err.Error()})
			return nil
		}
		c.mu.Lock()
		c.chegadas[i.ID] = n
		c.mu.Unlock()
		c.mostrar(i.ID, "chegada", i, 0, "andando", "")
	case 'A':
		var i item
		if json.Unmarshal(b[1:], &i) != nil {
			return nil
		}
		a := c.chegando(i.ID)
		if a == nil {
			return nil
		}
		if err := a.abrir(i); err != nil {
			c.falhar(a, err)
		}
	case 'D':
		if len(b) < 5 {
			return nil
		}
		a := c.chegando(binary.BigEndian.Uint32(b[1:]))
		if a == nil {
			return nil
		}
		if err := a.gravar(b[5:]); err != nil {
			c.falhar(a, err)
			return nil
		}
		if a.feito-a.avisado >= 512<<10 || time.Since(a.visto) > 200*time.Millisecond {
			a.avisado, a.visto = a.feito, time.Now()
			c.mandar('K', retorno{ID: a.ini.ID, Feito: a.feito})
			c.mostrar(a.ini.ID, "chegada", a.ini, a.feito, "andando", "")
		}
	case 'F':
		var r retorno
		if json.Unmarshal(b[1:], &r) != nil {
			return nil
		}
		a := c.chegando(r.ID)
		if a == nil {
			return nil
		}
		err := a.fechar()
		if err == nil && a.falta != 0 {
			err = errors.New("chegou incompleto")
		}
		if err == nil {
			err = c.receber(a)
		}
		if err != nil {
			c.falhar(a, err)
			return nil
		}
		c.mu.Lock()
		delete(c.chegadas, r.ID)
		c.mu.Unlock()
		c.mandar('K', retorno{ID: r.ID, Feito: a.feito, Fim: true})
		c.mostrar(r.ID, "chegada", a.ini, a.feito, "pronto", "")
	case 'X':
		var r retorno
		if json.Unmarshal(b[1:], &r) == nil {
			c.descartar(r.ID, limpar(r.Erro, 200))
		}
	}
	return nil
}

func (c *canalArq) chegando(id uint32) *chegada {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.chegadas[id]
}

func novoCanalArq(dc *webrtc.DataChannel, env, rec *fluxo, fim chan struct{}, primeiro uint32) *canalArq {
	return &canalArq{dc: dc, env: env, rec: rec, fim: fim, prox: primeiro,
		enviando: map[uint32]*envio{}, chegadas: map[uint32]*chegada{}}
}

// ligar passa a tratar o que chega.
func (c *canalArq) ligar(falhou func()) {
	c.dc.OnMessage(func(m webrtc.DataChannelMessage) {
		b, err := c.rec.abrir(m.Data)
		if err == nil {
			err = c.mensagem(b)
		}
		if err != nil {
			go falhou()
		}
	})
}

// encerrar apaga o que chegou pela metade.
func (c *canalArq) encerrar() {
	if c == nil {
		return
	}
	c.mu.Lock()
	var ids []uint32
	for id := range c.chegadas {
		ids = append(ids, id)
	}
	c.mu.Unlock()
	for _, id := range ids {
		c.descartar(id, "a conexão terminou")
	}
}

func (c *canalArq) descartar(id uint32, motivo string) {
	c.mu.Lock()
	a := c.chegadas[id]
	delete(c.chegadas, id)
	c.mu.Unlock()
	if a != nil {
		a.limparTudo()
		c.mostrar(a.ini.ID, "chegada", a.ini, a.feito, "erro", motivo)
	}
}

func (c *canalArq) falhar(a *chegada, err error) {
	c.mandar('K', retorno{ID: a.ini.ID, Feito: a.feito, Fim: true, Erro: err.Error()})
	c.descartar(a.ini.ID, err.Error())
}

func (c *canalArq) cancelar(id uint32) {
	c.mu.Lock()
	e, a := c.enviando[id], c.chegadas[id]
	c.mu.Unlock()
	if e != nil {
		e.cancelar()
	} else if a != nil {
		c.falhar(a, errCancelado)
	}
}

func (a *chegada) limparTudo() {
	a.fechar()
	if a.pasta != "" {
		os.RemoveAll(a.pasta)
	}
}

func (a *chegada) fechar() error {
	if a.arq == nil {
		return nil
	}
	err := a.arq.Close()
	a.arq = nil
	return err
}

func (a *chegada) abrir(i item) error {
	if a.falta != 0 {
		return errors.New("chegou incompleto")
	}
	if err := a.fechar(); err != nil {
		return err
	}
	if a.itens++; a.itens > maxItens || i.Tam < 0 {
		return errors.New("itens demais")
	}
	if a.pasta == "" {
		a.falta = i.Tam
		return nil
	}
	rel, err := caminhoSeguro(i.Caminho)
	if err != nil {
		return err
	}
	if t := strings.SplitN(rel, "/", 2)[0]; len(a.topo) == 0 || a.topo[len(a.topo)-1] != t {
		novo := true
		for _, x := range a.topo {
			novo = novo && x != t
		}
		if novo {
			a.topo = append(a.topo, t)
		}
	}
	p := filepath.Join(a.pasta, filepath.FromSlash(rel))
	if i.Pasta {
		return os.MkdirAll(p, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	// O_EXCL: nunca segue nem sobrescreve o que já estiver lá
	if a.arq, err = os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err != nil {
		return err
	}
	a.falta = i.Tam
	return nil
}

func (a *chegada) gravar(b []byte) error {
	if int64(len(b)) > a.falta {
		return errors.New("dados a mais")
	}
	a.falta -= int64(len(b))
	a.feito += int64(len(b))
	if a.pasta == "" {
		lim := maxTexto
		if a.ini.Tipo == "imagem" {
			lim = maxImagem
		}
		if len(a.mem)+len(b) > lim {
			return errors.New("grande demais")
		}
		a.mem = append(a.mem, b...)
		return nil
	}
	if a.arq == nil {
		return errors.New("dados sem arquivo")
	}
	_, err := a.arq.Write(b)
	return err
}

var reservados = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true}

func init() {
	for i := '1'; i <= '9'; i++ {
		reservados["COM"+string(i)], reservados["LPT"+string(i)] = true, true
	}
}

// caminhoSeguro só deixa passar caminhos relativos que ficam dentro da pasta
// de destino, e troca caracteres que o Windows não aceita.
func caminhoSeguro(c string) (string, error) { return caminhoSeguroEm(c, runtime.GOOS == "windows") }

func caminhoSeguroEm(c string, windows bool) (string, error) {
	ruim := errors.New("nome de arquivo inválido")
	if c == "" || len(c) > maxCaminho || !utf8.ValidString(c) || strings.HasPrefix(c, "/") {
		return "", ruim
	}
	var r []string
	for _, p := range strings.Split(c, "/") {
		if p == "" || p == "." || p == ".." {
			return "", ruim
		}
		p = strings.Map(func(x rune) rune {
			if x < 32 || x == 127 || windows && strings.ContainsRune(`<>:"|?*\`, x) {
				return '_'
			}
			return x
		}, p)
		if windows {
			p = strings.TrimRight(p, ". ")
		}
		if p == "" {
			return "", ruim
		}
		if windows && reservados[strings.ToUpper(strings.TrimSpace(strings.SplitN(p, ".", 2)[0]))] {
			p = "_" + p
		}
		r = append(r, p)
	}
	s := path.Join(r...)
	if !filepath.IsLocal(filepath.FromSlash(s)) {
		return "", ruim
	}
	return s, nil
}

// ---------- pastas ----------

func pastaColar() string { return filepath.Join(pasta(), "colar") }

func novaPastaDeChegada(motivo string) (string, error) {
	base := pastaColar()
	limparColar(time.Hour)
	if motivo == "enviar" {
		base = pastaDownloads()
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(base, ".rifty-")
}

// limparColar apaga arquivos de colar antigos; só mexe nas pastas que o Rifty criou.
func limparColar(validade time.Duration) {
	l, _ := os.ReadDir(pastaColar())
	for _, e := range l {
		if i, err := e.Info(); err == nil && strings.HasPrefix(e.Name(), ".rifty-") && time.Since(i.ModTime()) > validade {
			os.RemoveAll(filepath.Join(pastaColar(), e.Name()))
		}
	}
}

// entregar tira os arquivos da pasta temporária e põe em destino, sem sobrescrever.
func (a *chegada) entregar(destino string) ([]string, error) {
	var r []string
	for _, t := range a.topo {
		ext := filepath.Ext(t)
		nome := strings.TrimSuffix(t, ext)
		if nome == "" {
			nome, ext = t, ""
		}
		alvo := filepath.Join(destino, t)
		for i := 2; ; i++ {
			if _, err := os.Lstat(alvo); errors.Is(err, fs.ErrNotExist) {
				break
			}
			alvo = filepath.Join(destino, nome+" ("+strconv.Itoa(i)+")"+ext)
		}
		if err := renomear(filepath.Join(a.pasta, t), alvo); err != nil {
			return r, err
		}
		r = append(r, alvo)
	}
	os.RemoveAll(a.pasta)
	return r, nil
}

func (a *chegada) caminhos() []string {
	var r []string
	for _, t := range a.topo {
		r = append(r, filepath.Join(a.pasta, t))
	}
	return r
}

// ---------- ler do disco ----------

// medir soma o que há em uma lista de arquivos e pastas.
func medir(lista []string) (n int, total int64, err error) {
	for _, p := range lista {
		err = andar(p, func(_, _ string, i fs.FileInfo) error {
			if n++; n > maxItens {
				return fmt.Errorf("são mais de %d arquivos; compacte antes de enviar", maxItens)
			}
			if !i.IsDir() {
				total += i.Size()
			}
			return nil
		})
		if err != nil {
			return
		}
	}
	return
}

// andar percorre p; atalhos dentro de pastas são ignorados.
func andar(p string, f func(real, rel string, i fs.FileInfo) error) error {
	i, err := os.Stat(p)
	if err != nil {
		return err
	}
	base := filepath.Base(p)
	if !i.IsDir() {
		if !i.Mode().IsRegular() {
			return nil
		}
		return f(p, base, i)
	}
	return filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		r, err := filepath.Rel(p, q)
		if err != nil {
			return err
		}
		return f(q, path.Join(base, filepath.ToSlash(r)), i)
	})
}

func (s *saidaArq) disco(lista []string) error {
	for _, p := range lista {
		err := andar(p, func(real, rel string, i fs.FileInfo) error {
			if i.IsDir() {
				return s.item(rel, 0, true)
			}
			f, err := os.Open(real)
			if err != nil {
				return err
			}
			defer f.Close()
			if err := s.item(rel, i.Size(), false); err != nil {
				return err
			}
			return s.copiar(f, i.Size())
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func nomeDe(lista []string) string {
	if len(lista) == 1 {
		return filepath.Base(lista[0])
	}
	return fmt.Sprintf("%d itens", len(lista))
}

// enviarConteudo manda o que está na área de transferência.
func (c *canalArq) enviarConteudo(t conteudo, motivo string) error {
	switch t.tipo {
	case "texto", "imagem":
		nome := "Texto"
		if t.tipo == "imagem" {
			nome = "Imagem"
		}
		return c.enviar(inicio{Tipo: t.tipo, Motivo: motivo, Nome: nome, N: 1, Total: int64(len(t.dados))}, func(s *saidaArq) error {
			if err := s.item("-", int64(len(t.dados)), false); err != nil {
				return err
			}
			_, err := s.Write(t.dados)
			return err
		})
	case "arquivos":
		n, total, err := medir(t.lista)
		if err != nil {
			return err
		}
		return c.enviar(inicio{Tipo: "arquivos", Motivo: motivo, Nome: nomeDe(t.lista), N: n, Total: total}, func(s *saidaArq) error { return s.disco(t.lista) })
	}
	return errors.New("não há nada copiado")
}

func (a *chegada) conteudo() conteudo {
	if a.ini.Tipo == "arquivos" {
		return conteudo{tipo: "arquivos", lista: a.caminhos()}
	}
	return conteudo{tipo: a.ini.Tipo, dados: a.mem}
}
