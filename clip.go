package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// conteudo é o que está na área de transferência.
type conteudo struct {
	tipo   string // texto, imagem (PNG), arquivos
	dados  []byte
	lista  []string
	oculto bool // gerenciadores de senha pedem para não espalhar
}

func (c conteudo) marca() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", c.tipo)
	h.Write(c.dados)
	for _, p := range c.lista {
		fmt.Fprintf(h, "%s\n", p)
		if i, err := os.Stat(p); err == nil {
			fmt.Fprintf(h, "%d %d\n", i.Size(), i.ModTime().UnixNano())
		}
	}
	return string(h.Sum(nil))
}

// areaTransf é implementada por sistema (Wayland, X11, Windows).
type areaTransf interface {
	Ler() (conteudo, error)
	Escrever(conteudo) error
	Mudou() <-chan struct{} // avisa que algo novo foi copiado
	Viva() bool
}

var (
	clipMu    sync.Mutex
	clipAtual areaTransf
)

var errVazia = errors.New("não há nada copiado")

// clip devolve a área de transferência deste PC. Fica aberta enquanto o Rifty
// roda, porque no Linux quem copia precisa continuar vivo para entregar.
func clip() (areaTransf, error) {
	clipMu.Lock()
	defer clipMu.Unlock()
	if clipAtual != nil && clipAtual.Viva() {
		return clipAtual, nil
	}
	c, err := novaAreaTransf()
	if err != nil {
		return nil, err
	}
	clipAtual = c
	return c, nil
}

func lerClip() (conteudo, error) {
	c, err := clip()
	if err != nil {
		return conteudo{}, err
	}
	type r struct {
		c conteudo
		e error
	}
	ch := make(chan r, 1)
	go func() { x, e := c.Ler(); ch <- r{x, e} }()
	select {
	case x := <-ch:
		return x.c, x.e
	case <-time.After(3 * time.Second):
		return conteudo{}, errors.New("o programa de onde você copiou não respondeu")
	}
}

func escreverClip(t conteudo) error {
	c, err := clip()
	if err != nil {
		return err
	}
	return c.Escrever(t)
}

// ---------- listas de arquivos no formato text/uri-list ----------

func paraURIs(l []string) string {
	var b strings.Builder
	for _, p := range l {
		p = filepath.ToSlash(p)
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		b.WriteString((&url.URL{Scheme: "file", Path: p}).String() + "\r\n")
	}
	return b.String()
}

func deURIs(s string) []string {
	var r []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		u, err := url.Parse(l)
		if err != nil || u.Scheme != "file" || u.Path == "" {
			continue
		}
		p := u.Path
		if runtime.GOOS == "windows" {
			p = strings.TrimPrefix(p, "/")
		}
		if _, err := os.Stat(p); err == nil {
			r = append(r, filepath.Clean(p))
		}
	}
	return r
}
