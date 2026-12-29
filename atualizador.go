package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Repositório oficial de onde o Rifty se atualiza.
const repoGitHub = "kaykuriel/rifty"

// Cliente separado do painel: downloads podem demorar, e aqui vale usar o proxy do sistema.
var clienteGitHub = &http.Client{Timeout: 5 * time.Minute}

// pacotePlataforma devolve o nome do pacote desta plataforma, como publicado na Release.
func pacotePlataforma(v string) (nome, ext string) {
	if runtime.GOOS == "windows" {
		return "Rifty-" + v + "-Windows-x64.zip", ".zip"
	}
	return "Rifty-" + v + "-Linux-x86_64.tar.gz", ".tar.gz"
}

type lancamentoGitHub struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// checarAtualizacao vê a Release mais nova no GitHub. Devolve a versão nova e as URLs do
// pacote desta plataforma e do SHA256SUMS.txt. nova == "" quando já está na mais recente.
func checarAtualizacao() (nova, urlPacote, urlSums string, err error) {
	req, _ := http.NewRequest("GET", "https://api.github.com/repos/"+repoGitHub+"/releases/latest", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "rifty-atualizador")
	resp, err := clienteGitHub.Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", "", fmt.Errorf("GitHub respondeu %d", resp.StatusCode)
	}
	var l lancamentoGitHub
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&l); err != nil {
		return "", "", "", err
	}
	nova = strings.TrimPrefix(l.Tag, "v")
	if nova == "" || !maisNova(nova, versao) {
		return "", "", "", nil // já está na mais nova
	}
	alvo, _ := pacotePlataforma(nova)
	for _, a := range l.Assets {
		switch a.Name {
		case alvo:
			urlPacote = a.URL
		case "SHA256SUMS.txt":
			urlSums = a.URL
		}
	}
	if urlPacote == "" {
		return "", "", "", fmt.Errorf("a release %s não tem o pacote %s", nova, alvo)
	}
	return nova, urlPacote, urlSums, nil
}

// baixarURL baixa uma URL para um arquivo no disco.
func baixarURL(url, destino string) error {
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "rifty-atualizador")
	resp, err := clienteGitHub.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download devolveu %d", resp.StatusCode)
	}
	f, err := os.Create(destino)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(resp.Body, 200<<20)) // teto de 200 MB
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func sha256Arquivo(caminho string) (string, error) {
	f, err := os.Open(caminho)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// hashDoSums acha, no conteúdo do SHA256SUMS.txt, o hash da linha de um arquivo.
func hashDoSums(sums, nomeArquivo string) string {
	sc := bufio.NewScanner(strings.NewReader(sums))
	for sc.Scan() {
		campos := strings.Fields(sc.Text())
		if len(campos) >= 2 && filepath.Base(campos[len(campos)-1]) == nomeArquivo {
			return strings.ToLower(campos[0])
		}
	}
	return ""
}

// extrairBinario tira o binário (Rifty/rifty ou Rifty/rifty.exe) do pacote para "saida".
func extrairBinario(pacote, ext, saida string) error {
	alvo := "Rifty/rifty"
	if runtime.GOOS == "windows" {
		alvo = "Rifty/rifty.exe"
	}
	gravar := func(r io.Reader) error {
		out, err := os.OpenFile(saida, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, io.LimitReader(r, 200<<20))
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		return err
	}
	f, err := os.Open(pacote)
	if err != nil {
		return err
	}
	defer f.Close()

	if ext == ".zip" {
		info, err := f.Stat()
		if err != nil {
			return err
		}
		z, err := zip.NewReader(f, info.Size())
		if err != nil {
			return err
		}
		for _, it := range z.File {
			if it.Name == alvo {
				rc, err := it.Open()
				if err != nil {
					return err
				}
				defer rc.Close()
				return gravar(rc)
			}
		}
		return errors.New("binário não encontrado no .zip")
	}

	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if strings.TrimPrefix(h.Name, "./") == alvo {
			return gravar(tr)
		}
	}
	return errors.New("binário não encontrado no .tar.gz")
}

// atualizar faz o ciclo todo: checa, baixa, confere o SHA256, extrai e manda o binário
// novo se instalar por cima (mesma rotina do instalar manual). Devolve a versão nova
// instalada, ou "" se já estava atualizado. forcado exige o SHA256SUMS para conferir.
func atualizar(forcado bool) (string, error) {
	nova, urlPacote, urlSums, err := checarAtualizacao()
	if err != nil || nova == "" {
		return "", err
	}
	if urlSums == "" {
		return "", errors.New("a release não publicou SHA256SUMS.txt; não vou instalar sem conferir")
	}

	tmp, err := os.MkdirTemp("", "rifty-att-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)

	nomePac, ext := pacotePlataforma(nova)
	pacote := filepath.Join(tmp, nomePac)
	if err := baixarURL(urlPacote, pacote); err != nil {
		return "", err
	}

	// confere o hash contra o SHA256SUMS.txt da própria release (integridade do download)
	sums := filepath.Join(tmp, "SHA256SUMS.txt")
	if err := baixarURL(urlSums, sums); err != nil {
		return "", fmt.Errorf("não consegui baixar o SHA256SUMS.txt: %v", err)
	}
	b, _ := os.ReadFile(sums)
	esperado := hashDoSums(string(b), nomePac)
	obtido, err := sha256Arquivo(pacote)
	if err != nil {
		return "", err
	}
	if esperado == "" || obtido != esperado {
		return "", fmt.Errorf("o hash de %s não confere (esperado %q, obtido %q)", nomePac, esperado, obtido)
	}

	// extrai o binário para fora do tmp (que será apagado) e manda ele se instalar
	final := filepath.Join(os.TempDir(), "rifty-novo-"+nova)
	if runtime.GOOS == "windows" {
		final += ".exe"
	}
	if err := extrairBinario(pacote, ext, final); err != nil {
		return "", err
	}
	if err := lancarInstalador(final); err != nil {
		return "", err
	}
	return nova, nil
}

// sessaoAtiva diz se tem alguém acessando este PC ou este PC acessando alguém agora.
func (a *app) sessaoAtiva() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.entrada != nil || a.saida != nil
}

// cuidarAtualizacao checa logo ao subir e depois a cada 6h. Nunca atualiza no meio de
// um acesso: espera ficar livre. Quando instala, o binário novo assume e para este.
func (a *app) cuidarAtualizacao(ctx context.Context) {
	primeira := time.NewTimer(30 * time.Second) // deixa o serviço assentar antes
	defer primeira.Stop()
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-primeira.C:
		case <-t.C:
		}
		if a.sessaoAtiva() {
			continue // não interrompe quem está no meio de um acesso; tenta no próximo ciclo
		}
		nova, err := atualizar(false)
		if err != nil {
			registrar("atualizador: %v", err)
			continue
		}
		if nova != "" {
			registrar("atualizador: instalando a versão %s (vinda do GitHub)", nova)
			avisar("Rifty atualizando", "Baixei a versão "+nova+" e estou instalando…", false)
			return // o instalador novo assume daqui; este processo será parado
		}
	}
}
