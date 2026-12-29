package main

import (
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/url"
	"sync"
	"time"

	"golang.org/x/net/ipv4"
)

// Barramento é o "ponto de encontro": entrega recados cifrados por
//   1. multicast na rede local (não precisa de internet), e
//   2. brokers MQTT públicos (pela internet).
// Só os recados iniciais passam aqui; tela e teclado vão direto entre os PCs.

type assinatura struct {
	k *chaves
	f func([]byte)
}

type barramento struct {
	mu     sync.Mutex
	subs   map[string]*assinatura
	lan    *lan
	mqtt   []*mqtt
	vistos map[string]time.Time
}

func novoBarramento(ctx context.Context, brokers []string, usarLAN bool) *barramento {
	b := &barramento{subs: map[string]*assinatura{}, vistos: map[string]time.Time{}}
	if usarLAN {
		b.lan = novaLAN(b.receber)
		go b.cuidarLAN(ctx)
	}
	for _, u := range brokers {
		m := &mqtt{url: u, rec: b.receber, topicos: b.topicos, ja: make(chan struct{}, 1)}
		b.mqtt = append(b.mqtt, m)
		go m.rodar(ctx)
	}
	return b
}

// cuidarLAN acompanha placas que ligam, caem ou mudam depois do início
// (o app costuma começar antes do Wi-Fi conectar).
func (b *barramento) cuidarLAN(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
		if l := b.redeLocal(); l != nil {
			l.mu.Lock()
			l.interfaces()
			l.mu.Unlock()
		} else if l := novaLAN(b.receber); l != nil {
			b.mu.Lock()
			b.lan = l
			b.mu.Unlock()
		}
	}
}

// acordar refaz as conexões na hora. Depois de suspender o PC ou trocar de rede,
// as antigas parecem abertas, mas estão mortas.
func (b *barramento) acordar() {
	for _, m := range b.mqtt {
		m.mu.Lock()
		if m.c != nil {
			m.c.Close()
		}
		m.mu.Unlock()
		tocar(m.ja)
	}
}

func (b *barramento) redeLocal() *lan { b.mu.Lock(); defer b.mu.Unlock(); return b.lan }

func (b *barramento) topicos() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var t []string
	for k := range b.subs {
		t = append(t, k)
	}
	return t
}

func (b *barramento) assinar(topico string, k *chaves, f func([]byte)) (cancelar func()) {
	a := &assinatura{k, f}
	b.mu.Lock()
	b.subs[topico] = a
	b.mu.Unlock()
	for _, m := range b.mqtt {
		m.assinar(topico, true)
	}
	return func() {
		b.mu.Lock()
		if b.subs[topico] == a {
			delete(b.subs, topico)
		}
		b.mu.Unlock()
		for _, m := range b.mqtt {
			m.assinar(topico, false)
		}
	}
}

func (b *barramento) publicar(topico string, k *chaves, dados []byte) {
	var z bytes.Buffer
	w, _ := flate.NewWriter(&z, flate.BestCompression)
	w.Write(dados)
	w.Close()
	s := k.selar(z.Bytes())
	if l := b.redeLocal(); l != nil {
		l.enviar(topico, s)
	}
	for _, m := range b.mqtt {
		m.publicar(topico, s)
	}
}

func (b *barramento) receber(topico string, s []byte) {
	if len(s) < 28 || len(s) > 32*1024 {
		return
	}
	id := string(s[:12])
	b.mu.Lock()
	a := b.subs[topico]
	_, visto := b.vistos[id]
	b.mu.Unlock()
	if a == nil || visto {
		return
	}
	z, err := a.k.abrir(s)
	if err != nil {
		return
	}
	// só guarda recados autênticos, para ninguém encher a memória
	b.mu.Lock()
	if _, v := b.vistos[id]; v {
		b.mu.Unlock()
		return
	}
	agora := time.Now()
	b.vistos[id] = agora
	for i, t := range b.vistos {
		if agora.Sub(t) > 10*time.Minute {
			delete(b.vistos, i)
		}
	}
	b.mu.Unlock()
	d, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(z)), 256*1024))
	if err == nil {
		a.f(d)
	}
}

// internet informa quantos brokers estão no ar.
func (b *barramento) internet() (ok, total int) {
	for _, m := range b.mqtt {
		if m.conectado() {
			ok++
		}
	}
	return ok, len(b.mqtt)
}

// ---------- rede local ----------

var grupoLAN = &net.UDPAddr{IP: net.IPv4(239, 77, 83, 71), Port: 47821}

type lan struct {
	mu sync.Mutex
	pc *ipv4.PacketConn
}

func novaLAN(rec func(string, []byte)) *lan {
	c, err := net.ListenMulticastUDP("udp4", nil, grupoLAN)
	if err != nil {
		return nil
	}
	c.SetReadBuffer(1 << 20)
	l := &lan{pc: ipv4.NewPacketConn(c)}
	l.pc.SetMulticastLoopback(true)
	l.pc.SetMulticastTTL(1)
	l.interfaces()
	go func() {
		buf := make([]byte, 65536)
		for {
			n, _, err := c.ReadFromUDP(buf)
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				time.Sleep(50 * time.Millisecond)
				continue
			}
			// "RFT1" + 20 bytes de tópico + recado
			if n < 24+28 || string(buf[:4]) != "RFT1" {
				continue
			}
			rec("rifty/v1/"+hex.EncodeToString(buf[4:24]), append([]byte(nil), buf[24:n]...))
		}
	}()
	return l
}

func (l *lan) interfaces() []net.Interface {
	todas, _ := net.Interfaces()
	var r []net.Interface
	for _, i := range todas {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagMulticast == 0 && i.Flags&net.FlagLoopback == 0 {
			continue
		}
		i := i
		l.pc.JoinGroup(&i, grupoLAN) // repetir é inofensivo e recupera placas que voltaram
		r = append(r, i)
	}
	return r
}

func (l *lan) enviar(topico string, s []byte) {
	t, err := hex.DecodeString(topico[len("rifty/v1/"):])
	if err != nil || len(t) != 20 {
		return
	}
	p := append(append([]byte("RFT1"), t...), s...)
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, i := range l.interfaces() {
		i := i
		if l.pc.SetMulticastInterface(&i) == nil {
			l.pc.WriteTo(p, nil, grupoLAN)
		}
	}
}

// ---------- MQTT 3.1.1 mínimo (QoS 0) ----------

type mqtt struct {
	url     string
	rec     func(string, []byte)
	topicos func() []string

	ja chan struct{} // tentar de novo já

	mu sync.Mutex
	c  net.Conn
	id uint16
}

func (m *mqtt) conectado() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.c != nil }

func pacote(tipo byte, corpo []byte) []byte {
	b := []byte{tipo}
	n := len(corpo)
	for {
		d := byte(n & 127)
		n >>= 7
		if n > 0 {
			d |= 128
		}
		b = append(b, d)
		if n == 0 {
			break
		}
	}
	return append(b, corpo...)
}

func campo(s string) []byte {
	return append([]byte{byte(len(s) >> 8), byte(len(s))}, s...)
}

func (m *mqtt) escrever(p []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.c == nil {
		return
	}
	m.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := m.c.Write(p); err != nil {
		m.c.Close()
	}
}

func (m *mqtt) assinar(t string, sim bool) {
	m.mu.Lock()
	m.id++
	if m.id == 0 {
		m.id = 1
	}
	id := m.id
	m.mu.Unlock()
	corpo := append([]byte{byte(id >> 8), byte(id)}, campo(t)...)
	if sim {
		m.escrever(pacote(0x82, append(corpo, 0)))
	} else {
		m.escrever(pacote(0xA2, corpo))
	}
}

func (m *mqtt) publicar(t string, s []byte) { m.escrever(pacote(0x30, append(campo(t), s...))) }

func (m *mqtt) rodar(ctx context.Context) {
	espera := time.Second
	for ctx.Err() == nil {
		ini := time.Now()
		m.sessao(ctx)
		if time.Since(ini) > time.Minute {
			espera = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-m.ja:
			espera = time.Second
			continue
		case <-time.After(espera):
		}
		if espera < 30*time.Second {
			espera *= 2
		}
	}
}

func lerPacote(r *bufio.Reader) (byte, []byte, error) {
	t, err := r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	n, mult := 0, 1
	for i := 0; ; i++ {
		d, err := r.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		n += int(d&127) * mult
		mult *= 128
		if d&128 == 0 {
			break
		}
		if i == 3 {
			return 0, nil, errors.New("tamanho inválido")
		}
	}
	if n > 64*1024 {
		return 0, nil, errors.New("pacote grande demais")
	}
	b := make([]byte, n)
	_, err = io.ReadFull(r, b)
	return t, b, err
}

func (m *mqtt) sessao(ctx context.Context) error {
	u, err := url.Parse(m.url)
	if err != nil {
		return err
	}
	d := &net.Dialer{Timeout: 10 * time.Second}
	var c net.Conn
	if u.Scheme == "tcp" {
		c, err = d.DialContext(ctx, "tcp", u.Host)
	} else {
		c, err = tls.DialWithDialer(d, "tcp", u.Host, &tls.Config{ServerName: u.Hostname()})
	}
	if err != nil {
		return err
	}
	defer c.Close()
	flags := byte(2)
	corpo := append(campo("MQTT"), 4, 0, 0, 30)
	corpo = append(corpo, campo("rifty-"+hex.EncodeToString(aleatorio(8)))...)
	if u.User != nil {
		flags |= 0x80
		corpo = append(corpo, campo(u.User.Username())...)
		if s, ok := u.User.Password(); ok {
			flags |= 0x40
			corpo = append(corpo, campo(s)...)
		}
	}
	corpo[7] = flags
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Write(pacote(0x10, corpo)); err != nil {
		return err
	}
	r := bufio.NewReader(c)
	t, b, err := lerPacote(r)
	if err != nil {
		return err
	}
	if t>>4 != 2 || len(b) != 2 || b[1] != 0 {
		return errors.New("broker recusou")
	}
	c.SetDeadline(time.Time{})
	m.mu.Lock()
	m.c = c
	m.mu.Unlock()
	fim := make(chan struct{})
	defer func() {
		close(fim)
		m.mu.Lock()
		m.c = nil
		m.mu.Unlock()
	}()
	for _, t := range m.topicos() {
		m.assinar(t, true)
	}
	go func() {
		k := time.NewTicker(20 * time.Second)
		defer k.Stop()
		for {
			select {
			case <-fim:
				return
			case <-ctx.Done():
				c.Close()
				return
			case <-k.C:
				m.escrever([]byte{0xC0, 0})
			}
		}
	}()
	for {
		c.SetReadDeadline(time.Now().Add(50 * time.Second))
		t, b, err := lerPacote(r)
		if err != nil {
			return err
		}
		if t>>4 == 3 && len(b) > 2 {
			n := int(binary.BigEndian.Uint16(b))
			if t>>1&3 == 0 && len(b) >= 2+n {
				m.rec(string(b[2:2+n]), b[2+n:])
			}
		}
	}
}
