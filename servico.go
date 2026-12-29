package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pion/webrtc/v3"
)

// registrar anota no rifty.log quem entrou, quando, e o que deu errado.
func registrar(f string, v ...interface{}) { log.Printf(f, v...) }

func abrirRegistro() {
	log.SetFlags(log.Ldate | log.Ltime)
	os.MkdirAll(pasta(), 0o700)
	n := arquivo("rifty.log")
	if i, err := os.Stat(n); err == nil && i.Size() > 1<<20 {
		os.Rename(n, n+".antigo")
	}
	if f, err := os.OpenFile(n, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		log.SetOutput(io.MultiWriter(f, os.Stderr)) // no Windows não há stderr; o arquivo vem primeiro
	}
}

// registroDoComando faz os comandos anotarem no mesmo rifty.log, sem sujar o terminal.
func registroDoComando() {
	os.MkdirAll(pasta(), 0o700)
	if f, err := os.OpenFile(arquivo("rifty.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		log.SetFlags(log.Ldate | log.Ltime)
		log.SetOutput(f)
	}
}

// servico é o que fica rodando em segundo plano.
func servico(args []string) error {
	cfg, err := lerConfig()
	if err != nil {
		return fmt.Errorf("a configuração em %s está com problema: %w", arquivo("config.json"), err)
	}
	fl := flag.NewFlagSet("rifty servico", flag.ContinueOnError)
	nome, brokers, turn := cfg.Nome, cfg.Brokers, cfg.Turn
	if nome == "" {
		nome, _ = os.Hostname()
	}
	if brokers == "" {
		brokers = brokersPadrao
	}
	porta := fl.Int("porta", 0, "porta do painel (0 = automática)")
	fl.StringVar(&nome, "nome", nome, "nome deste computador")
	fl.StringVar(&brokers, "brokers", brokers, "brokers MQTT do ponto de encontro, separados por vírgula")
	soLAN := fl.Bool("so-lan", cfg.SoLAN, "usar só a rede local, sem internet")
	semLAN := fl.Bool("sem-lan", false, "não procurar na rede local")
	fl.StringVar(&turn, "turn", turn, "servidor TURN opcional: turn:host:3478,usuario,senha")
	if err := fl.Parse(args); err != nil {
		return nil
	}
	abrirRegistro()
	if !trancar() {
		registrar("o Rifty já está rodando")
		return nil
	}
	prepararSistema()
	ctx, cancelar := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancelar()

	a := &app{cfg: cfg, nome: limpar(nome, 40), sempre: inicioLigado(), hub: &hub{js: map[*janela]bool{}},
		antigos: map[string]string{}, desafios: map[string]*desafio{}}
	a.sistema = sistemaDetalhado()
	a.conversas, a.acessos = novasConversas(a), lerHistorico()
	a.ilha.mudou = make(chan struct{}, 1)
	a.pcs = novaAgenda(a)
	stuns := cfg.Stun
	if len(stuns) == 0 {
		stuns = []string{"stun.cloudflare.com:3478", "stun.l.google.com:19302"}
	}
	if *soLAN {
		stuns = nil
	}
	var lista []string
	if !*soLAN {
		for _, b := range strings.Split(brokers, ",") {
			if b = strings.TrimSpace(b); b != "" {
				lista = append(lista, b)
			}
		}
		for _, s := range stuns {
			a.ice = append(a.ice, webrtc.ICEServer{URLs: []string{"stun:" + s}})
		}
	}
	if turn != "" {
		p := strings.SplitN(turn, ",", 3)
		if len(p) != 3 {
			return errors.New("o TURN precisa ser turn:host:3478,usuario,senha")
		}
		a.ice = append(a.ice, webrtc.ICEServer{URLs: []string{p[0]}, Username: p[1], Credential: p[2], CredentialType: webrtc.ICECredentialTypePassword})
	}
	a.bus = novoBarramento(ctx, lista, !*semLAN)
	// um código por computador: fica também em um arquivo só dele, que
	// sobrevive a uma reinstalação e a um config.json perdido
	if cfg.Codigo == "" {
		b, _ := os.ReadFile(arquivo("codigo"))
		cfg.Codigo = strings.TrimSpace(string(b))
	}
	if c, err := normalizarCodigo(cfg.Codigo); err == nil {
		a.usarCodigo(c)
	} else {
		a.trocarCodigo()
	}

	// porta e chave estáveis entre reinícios: a aba do painel que ficou aberta
	// continua valendo depois de reiniciar o PC. Antes eram sorteadas a cada vez,
	// e a aba/atalho antigo apontava para um endereço que não existia mais.
	if *porta == 0 {
		if b, _ := os.ReadFile(arquivo("porta")); len(b) > 0 {
			if p, e := strconv.Atoi(strings.TrimSpace(string(b))); e == nil && p > 0 && p < 65536 {
				*porta = p
			}
		}
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *porta))
	if err != nil && *porta != 0 {
		ln, err = net.Listen("tcp", "127.0.0.1:0") // a porta salva está ocupada: pega outra livre
	}
	if err != nil {
		return err
	}
	if _, p, e := net.SplitHostPort(ln.Addr().String()); e == nil {
		gravar("porta", []byte(p)) // o próximo boot reusa a mesma porta
	}
	base := "http://" + ln.Addr().String()
	chaveB, _ := os.ReadFile(arquivo("chave"))
	chave := strings.TrimSpace(string(chaveB))
	if len(chave) != 32 { // 16 bytes em hex; vazia ou corrompida: gera e guarda
		chave = hex.EncodeToString(aleatorio(16))
		gravar("chave", []byte(chave))
	}
	go http.Serve(ln, a.rotas(base, chave, cancelar))
	// só este usuário lê o arquivo; é por ele que o comando "rifty" acha o painel
	if err := gravar("painel", []byte(base+"/"+chave+"/\n")); err != nil {
		return err
	}
	defer os.Remove(arquivo("painel"))
	registrar("Rifty %s ligado", versao)
	go bandeja(a, cancelar)
	go a.cuidarIlha(ctx)
	go a.cuidarAtualizacao(ctx) // checa e instala versões novas do GitHub quando ocioso

	go a.cuidarIP(ctx, stuns)
	go a.pcs.ciclo(ctx)
	limparColar(validadeCol)
	time.AfterFunc(5*time.Second, limparVelhos) // o programa antigo já saiu do ar

	antes, lanAntes := -1, false
	rede, relogio, n := ipLocal(), time.Now().Round(0), 0
	t := time.NewTicker(time.Second)
	for {
		select {
		case <-t.C:
			a.mu.Lock()
			a.pongs = 0
			a.mu.Unlock()
			// relógio saltou: o PC estava suspenso. IP mudou: trocou de rede.
			agora := time.Now().Round(0)
			pulou := agora.Sub(relogio) > 15*time.Second
			relogio = agora
			if n++; pulou || n%5 == 0 {
				if ip := ipLocal(); pulou || ip != rede {
					rede = ip
					a.bus.acordar()
				}
			}
			ok, _ := a.bus.internet()
			if l := a.bus.redeLocal() != nil; ok != antes || l != lanAntes {
				antes, lanAntes = ok, l
				a.estadoTudo()
			}
		case <-ctx.Done():
			a.mu.Lock()
			s, v := a.entrada, a.saida
			a.mu.Unlock()
			if s != nil {
				s.encerrar("O outro computador fechou o Rifty.")
			}
			if v != nil {
				v.encerrar("")
			}
			time.Sleep(100 * time.Millisecond) // solta teclas presas
			tirarIcone()
			registrar("Rifty desligado")
			return nil
		}
	}
}

// rotas do painel. Tudo fica atrás de uma chave aleatória; o navegador é aberto
// com um bilhete de uso único, para a chave não aparecer na lista de processos.
func (a *app) rotas(base, chave string, desligar func()) http.Handler {
	raiz, _ := fs.Sub(web, "web")
	arq := http.FileServer(http.FS(raiz))
	mux := http.NewServeMux()
	type passe struct {
		quando time.Time
		ir     string // página para onde leva
	}
	var mu sync.Mutex
	bilhetes := map[string]passe{}
	novo := func(ir string) string {
		b := hex.EncodeToString(aleatorio(16))
		mu.Lock()
		defer mu.Unlock()
		for k, t := range bilhetes {
			if time.Since(t.quando) > time.Minute {
				delete(bilhetes, k)
			}
		}
		bilhetes[b] = passe{time.Now(), ir}
		return b
	}
	a.mu.Lock()
	a.bilhete = func(ir string) string { return base + "/abrir/" + novo(ir) }
	a.mu.Unlock()
	p := "/" + chave + "/"
	mux.HandleFunc(p+"ws", a.servirWS)
	mux.HandleFunc(p+"enviar", a.receberDoNavegador)
	mux.HandleFunc(p+"importar", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			return
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
		m := map[string]interface{}{}
		if err == nil {
			m["novos"], m["iguais"], m["grupos"], err = a.pcs.importar(b)
		}
		if err != nil {
			m["erro"] = err.Error()
		}
		json.NewEncoder(w).Encode(m)
		a.pcs.avisar()
	})
	mux.HandleFunc(p+"vivo", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		json.NewEncoder(w).Encode(vida{versao, a.codigo, a.sempre, a.cfg.Senha != nil})
	})
	mux.HandleFunc(p+"sair", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			desligar()
		}
	})
	mux.HandleFunc(p+"trocar", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			a.trocarCodigo()
			registrar("código trocado pelo terminal")
		}
	})
	mux.HandleFunc(p+"bilhete", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			return
		}
		io.WriteString(w, novo(""))
	})
	mux.HandleFunc("/abrir/", func(w http.ResponseWriter, r *http.Request) {
		b := strings.TrimPrefix(r.URL.Path, "/abrir/")
		mu.Lock()
		t, ok := bilhetes[b]
		delete(bilhetes, b)
		mu.Unlock()
		if !ok || time.Since(t.quando) > time.Minute {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, "Este endereço já foi usado. Digite rifty no terminal para abrir o painel de novo.")
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, p+t.ir, http.StatusSeeOther)
	})
	mux.Handle(p, http.StripPrefix("/"+chave, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		arq.ServeHTTP(w, r)
	})))
	return mux
}

type vida struct {
	Versao string `json:"versao"`
	Codigo string `json:"codigo"`
	Sempre bool   `json:"sempre"`
	Senha  bool   `json:"senha"`
}

var local = &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}

// painelVivo devolve o endereço do Rifty que está rodando, se houver.
func painelVivo() (string, *vida) {
	b, err := os.ReadFile(arquivo("painel"))
	u := strings.TrimSpace(string(b))
	if err != nil || !strings.HasPrefix(u, "http://127.0.0.1:") {
		return "", nil
	}
	r, err := local.Get(u + "vivo")
	if err != nil {
		return "", nil
	}
	defer r.Body.Close()
	var v vida
	if r.StatusCode != 200 || json.NewDecoder(r.Body).Decode(&v) != nil {
		return "", nil
	}
	return u, &v
}

func bilhete(painel string) (string, error) {
	r, err := local.Post(painel+"bilhete", "text/plain", nil)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 100))
	if err != nil || len(b) != 32 {
		return "", errors.New("o painel não respondeu")
	}
	return painel[:strings.Index(painel[7:], "/")+7] + "/abrir/" + string(b), nil
}

func esperarPainel() (string, *vida, error) {
	for i := 0; i < 60; i++ {
		if u, v := painelVivo(); v != nil {
			return u, v, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return "", nil, fmt.Errorf("o Rifty não ligou; veja o que houve em %s", arquivo("rifty.log"))
}

// ---------- comandos ----------

func euMesmo() string {
	e, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(e); err == nil {
		e = r
	}
	return e
}

func resumo(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(b)
	return string(h[:])
}

func mesmoArquivo(a, b string) bool {
	x, e1 := os.Stat(a)
	y, e2 := os.Stat(b)
	return e1 == nil && e2 == nil && os.SameFile(x, y)
}

// mesmoLocal: além de comparar os arquivos (o que exige abri-los), compara os
// caminhos já resolvidos. No Windows, um .exe em uso às vezes não deixa o
// SameFile confirmar; sem este reforço, o Rifty tentaria se regravar por cima e
// tomaria "Access is denied".
func mesmoLocal(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if mesmoArquivo(a, b) {
		return true
	}
	na, nb := normalizarCaminho(a), normalizarCaminho(b)
	return na != "" && na == nb
}

func normalizarCaminho(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		p = a
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

func instalado() bool { _, err := os.Stat(destino()); return err == nil }

// copiarPrograma põe este executável no lugar fixo, mesmo com o antigo em uso.
// Se uma pasta não aceitar, tenta a próxima; em último caso ele fica onde está.
func copiarPrograma() error {
	eu := euMesmo()
	if instalado() {
		d := destino()
		if mesmoLocal(eu, d) {
			return noCaminho()
		}
		b, err := os.ReadFile(eu)
		if err != nil {
			return err
		}
		return porEm(d, b)
	}
	// Já estou rodando de um lugar de instalação? Então não recopio o .exe (está em
	// uso e o Windows recusaria), só acerto o registro e o PATH. É isto que faz o
	// "Sempre ligado" funcionar com o Rifty já instalado, sem o erro de gravação.
	for _, d := range lugares() {
		if mesmoLocal(eu, d) {
			fixarDestino(d) // melhor esforço: já estou aqui
			return noCaminho()
		}
	}
	b, err := os.ReadFile(eu)
	if err != nil {
		return err
	}
	for _, d := range lugares() {
		if mesmoLocal(eu, d) {
			continue // nunca grava por cima de si mesmo
		}
		if err = porEm(d, b); err == nil {
			err = fixarDestino(d)
		}
		if err == nil {
			return noCaminho()
		}
		registrar("instalar: %s não aceitou o programa: %v", filepath.Dir(d), err)
	}
	if e := ficarAqui(eu); e != nil {
		registrar("instalar: também não dá para ficar em %s: %v", filepath.Dir(eu), e)
		return err
	}
	registrar("instalar: o programa vai rodar de %s", eu)
	return noCaminho()
}

func porEm(d string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(d), 0o755); err != nil {
		return err
	}
	// nome diferente a cada vez: uma sobra presa não atrapalha a próxima
	n := d + "." + hex.EncodeToString(aleatorio(3)) + ".novo"
	if err := os.WriteFile(n, b, 0o755); err != nil {
		os.Remove(n)
		return err
	}
	os.Chmod(n, 0o755)
	if err := trocarArquivo(n, d); err != nil {
		os.Remove(n)
		return err
	}
	return nil
}

func abrir() error {
	u, v := painelVivo()
	if v != nil && maisNova(v.Versao, versao) {
		return mostrar(u, v) // abriram um arquivo antigo que sobrou: não volta a versão
	}
	if instalado() && !mesmoArquivo(euMesmo(), destino()) && resumo(euMesmo()) != resumo(destino()) {
		dizer("Atualizando o Rifty para a versão %s…", versao)
		return instalar() // rodaram um arquivo diferente do instalado: é atualização
	}
	if instalaSozinho && !instalado() {
		err := instalar()
		if err == nil {
			return nil
		}
		// não instalou: roda de onde está, para não deixar a pessoa na mão
		registrar("não deu para instalar: %v", err)
		u, v = painelVivo()
	}
	if v != nil && v.Versao != versao {
		parar() // senão abriria o painel da versão antiga, como se nada tivesse mudado
		garantirParado()
		v = nil
	}
	if v == nil {
		if err := iniciar(); err != nil {
			return err
		}
		var err error
		if u, v, err = esperarPainel(); err != nil {
			return err
		}
	}
	return mostrar(u, v)
}

func mostrar(u string, v *vida) error {
	b, err := bilhete(u)
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		if err := abrirJanela(b, false); err != nil {
			return fmt.Errorf("o Rifty está ligado, mas o painel não abriu: %w", err)
		}
	} else if err := abrirNavegador(b); err != nil {
		dizer("Abra este endereço no navegador: %s", b)
	}
	apresentar(v)
	return nil
}

func instalar() error {
	registroDoComando()
	ligado := !instalado() || inicioLigado() // atualizar respeita a escolha de não ligar sozinho
	// primeiro copia, depois para o antigo: se a cópia falhar, ele continua no ar
	err := copiarPrograma()
	parei := false
	if err != nil && arquivoEmUso(err) {
		// quase sempre é o próprio Rifty antigo segurando o .exe. Para ele e tenta
		// de novo: aí o arquivo está livre, sem depender de mexer no antivírus.
		registrar("instalar: gravação bloqueada (%v); parando o Rifty antigo e tentando de novo", err)
		parar()
		garantirParado()
		parei = true
		err = copiarPrograma()
	}
	if err != nil {
		if parei {
			iniciar() // a cópia antiga continua intacta
		}
		return err
	}
	parar()
	garantirParado()
	limparVelhos()
	instalarApp() // ícone no menu/dock (Linux) e atalho no menu Iniciar (Windows)
	if ligado {
		if err := ligarInicio(); err != nil {
			return err
		}
	}
	if err := iniciar(); err != nil {
		return err
	}
	u, v, err := esperarPainel()
	if err != nil {
		return err
	}
	if v.Versao != versao {
		return fmt.Errorf("a versão %s ainda está rodando e não quis sair. Reinicie o computador e abra este arquivo de novo", v.Versao)
	}
	limparOutrosLugares()
	limparDistribuicoes(filepath.Dir(euMesmo()), euMesmo(), destino(), runtime.GOOS, v.Versao)
	return mostrar(u, v)
}

// maisNova compara versões como 0.7 e 0.7.2.
func maisNova(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) || i < len(y); i++ {
		var m, n int
		if i < len(x) {
			m, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			n, _ = strconv.Atoi(y[i])
		}
		if m != n {
			return m > n
		}
	}
	return false
}

// remover guarda o código e a lista de computadores (sem as senhas), para tudo
// voltar igual se for instalado de novo; "rifty remover tudo" apaga também.
func remover(tudo bool) error {
	parar()
	err := desligarInicio()
	removerApp() // tira o ícone do menu/dock e o atalho
	if e := apagarPrograma(); err == nil {
		err = e
	}
	for _, n := range []string{"config.json", "computadores.json.ruim", "acessos.json", "painel", "rifty.log", "rifty.log.antigo", "tranca"} {
		os.Remove(arquivo(n))
	}
	if tudo {
		os.Remove(arquivo("codigo"))
		os.Remove(arquivo("computadores.json"))
	} else if e := esquecerSenhas(); e != nil && err == nil {
		err = e
	}
	limparColar(-1)
	os.Remove(pastaColar())
	os.Remove(pasta()) // só sai se ficou vazia
	if err == nil {
		if tudo {
			dizer("O Rifty foi removido deste computador, com o código, a senha e a lista de computadores.")
		} else {
			dizer("O Rifty foi removido, com as senhas. O código e a lista de computadores ficam guardados para se você instalar de novo.")
		}
	}
	return err
}

// trocarCodigoCmd é a saída para um código vazado. Fica só no terminal, para
// ninguém trocar sem querer.
func trocarCodigoCmd(args []string) error {
	if len(args) == 0 || args[0] != "sim" {
		dizer("Isto troca o código deste computador, e quem tem o atual perde o acesso.\n  Use só se o código vazou. Para trocar mesmo: rifty trocar-codigo sim")
		return nil
	}
	u, v := painelVivo()
	if v == nil {
		return errors.New("o Rifty está parado; digite rifty antes")
	}
	r, err := local.Post(u+"trocar", "text/plain", nil)
	if err != nil {
		return err
	}
	r.Body.Close()
	if _, v = painelVivo(); v == nil {
		return errors.New("o Rifty não respondeu")
	}
	apresentar(v)
	return nil
}

func parar() bool {
	u, v := painelVivo()
	if v == nil {
		return false
	}
	if r, err := local.Post(u+"sair", "text/plain", nil); err == nil {
		r.Body.Close()
	}
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(arquivo("painel")); err != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	return true
}

func simNao(b bool) string {
	if b {
		return "ligado"
	}
	return "desligado"
}

func status() {
	_, v := painelVivo()
	if v == nil {
		dizer("O Rifty está parado. Digite %s para ligar.", "rifty")
		return
	}
	apresentar(v)
}

// dizer escreve no terminal; apresentar usa as cores do app.
func dizer(f string, v ...interface{}) { fmt.Printf("\n  "+f+"\n\n", v...) }

func apresentar(v *vida) {
	cor := func(c, t string) string { return t }
	if terminalComCor() {
		cor = func(c, t string) string { return "\x1b[" + c + "m" + t + "\x1b[0m" }
	}
	const gelo, nevoa, azul = "1;38;2;230;235;238", "38;2;169;180;188", "1;38;2;156;195;217"
	l := func(r, t string) { fmt.Printf("  %s%s%s\n", cor(nevoa, r), strings.Repeat(" ", 26-len([]rune(r))), t) }
	fmt.Printf("\n  %s %s\n\n", cor(gelo, "Rifty"), cor(nevoa, v.Versao))
	l("Código deste computador", cor(azul, v.Codigo))
	l("Ligar com o computador", simNao(v.Sempre))
	l("Acesso com senha", simNao(v.Senha))
	fmt.Printf("\n  %s\n\n", cor(nevoa, "Pode fechar este terminal: o Rifty continua rodando."))
}

func ajuda() {
	fmt.Print(`
  rifty             abre o painel no navegador (e liga o Rifty, se estiver parado)
  rifty instalar    instala ou atualiza, e passa a ligar com o computador
  rifty atualizar   procura uma versão nova no GitHub e instala, se houver
  rifty status      mostra o código e o que está ligado
  rifty parar       para o Rifty até o próximo login ou até digitar rifty
  rifty remover     desinstala e apaga as senhas (código e lista ficam guardados)

  Se o código vazar: rifty trocar-codigo

`)
}
