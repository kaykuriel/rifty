package main

import "testing"

// TestBolhaVisitante cobre quando a bolinha flutuante do chat aparece na ilha.
func TestBolhaVisitante(t *testing.T) {
	a := &app{ilha: estadoIlha{mudou: make(chan struct{}, 1)}, hub: &hub{js: map[*janela]bool{}}}
	a.conversas = novasConversas(a)

	if a.vistaIlha().bolha {
		t.Fatal("sem sessão não devia ter bolinha")
	}
	a.saida = &visitante{}
	if a.vistaIlha().bolha {
		t.Fatal("sessão sem mensagens não devia ter bolinha")
	}
	a.conversas["saida"].l = append(a.conversas["saida"].l, mensagem{})
	v := a.vistaIlha()
	if !v.bolha {
		t.Fatal("sessão com mensagem e chat fechado devia ter bolinha")
	}
	if a.ilha.bolhaLado != "saida" {
		t.Fatalf("lado da bolinha errado: %q", a.ilha.bolhaLado)
	}
	// uma janela com o chat aberto some com a bolinha
	j := &janela{aberta: map[string]bool{"saida": true}}
	a.hub.js[j] = true
	if a.vistaIlha().bolha {
		t.Fatal("com o chat aberto não devia ter bolinha")
	}
	// fechou o chat: volta
	j.aberta["saida"] = false
	if !a.vistaIlha().bolha {
		t.Fatal("com o chat fechado a bolinha devia voltar")
	}
}

// TestCliqueBolha: clicar na bolinha manda o painel aberto abrir o chat.
func TestCliqueBolha(t *testing.T) {
	a := &app{ilha: estadoIlha{mudou: make(chan struct{}, 1), bolhaLado: "entrada"}, hub: &hub{js: map[*janela]bool{}}}
	j := &janela{fila: make(chan interface{}, 4)} // painel (conversa=false)
	a.hub.js[j] = true
	a.agirIlha("bolha")
	select {
	case m := <-j.fila:
		mp, ok := m.(map[string]string)
		if !ok || mp["t"] != "abrirchat" || mp["lado"] != "entrada" {
			t.Fatalf("mensagem errada ao clicar na bolinha: %v", m)
		}
	default:
		t.Fatal("clicar na bolinha devia mandar abrirchat ao painel")
	}
}
