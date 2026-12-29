package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestTrocaWindowsPreservaAntigoEmUso(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rifty.exe")
	antigo := []byte("anterior")
	novo := []byte("atual")
	if err := os.WriteFile(p, antigo, 0600); err != nil {
		t.Fatal(err)
	}
	nome, _ := syscall.UTF16PtrFromString(p)
	h, err := syscall.CreateFile(nome, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = porEm(p, novo)
	syscall.CloseHandle(h)
	if err == nil {
		t.Fatal("esperava recusa de substituição com o arquivo em uso")
	}
	b, err := os.ReadFile(p)
	if err != nil || string(b) != string(antigo) {
		t.Fatal("versão anterior perdida", err)
	}
	if err := porEm(p, novo); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(p)
	if err != nil || string(b) != string(novo) {
		t.Fatal("nova versão não foi instalada", err)
	}
}
