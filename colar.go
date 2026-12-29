package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ---------- quem acessa: Ctrl+V leva o que foi copiado aqui ----------

func (v *visitante) prepararArq() {
	v.arq.aceitar = func(i inicio) error {
		v.tm.Lock()
		defer v.tm.Unlock()
		if i.Motivo != "copiado" || v.pediu == "" {
			return errors.New("ninguém pediu isso") // o outro lado não empurra nada
		}
		auto := v.pediu == "auto"
		v.pediu = ""
		if auto && i.Tipo == "arquivos" && i.Total > autoTrazer*2 {
			return errors.New("maior do que o combinado")
		}
		return nil
	}
	v.arq.receber = func(c *chegada) error {
		t := c.conteudo()
		if err := escreverClip(t); err != nil {
			return err
		}
		v.tm.Lock()
		v.sinc = t.marca()
		v.tm.Unlock()
		return nil
	}
	v.arq.mostrar = func(id uint32, dir string, i inicio, feito int64, estado, texto string) {
		mandar := v.a.hub.json
		if estado == "andando" && feito > 0 {
			mandar = v.a.hub.passageiro
		}
		mandar(map[string]interface{}{"t": "arq", "id": id, "dir": dir, "tipo": i.Tipo, "motivo": i.Motivo, "nome": i.Nome,
			"n": i.N, "feito": feito, "total": i.Total, "estado": estado, "texto": texto})
	}
}

// copiou: algo novo foi copiado no outro computador.
func (v *visitante) copiou(c comando) {
	v.tm.Lock()
	v.sinc = ""
	auto := c.C == "texto" || c.C == "imagem" || c.C == "arquivos" && c.Tam <= autoTrazer
	if auto {
		v.pediu = "auto"
	}
	v.tm.Unlock()
	if auto {
		v.enlace.comando(comando{T: "trazer"})
	} else if c.C == "arquivos" {
		v.a.hub.json(map[string]interface{}{"t": "oferta", "nome": limpar(c.Nome, 200), "n": c.N, "total": c.Tam})
	}
}

func (v *visitante) trazer() {
	v.tm.Lock()
	v.pediu = "sim"
	v.tm.Unlock()
	v.enlace.comando(comando{T: "trazer"})
}

func (v *visitante) mod(n string) bool { return v.mods[n+"Left"] || v.mods[n+"Right"] }

// entradaUsuario passa mouse e teclado adiante. No Ctrl+V, primeiro leva o
// conteúdo daqui; o que for digitado enquanto isso espera a vez.
func (v *visitante) entradaUsuario(c comando) {
	v.tm.Lock()
	if v.segura {
		if len(v.fila) < 2000 {
			v.fila = append(v.fila, c)
		}
		v.tm.Unlock()
		return
	}
	if c.T == "tecla" {
		for _, m := range []string{"Control", "Shift", "Alt", "Meta"} {
			if strings.HasPrefix(c.C, m) {
				v.mods[c.C] = c.V
			}
		}
	} else if c.T == "soltar" {
		v.mods = map[string]bool{}
	}
	if (c.T == "tecla" || c.T == "botao") && c.V {
		v.mexeu++
	}
	cola := c.T == "tecla" && c.V && !v.mod("Alt") && !v.mod("Meta") &&
		(c.C == "KeyV" && v.mod("Control") || c.C == "Insert" && v.mod("Shift") && !v.mod("Control"))
	menu := c.T == "botao" && c.V && c.B == 2 // botão direito: o "Colar" do menu precisa do texto lá
	if (cola || menu) && v.arq.aberto() {
		if cola && v.baixa == c.C { // tecla segurada: não cola de novo
			v.tm.Unlock()
			return
		}
		if cola {
			v.baixa = c.C
		}
		v.segura = true
		shift := v.mod("Shift")
		v.tm.Unlock()
		go v.colar(c, cola, shift)
		return
	}
	if c.T == "tecla" && !c.V && c.C == v.baixa {
		v.baixa = ""
	}
	v.tm.Unlock()
	v.enlace.comando(c)
}

// soltarFila manda o que esperava, na ordem em que foi digitado.
func (v *visitante) soltarFila() {
	v.tm.Lock()
	f := v.fila
	v.fila, v.segura = nil, false
	v.tm.Unlock()
	for _, c := range f {
		v.entradaUsuario(c)
	}
}

func (v *visitante) colar(c comando, cola, shift bool) {
	t, err := lerClip()
	marca := ""
	if err == nil {
		marca = t.marca()
	}
	v.tm.Lock()
	igual := marca != "" && marca == v.sinc
	v.tm.Unlock()
	if err != nil || igual || t.tipo == "arquivos" && !cola {
		v.enlace.comando(c)
		v.soltarFila()
		return
	}
	if t.tipo != "arquivos" {
		if err := v.arq.enviarConteudo(t, "colar"); err == nil {
			v.tm.Lock()
			v.sinc = marca
			v.tm.Unlock()
			v.enlace.comando(c)
			if cola {
				// o programa de lá busca o texto depois da tecla: um Enter
				// digitado logo em seguida não pode passar na frente
				time.Sleep(100 * time.Millisecond)
			}
		} else if !cola {
			v.enlace.comando(c)
		}
		v.soltarFila()
		return
	}
	// arquivos podem demorar: libera o teclado e cola no fim, se a pessoa não mudou de assunto
	v.soltarFila()
	v.tm.Lock()
	mexeu := v.mexeu
	v.tm.Unlock()
	if v.arq.enviarConteudo(t, "colar") != nil {
		return
	}
	v.tm.Lock()
	v.sinc = marca
	pode := v.mexeu == mexeu && !v.mod("Alt") && !v.mod("Meta")
	var extra []string
	if c.C == "KeyV" && !v.mod("Control") {
		extra = append(extra, "ControlLeft")
	}
	if shift && !v.mod("Shift") {
		extra = append(extra, "ShiftLeft")
	}
	v.tm.Unlock()
	if !pode {
		v.a.hub.json(map[string]interface{}{"t": "dica", "texto": "Os arquivos já estão no outro computador. Aperte Ctrl+V onde quiser colar."})
		return
	}
	for _, x := range extra {
		v.enlace.comando(comando{T: "tecla", C: x, V: true})
	}
	v.enlace.comando(c)
	v.enlace.comando(comando{T: "tecla", C: c.C})
	for i := len(extra) - 1; i >= 0; i-- {
		v.enlace.comando(comando{T: "tecla", C: extra[i]})
	}
}

// ---------- quem é acessado ----------

func (s *anfitriao) prepararArq() {
	s.arq.aceitar = func(i inicio) error {
		if !s.controle || i.Motivo != "colar" && i.Motivo != "enviar" || i.Motivo == "enviar" && i.Tipo != "arquivos" {
			return errors.New("não permitido")
		}
		return nil
	}
	s.arq.receber = func(c *chegada) error {
		if c.ini.Motivo == "enviar" {
			l, err := c.entregar(pastaDownloads())
			if err != nil {
				return err
			}
			registrar("%s enviou %s (%d itens, %d bytes) para %s", s.nome, c.ini.Nome, c.ini.N, c.feito, pastaDownloads())
			go avisar("Arquivos recebidos", fmt.Sprintf("%s enviou %s. Está em Downloads.", s.nome, nomeDe(l)), false)
			return nil
		}
		t := c.conteudo()
		s.clipMu.Lock()
		s.clipMarca = t.marca()
		s.clipMu.Unlock()
		if t.tipo == "arquivos" {
			registrar("%s colou %s (%d itens, %d bytes)", s.nome, c.ini.Nome, c.ini.N, c.feito)
		}
		return escreverClip(t)
	}
	s.arq.mostrar = func(uint32, string, inicio, int64, string, string) {}
}

// vigiarClip conta para quem acessa quando algo é copiado aqui. O conteúdo só
// vai se a cópia veio logo depois de um comando dele, e só quando ele pede.
func (s *anfitriao) vigiarClip() {
	ultima, quando := "", time.Time{}
	for {
		cb, err := clip()
		if err != nil {
			registrar("área de transferência: %v", err)
			return
		}
		for len(cb.Mudou()) > 0 {
			<-cb.Mudou()
		}
		for cb.Viva() {
			select {
			case <-s.fim:
				return
			case <-time.After(5 * time.Second):
				continue
			case <-cb.Mudou():
			}
			time.Sleep(120 * time.Millisecond)
			s.clipMu.Lock()
			recente := time.Since(s.ultimaEntrada) < 10*time.Second
			nossa := s.clipMarca
			s.clipMu.Unlock()
			c := comando{T: "copiou"}
			if recente {
				if t, err := lerClip(); err == nil && !t.oculto {
					m := t.marca()
					repetida := m == ultima && time.Since(quando) < 2*time.Second // o sistema avisa mais de uma vez
					ultima, quando = m, time.Now()
					if m == nossa || repetida {
						continue
					}
					c.C, c.N, c.Tam = t.tipo, 1, int64(len(t.dados))
					if t.tipo == "arquivos" {
						n, total, err := medir(t.lista)
						if err != nil {
							c.C = ""
						}
						c.N, c.Tam, c.Nome = uint32(n), total, nomeDe(t.lista)
					}
				}
			}
			s.enlace.comando(c)
		}
	}
}

func (s *anfitriao) entregarCopiado() {
	t, err := lerClip()
	if err != nil || t.oculto {
		s.enlace.comando(comando{T: "aviso", C: "Não há mais nada copiado no outro computador."})
		return
	}
	if err := s.arq.enviarConteudo(t, "copiado"); err == nil && t.tipo == "arquivos" {
		registrar("%s levou %s", s.nome, nomeDe(t.lista))
	}
}

// ---------- arrastar e soltar na janela ----------

// receberDoNavegador repassa direto ao outro PC, sem guardar aqui. Corpo:
// [tamanho u32][JSON do envio] e, por item, [tamanho u32][JSON do item][conteúdo].
func (a *app) receberDoNavegador(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		return
	}
	a.mu.Lock()
	v := a.saida
	ok := v != nil && v.fase == "ativo"
	a.mu.Unlock()
	if !ok || !v.arq.aberto() {
		http.Error(w, "sem conexão que aceite arquivos", http.StatusConflict)
		return
	}
	b := bufio.NewReaderSize(r.Body, 256<<10)
	ler := func(x interface{}) error {
		var n [4]byte
		if _, err := io.ReadFull(b, n[:]); err != nil {
			return err
		}
		t := binary.BigEndian.Uint32(n[:])
		if t > 16<<10 {
			return errors.New("cabeçalho grande demais")
		}
		j := make([]byte, t)
		if _, err := io.ReadFull(b, j); err != nil {
			return err
		}
		return json.Unmarshal(j, x)
	}
	var i inicio
	if err := ler(&i); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	i.Tipo, i.Motivo = "arquivos", "enviar"
	err := v.arq.enviar(i, func(s *saidaArq) error {
		for {
			var x item
			if err := ler(&x); err == io.EOF {
				return nil
			} else if err != nil {
				return err
			}
			if err := s.item(x.Caminho, x.Tam, x.Pasta); err != nil {
				return err
			}
			if err := s.copiar(b, x.Tam); err != nil {
				return err
			}
		}
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
	}
}
