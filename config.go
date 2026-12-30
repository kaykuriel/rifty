package main

import (
	"crypto/hmac"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/pion/webrtc/v3"
	"golang.org/x/crypto/argon2"
)

// config fica só na conta do usuário (permissão 0600).
type config struct {
	Codigo  string   `json:"codigo"`
	Senha   *senha   `json:"senha,omitempty"`
	Nome    string   `json:"nome,omitempty"`
	Brokers string   `json:"brokers,omitempty"`
	Turn    string   `json:"turn,omitempty"`
	SoLAN   bool     `json:"so_lan,omitempty"`
	Stun    []string `json:"stun,omitempty"`

	SemPedido   bool              `json:"sem_pedido,omitempty"`   // não aceita o acesso normal, só com senha
	AvisarSenha bool              `json:"avisar_senha,omitempty"` // mostra o aviso na tela também na entrada com senha
	Painel      map[string]string `json:"painel,omitempty"`       // preferências de tela
}

// senha guarda só o resultado do Argon2id, nunca o texto.
type senha struct {
	Sal   []byte `json:"sal"`
	Chave []byte `json:"chave"`
}

func pasta() string {
	if d := os.Getenv("RIFTY_DIR"); d != "" {
		return d
	}
	d, err := os.UserConfigDir()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, "rifty")
}

func arquivo(n string) string { return filepath.Join(pasta(), n) }

func gravar(n string, b []byte) error {
	if err := os.MkdirAll(pasta(), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(pasta(), "."+filepath.Base(n)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return renomear(f.Name(), arquivo(n))
}

func lerConfig() (config, error) {
	var c config
	b, err := os.ReadFile(arquivo("config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	return c, err
}

func (c config) salvar() error {
	b, _ := json.MarshalIndent(c, "", "  ")
	return gravar("config.json", append(b, '\n'))
}

const senhaMinima = 8

func chaveDaSenha(texto string, sal []byte) []byte {
	return argon2.IDKey([]byte(texto), sal, 3, 64*1024, 2, 32)
}

func novaSenha(texto string) (*senha, error) {
	if utf8.RuneCountInString(texto) < senhaMinima {
		return nil, errors.New("a senha precisa ter pelo menos 8 caracteres")
	}
	if len(texto) > 256 {
		return nil, errors.New("a senha é longa demais")
	}
	sal := aleatorio(16)
	return &senha{sal, chaveDaSenha(texto, sal)}, nil
}

// prova mostra que um lado sabe a senha sem enviá-la.
func prova(chave []byte, quem string, sid, rv, rh []byte) []byte {
	return derivar(chave, "prova "+quem, sid, rv, rh)
}

// ---------- entrada com senha, lado de quem é acessado ----------

type desafio struct {
	rv, rh   []byte
	nome, so string
	quando   time.Time
	chat     bool
}

const tentativas = 5

// bloquear trava as senhas por um tempo que dobra: 1 min, 2 min, 4 min... até 1 h.
func (a *app) errou() {
	a.falhas++
	if a.falhas >= tentativas {
		d := time.Minute << min(a.falhas-tentativas, 6)
		a.bloqueio = time.Now().Add(min(d, time.Hour))
	}
}

// soltou diz se a ligação direta desta sessão está sem resposta.
func (s *anfitriao) soltou() bool {
	if s.pc == nil {
		return false
	}
	e := s.pc.ConnectionState()
	return e != webrtc.PeerConnectionStateConnected && e != webrtc.PeerConnectionStateConnecting && e != webrtc.PeerConnectionStateNew
}

func (a *app) entrarComSenha(k *chaves, r recado, resp string) {
	sid := string(r.Sid)
	so := func(t string) { a.enviar(k, resp, recado{T: t, Sid: r.Sid}) }
	a.mu.Lock()
	s := a.entrada
	if s != nil && string(s.sid) == sid { // o "aceito" se perdeu no caminho: repete
		m := recado{T: "aceito", Sid: r.Sid, Rnd: s.rh, Mac: s.mac, Nome: a.nome, SO: nomeSO()}
		a.mu.Unlock()
		if s.mac != nil {
			a.enviar(k, resp, m)
		}
		return
	}
	// quem caiu e está voltando não espera a sessão morta expirar
	morta := s != nil && s.pk != nil && s.nome == limpar(r.Nome, 40) && s.soltou()
	negar := ""
	switch {
	case a.cfg.Senha == nil:
		negar = "sem_senha"
	case time.Now().Before(a.bloqueio):
		negar = "bloqueado"
	case s != nil && s.estado != "pedido" && !morta && a.desafios[sid] == nil:
		negar = "ocupado"
	}
	if negar != "" {
		a.mu.Unlock()
		so(negar)
		return
	}
	d := a.desafios[sid]
	if r.T == "ola" {
		if d == nil {
			for i, x := range a.desafios {
				if time.Since(x.quando) > time.Minute {
					delete(a.desafios, i)
				}
			}
			if len(a.desafios) >= 32 || len(r.Rnd) != 32 {
				a.mu.Unlock()
				return
			}
			d = &desafio{r.Rnd, aleatorio(32), limpar(r.Nome, 40), limpar(r.SO, 20), time.Now(), r.Chat}
			a.desafios[sid] = d
		}
		m := recado{T: "desafio", Sid: r.Sid, Rnd: d.rh, Sal: a.cfg.Senha.Sal, Nome: a.nome, SO: nomeSO()}
		a.mu.Unlock()
		a.enviar(k, resp, m)
		return
	}
	// prova: cada desafio vale uma tentativa só
	if d == nil {
		a.mu.Unlock()
		return
	}
	delete(a.desafios, sid)
	pk := a.cfg.Senha.Chave
	if !hmac.Equal(r.Mac, prova(pk, "visitante", r.Sid, d.rv, d.rh)) {
		a.errou()
		n := a.falhas
		a.lembrar(r.Sid, "senha_errada")
		a.mu.Unlock()
		registrar("senha errada, tentativa de %s (%s), %d seguida(s)", d.nome, d.so, n)
		so("senha_errada")
		return
	}
	a.falhas = 0
	if s != nil && s.estado != "pedido" {
		if s.nome != d.nome || !s.soltou() { // voltou ao ar enquanto isso
			a.mu.Unlock()
			so("ocupado")
			return
		}
		go s.encerrar("a conexão caiu e " + s.nome + " voltou")
		s = nil
	}
	n := novoAnfitriao(a, k, r.Sid, d.rv, d.rh, d.nome, d.so, r.Mickey)
	n.estado, n.controle, n.pk = "conectando", true, pk
	n.chat, n.avisa = d.chat, a.cfg.AvisarSenha
	n.mac = prova(pk, "anfitriao", r.Sid, d.rv, d.rh)
	a.entrada = n
	if s != nil {
		a.lembrar(s.sid, "ocupado") // havia um pedido sem resposta na tela
	}
	a.mu.Unlock()
	if s != nil {
		s.umaVez.Do(func() { close(s.fim) })
		a.enviar(s.k, topicoResposta(s.k, s.sid), recado{T: "ocupado", Sid: s.sid})
	}
	registrar("%s (%s) entrou com a senha", n.nome, n.so)
	a.enviar(k, resp, recado{T: "aceito", Sid: r.Sid, Rnd: d.rh, Mac: n.mac, Nome: a.nome, SO: nomeSO()})
	a.mexerIlha()
	a.estadoTudo()
	n.vigiar()
}
