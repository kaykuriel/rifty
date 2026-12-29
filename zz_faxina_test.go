package main

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestAgendaPreservaRegistrosValidos(t *testing.T) {
	t.Setenv("RIFTY_DIR", t.TempDir())
	if err := gravar("computadores.json", []byte(`{"computadores":[null,{"id":"1","nome":"Recepção"}],"grupos":[null,{"id":"a"}]}`)); err != nil {
		t.Fatal(err)
	}
	agenda := novaAgenda(nil)
	if len(agenda.l) != 1 || agenda.l[0].Nome != "Recepção" || len(agenda.g) != 1 {
		t.Fatal("agenda incompleta")
	}
	agenda.lista()
}

func TestAgendaRepeteGravacao(t *testing.T) {
	dir := t.TempDir()
	ocupado := filepath.Join(dir, "bloqueio")
	if err := os.WriteFile(ocupado, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RIFTY_DIR", ocupado)
	agenda := new(agenda)
	if agenda.gravar() == nil || !agenda.sujo {
		t.Fatal("erro de gravação não ficou pendente")
	}
	t.Setenv("RIFTY_DIR", dir)
	if err := agenda.gravar(); err != nil || agenda.sujo {
		t.Fatalf("nova tentativa: %v", err)
	}
}

func TestGravacoesConcorrentes(t *testing.T) {
	t.Setenv("RIFTY_DIR", t.TempDir())
	var wg sync.WaitGroup
	for _, valor := range []string{"primeiro", "segundo", "terceiro", "quarto"} {
		wg.Add(1)
		go func(v string) {
			defer wg.Done()
			if err := gravar("teste", []byte(v)); err != nil {
				t.Error(err)
			}
		}(valor)
	}
	wg.Wait()
	b, err := os.ReadFile(arquivo("teste"))
	if err != nil {
		t.Fatal(err)
	}
	switch string(b) {
	case "primeiro", "segundo", "terceiro", "quarto":
	default:
		t.Fatal("arquivo incompleto")
	}
}
