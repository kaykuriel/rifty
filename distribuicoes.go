package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type edicaoRifty struct{ Sistema, Versao string }

var nomeDistribuicao = regexp.MustCompile(`(?i)^rifty(?:-([0-9]+\.[0-9]+(?:\.[0-9]+)?)(?:-(windows-x64|linux-x86_64))?)?(?: \([0-9]+\))?$`)

const maxArquivoDistribuido = 64 << 20

func hashDistribuido(r io.Reader, tamanho int64) string {
	if tamanho < 0 || tamanho > maxArquivoDistribuido {
		return ""
	}
	h := sha256.New()
	n, err := io.CopyN(h, r, tamanho)
	if err != nil || n != tamanho {
		return ""
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func edicaoAnterior(hash, sistema, atual string) bool {
	e, ok := distribuidos[hash]
	return ok && e.Sistema == sistema && maisNova(atual, e.Versao)
}

// O conteúdo precisa coincidir com uma distribuição anterior da plataforma.
// Guardar um segundo executável ou acrescentar um documento pessoal preserva o pacote.
type conteudoDistribuido struct {
	sistema, atual string
	binario        bool
}

func (c *conteudoDistribuido) conferir(nome string, tamanho int64, r io.Reader) bool {
	switch nome {
	case "Rifty/LEIA-ME.txt", "Rifty/LICENCAS.txt":
		return tamanho <= 1<<20 && documentosDistribuidos[hashDistribuido(r, tamanho)]
	case "Rifty/rifty.exe", "Rifty/rifty":
		if c.binario || (nome == "Rifty/rifty.exe") != (c.sistema == "windows") {
			return false
		}
		c.binario = edicaoAnterior(hashDistribuido(r, tamanho), c.sistema, c.atual)
		return c.binario
	}
	return false
}

func pacoteAntigo(f *os.File, tamanho int64, ext, sistema, atual string) bool {
	c := conteudoDistribuido{sistema: sistema, atual: atual}
	if ext == ".zip" {
		z, err := zip.NewReader(f, tamanho)
		if err != nil || len(z.File) > 5 {
			return false
		}
		for _, item := range z.File {
			if item.Name == "Rifty/" && item.FileInfo().IsDir() {
				continue
			}
			if !item.Mode().IsRegular() {
				return false
			}
			r, err := item.Open()
			if err != nil {
				return false
			}
			ok := c.conferir(item.Name, int64(item.UncompressedSize64), r)
			r.Close()
			if !ok {
				return false
			}
		}
	} else {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return false
		}
		defer gz.Close()
		t := tar.NewReader(gz)
		for i := 0; ; i++ {
			h, err := t.Next()
			if err == io.EOF {
				break
			}
			if err != nil || i >= 5 {
				return false
			}
			if h.Typeflag == tar.TypeDir && strings.TrimSuffix(h.Name, "/") == "Rifty" {
				continue
			}
			if h.Typeflag != tar.TypeReg || !c.conferir(h.Name, h.Size, t) {
				return false
			}
		}
	}
	return c.binario
}

// Usa Lstat e confere a identidade de novo depois de fechar o arquivo no Windows.
func apagarSeDistribuido(path string, confirmar func(*os.File, int64) bool) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxArquivoDistribuido {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	aberto, err := f.Stat()
	ok := err == nil && os.SameFile(info, aberto) && confirmar(f, info.Size())
	f.Close()
	if !ok {
		return false
	}
	agora, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, agora) || info.Size() != agora.Size() || !info.ModTime().Equal(agora.ModTime()) {
		return false
	}
	if err := os.Remove(path); err != nil {
		registrar("atualização: não consegui remover %s: %v", path, err)
		return false
	}
	return true
}

func limparPastaExtraida(dir, executando, instalado, sistema, atual string) bool {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	nome := "rifty"
	if sistema == "windows" {
		nome = "rifty.exe"
	}
	exe := filepath.Join(dir, nome)
	if mesmoLocal(exe, executando) || mesmoLocal(exe, instalado) {
		return false
	}
	if !apagarSeDistribuido(exe, func(f *os.File, n int64) bool { return edicaoAnterior(hashDistribuido(f, n), sistema, atual) }) {
		return false
	}
	// Uma pasta mista ainda precisa dos documentos para o binário da outra plataforma.
	outro := "rifty.exe"
	if sistema == "windows" {
		outro = "rifty"
	}
	if _, err := os.Lstat(filepath.Join(dir, outro)); !os.IsNotExist(err) {
		return false
	}
	for _, doc := range []string{"LICENCAS.txt", "LEIA-ME.txt"} {
		apagarSeDistribuido(filepath.Join(dir, doc), func(f *os.File, n int64) bool { return n <= 1<<20 && documentosDistribuidos[hashDistribuido(f, n)] })
	}
	return os.Remove(dir) == nil // só remove diretório vazio
}

func limparDistribuicoes(origem, executando, instalado, sistema, atual string) {
	if atual != versao || mesmoLocal(executando, instalado) {
		return
	}
	base := origem
	// Extrair Tudo pode produzir Downloads/Rifty-<versão>-Windows-x64/Rifty.
	for i := 0; i < 2 && nomeDistribuicao.MatchString(filepath.Base(base)); i++ {
		base = filepath.Dir(base)
	}
	itens, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, item := range itens {
		nome := item.Name()
		path := filepath.Join(base, nome)
		ext := ""
		if !item.IsDir() {
			switch {
			case strings.HasSuffix(strings.ToLower(nome), ".tar.gz"):
				ext = ".tar.gz"
			case strings.HasSuffix(strings.ToLower(nome), ".zip"):
				ext = ".zip"
			default:
				continue
			}
			nome = nome[:len(nome)-len(ext)]
		}
		m := nomeDistribuicao.FindStringSubmatch(nome)
		if m == nil || m[1] != "" && !maisNova(atual, m[1]) {
			continue
		}
		if m[2] != "" && !strings.HasPrefix(strings.ToLower(m[2]), sistema+"-") {
			continue
		}
		if item.IsDir() {
			// Somente a pasta da distribuição e sua subpasta convencional.
			removeuInterna := limparPastaExtraida(filepath.Join(path, "Rifty"), executando, instalado, sistema, atual)
			limparPastaExtraida(path, executando, instalado, sistema, atual)
			if removeuInterna && m[1] != "" {
				os.Remove(path)
			} // somente se vazia
		} else if m[1] != "" {
			apagarSeDistribuido(path, func(f *os.File, n int64) bool { return pacoteAntigo(f, n, ext, sistema, atual) })
		}
	}
}
