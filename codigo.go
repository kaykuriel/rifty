package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// O código (XXXX-XXXX-XXXX, 60 bits aleatórios) é o endereço E a chave.
// Ele nunca trafega: dele derivamos o tópico onde os dois lados se acham
// e as chaves que cifram tudo o que passa.

const alfabeto = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // 32 símbolos, sem I O 0 1

func novoCodigo() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = alfabeto[b[i]&31]
	}
	return formatarCodigo(string(b))
}

func formatarCodigo(c string) string { return c[:4] + "-" + c[4:8] + "-" + c[8:] }

func normalizarCodigo(s string) (string, error) {
	var out []byte
	for _, r := range strings.ToUpper(s) {
		if r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		if r > 127 || strings.IndexByte(alfabeto, byte(r)) < 0 {
			return "", errors.New("esse código tem um caractere inválido (não existem 0, 1, I nem O)")
		}
		out = append(out, byte(r))
	}
	if len(out) != 12 {
		return "", errors.New("o código tem 12 caracteres, no formato XXXX-XXXX-XXXX")
	}
	return formatarCodigo(string(out)), nil
}

type chaves struct {
	topico string // público, não revela o código
	raiz   []byte
	aead   cipher.AEAD
}

func derivar(raiz []byte, rotulo string, extra ...[]byte) []byte {
	m := hmac.New(sha256.New, raiz)
	m.Write([]byte(rotulo))
	for _, e := range extra {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(e)))
		m.Write(n[:])
		m.Write(e)
	}
	return m.Sum(nil)
}

func novoAEAD(k []byte) cipher.AEAD {
	b, err := aes.NewCipher(k)
	if err != nil {
		panic(err)
	}
	g, err := cipher.NewGCM(b)
	if err != nil {
		panic(err)
	}
	return g
}

func chavesDoCodigo(codigo string) *chaves {
	raiz := argon2.IDKey([]byte(codigo), []byte("rifty/v1"), 2, 64*1024, 2, 32)
	return &chaves{
		topico: "rifty/v1/" + hex.EncodeToString(derivar(raiz, "topico"))[:40],
		raiz:   raiz,
		aead:   novoAEAD(derivar(raiz, "sinal")),
	}
}

func (k *chaves) selar(b []byte) []byte {
	n := make([]byte, 12)
	if _, err := rand.Read(n); err != nil {
		panic(err)
	}
	return k.aead.Seal(n, n, b, nil)
}

func (k *chaves) abrir(b []byte) ([]byte, error) {
	if len(b) < 12 {
		return nil, errors.New("curto")
	}
	return k.aead.Open(nil, b[:12], b[12:], nil)
}

// fluxo cifra uma direção de um canal ordenado; o contador impede
// repetição, troca de ordem e descarte de mensagens.
type fluxo struct {
	mu   sync.Mutex
	aead cipher.AEAD
	n    uint64
}

func (f *fluxo) nonce() []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint64(b[4:], f.n)
	f.n++
	return b
}

func (f *fluxo) abrir(b []byte) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.aead.Open(nil, f.nonce(), b, nil)
}

// selarEnviar mantém cifrar+enviar atômico, para a ordem bater com o contador.
func (f *fluxo) selarEnviar(b []byte, enviar func([]byte) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return enviar(f.aead.Seal(nil, f.nonce(), b, nil))
}

func aleatorio(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}
