package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// abrirPainel abre o painel no navegador da pessoa.
func (a *app) abrirPainel() { a.abrirPagina("", false) }

// abrirConversa abre só o chat, numa janela pequena, na frente das outras. Quando ela
// conecta, a anterior se fecha (veja soEsta).
func (a *app) abrirConversa(lado string) {
	if lado != "saida" {
		lado = "entrada"
	}
	a.abrirPagina("conversa.html?lado="+lado, true)
}

func (a *app) abrirPagina(ir string, pequena bool) {
	a.mu.Lock()
	b := a.bilhete
	a.mu.Unlock()
	if b == nil {
		return
	}
	if err := abrirJanela(b(ir), pequena); err != nil {
		registrar("não deu para abrir o navegador: %v", err)
		erroVisivel("O Rifty está ligado, mas não conseguiu abrir o navegador. " + err.Error())
	}
}

// abrirJanela usa o mesmo caminho para o duplo clique e para o ícone da bandeja.
func abrirJanela(u string, pequena bool) error {
	// Abre como janela de aplicativo (sem abas nem barra de endereço) sempre que
	// dá. Assim o Rifty vira uma janela própria, com ícone na barra/dock, em vez
	// de mais uma aba perdida no navegador.
	if p := navegadorApp(); p != "" {
		args := []string{"--app=" + u, "--no-first-run", "--no-default-browser-check"}
		args = append(args, classeApp(pequena)...) // marca a janela como "Rifty" (ícone próprio)
		if pequena {
			args = append(args, "--window-size=420,640")
		} else {
			args = append(args, "--window-size=1180,780")
		}
		var antes map[uintptr]bool
		if pequena {
			antes = conversasAbertas()
		}
		c := exec.Command(p, args...)
		if c.Start() == nil {
			fim := make(chan error, 1)
			go func() { fim <- c.Wait() }()
			// Um navegador já aberto pode receber o endereço e devolver sucesso de imediato.
			// Se recusar a inicialização, ainda podemos pedir ao navegador padrão.
			select {
			case err := <-fim:
				if err != nil {
					return abrirNavegador(u)
				}
			case <-time.After(800 * time.Millisecond):
			}
			if pequena {
				arrumarConversa(antes)
			}
			return nil
		}
	}
	return abrirNavegador(u)
}

// deChromium diz se o navegador sabe abrir uma página como janela de aplicativo.
func deChromium(programa string) bool {
	n := strings.ToLower(strings.TrimSuffix(filepath.Base(strings.ReplaceAll(programa, `\`, "/")), ".exe"))
	for _, x := range []string{"chrome", "chromium", "msedge", "microsoft-edge", "brave", "vivaldi", "thorium"} {
		if strings.Contains(n, x) {
			return true
		}
	}
	return false
}

const tituloConversa = "Conversa - Rifty"
