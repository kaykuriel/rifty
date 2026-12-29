package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestLimpezaDepoisDaAtualizacao(t *testing.T) {
	for _, sistema := range []string{"windows", "linux"} {
		t.Run(sistema, func(t *testing.T) {
			d := t.TempDir()
			nome := "rifty"
			ext := ".tar.gz"
			tag := "Linux-x86_64"
			if sistema == "windows" {
				nome = "rifty.exe"
				ext = ".zip"
				tag = "Windows-x64"
			}
			bin := []byte("binário de teste para " + sistema)
			hash := hashDistribuido(bytes.NewReader(bin), int64(len(bin)))
			distribuidos[hash] = edicaoRifty{sistema, "1.0.8"}
			t.Cleanup(func() { delete(distribuidos, hash) })
			caminho := func(n string) string { return filepath.Join(d, filepath.FromSlash(n)) }
			salvar := func(n string, b []byte) {
				t.Helper()
				p := caminho(n)
				if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, b, 0600); err != nil {
					t.Fatal(err)
				}
			}
			pacote := func(extra bool) []byte {
				var b bytes.Buffer
				itens := map[string][]byte{"Rifty/" + nome: bin}
				if extra {
					itens["Rifty/agenda.txt"] = []byte("meus dados")
				}
				if sistema == "windows" {
					z := zip.NewWriter(&b)
					for k, v := range itens {
						w, e := z.Create(k)
						if e != nil {
							t.Fatal(e)
						}
						if _, e = w.Write(v); e != nil {
							t.Fatal(e)
						}
					}
					if e := z.Close(); e != nil {
						t.Fatal(e)
					}
				} else {
					g := gzip.NewWriter(&b)
					z := tar.NewWriter(g)
					for k, v := range itens {
						if e := z.WriteHeader(&tar.Header{Name: k, Mode: 0755, Size: int64(len(v))}); e != nil {
							t.Fatal(e)
						}
						if _, e := z.Write(v); e != nil {
							t.Fatal(e)
						}
					}
					if e := z.Close(); e != nil {
						t.Fatal(e)
					}
					if e := g.Close(); e != nil {
						t.Fatal(e)
					}
				}
				return b.Bytes()
			}
			antigo := "Rifty-1.0.8-" + tag + ext
			novo := "Rifty-" + versao + "-" + tag + ext
			pasta := "Rifty-1.0.8-" + tag + "/Rifty"
			atual := "Rifty-" + versao + "-" + tag + "/Rifty/" + nome
			salvar(antigo, pacote(false))
			salvar(novo, pacote(false))
			salvar(pasta+"/"+nome, bin)
			salvar(atual, []byte("nova"))
			salvar("instalado/"+nome, []byte("nova"))
			salvar("Rifty/"+nome, bin)
			salvar("Rifty/pessoal.txt", []byte("meus dados"))
			outro := "Rifty-1.0.8-Linux-x86_64.tar.gz"
			if sistema == "linux" {
				outro = "Rifty-1.0.8-Windows-x64.zip"
			}
			preservados := []string{novo, outro, "rifty-codigo-1.0.8.zip", "Rifty/pessoal.txt", "Rifty-1.0.6" + ext, "Rifty-1.0.7" + ext, "Rifty-9.0.0" + ext, atual, "instalado/" + nome}
			salvar(outro, pacote(false))
			salvar("rifty-codigo-1.0.8.zip", pacote(false))
			salvar("Rifty-1.0.6"+ext, pacote(true))
			salvar("Rifty-1.0.7"+ext, []byte("incompleto"))
			salvar("Rifty-9.0.0"+ext, pacote(false))
			limpar := func(v string) {
				limparDistribuicoes(filepath.Dir(caminho(atual)), caminho(atual), caminho("instalado/"+nome), sistema, v)
			}
			limpar("1.0.8")
			if _, err := os.Stat(caminho(antigo)); err != nil {
				t.Fatal("limpeza prematura", err)
			}
			limpar(versao)
			limpar(versao)
			for _, n := range preservados {
				if _, err := os.Stat(caminho(n)); err != nil {
					t.Fatal(n, err)
				}
			}
			for _, n := range []string{antigo, pasta, "Rifty/" + nome} {
				if _, err := os.Stat(caminho(n)); !os.IsNotExist(err) {
					t.Error(fmt.Sprintf("antigo ainda existe: %s", n))
				}
			}
		})
	}
}
