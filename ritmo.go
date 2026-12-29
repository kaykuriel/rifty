package main

import (
	"sync"
	"time"
)

// ritmo decide quando capturar e com que qualidade. Ele mede quanto cada quadro
// demora para ser confirmado por quem está vendo: se a rede engasga, baixa a
// qualidade em vez de acumular atraso; se sobra, sobe de novo.
type ritmo struct {
	mu       sync.Mutex
	quali    string
	n, acked uint32
	saiu     map[uint32]time.Time
	menor    time.Duration // o melhor tempo de ida e volta visto há pouco
	qj       float64       // qualidade JPEG do modo automático
	janela   int           // quadros que podem estar no caminho

	toque, gesto time.Time // última tecla ou clique; último comando qualquer
	mudou        time.Time // última vez que a tela mudou

	ack    chan struct{}
	acorda chan struct{}
}

func novoRitmo() *ritmo {
	return &ritmo{quali: "auto", saiu: map[uint32]time.Time{}, qj: 65, janela: 2, mudou: time.Now(),
		ack: make(chan struct{}, 1), acorda: make(chan struct{}, 1)}
}

func tocar(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// proximo numera um quadro que vai sair.
func (r *ritmo) proximo() uint32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n++
	r.saiu[r.n] = time.Now()
	r.mudou = time.Now()
	return r.n
}

func (r *ritmo) confirmar(n uint32) {
	r.mu.Lock()
	if n > r.acked && n <= r.n { // confirmação velha ou repetida não volta a conta
		if t, ok := r.saiu[n]; ok {
			r.medir(time.Since(t))
		}
		for i := range r.saiu {
			if i <= n {
				delete(r.saiu, i)
			}
		}
		r.acked = n
	}
	r.mu.Unlock()
	tocar(r.ack)
}

func (r *ritmo) medir(d time.Duration) {
	if r.menor == 0 || d < r.menor {
		r.menor = d
	}
	switch {
	case d > r.menor*3/2+120*time.Millisecond:
		r.qj, r.janela = max(35, r.qj-6), 2
		r.menor += (d - r.menor) / 400 // a rota pode ter mudado: esquece aos poucos
	case d < r.menor*3/2+50*time.Millisecond:
		r.qj = min(75, r.qj+1)
		// rede distante, mas folgada: mais quadros no caminho mantêm a fluidez
		r.janela = min(6, 2+int(r.menor/(33*time.Millisecond)))
		r.menor += (d - r.menor) / 100
	default:
		r.menor += (d - r.menor) / 100
	}
}

// refazer esquece o que estava no caminho: quem vê reabriu a janela.
func (r *ritmo) refazer() {
	r.mu.Lock()
	r.acked, r.saiu = r.n, map[uint32]time.Time{}
	r.mu.Unlock()
	tocar(r.acorda)
}

func (r *ritmo) cheio() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return int(r.n-r.acked) >= r.janela
}

// destravar libera uma vaga quando a confirmação não veio a tempo, para o envio
// não congelar por causa de um ack perdido ou atrasado. Não mede tempo (não foi
// um ack de verdade); se a rede estiver mesmo ruim, medir() segura o ritmo nos
// próximos quadros.
func (r *ritmo) destravar() {
	r.mu.Lock()
	if r.n > r.acked {
		r.acked++
		delete(r.saiu, r.acked)
	}
	r.mu.Unlock()
}

func (r *ritmo) escolher(quali string) {
	r.mu.Lock()
	r.quali = quali
	r.mu.Unlock()
	tocar(r.acorda)
}

// mexeu: chegou mouse ou teclado. forte é tecla, clique ou roda, que quase
// sempre muda a tela na hora.
func (r *ritmo) mexeu(forte bool) {
	r.mu.Lock()
	r.gesto = time.Now()
	if forte {
		r.toque = r.gesto
	}
	r.mu.Unlock()
	tocar(r.acorda)
}

// ajuste devolve a qualidade, a do acabamento e o intervalo entre capturas.
func (r *ritmo) ajuste() (qj, final int, passo time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fps := 30
	qj, final = int(r.qj), 92
	if r.qj < 50 { // rede apertada: o acabamento também economiza
		final = 65
	}
	switch r.quali {
	case "fluido":
		qj, final, fps = min(qj, 45), min(final, 85), 60
	case "nitido":
		qj, final, fps = 88, 96, 15
	}
	passo = time.Second / time.Duration(fps)
	agora := time.Now()
	switch {
	case agora.Sub(r.toque) < 150*time.Millisecond:
		passo = 16 * time.Millisecond // o efeito de uma tecla precisa aparecer já
	case agora.Sub(r.mudou) < time.Second || agora.Sub(r.gesto) < time.Second:
	case agora.Sub(r.mudou) < 15*time.Second || agora.Sub(r.gesto) < 15*time.Second:
		passo = max(passo, 80*time.Millisecond)
	default:
		passo = 200 * time.Millisecond // ninguém mexe e nada muda: descansa
	}
	// mexendo o mouse: alguns quadros a mais deixam o cursor mais liso (não no modo nítido,
	// que a pessoa escolheu para priorizar a imagem)
	if r.quali != "nitido" && agora.Sub(r.gesto) < 350*time.Millisecond && passo > 20*time.Millisecond {
		passo = 20 * time.Millisecond
	}
	return
}

// esperar dorme até a hora da próxima captura, mas acorda antes se alguém mexer.
func (r *ritmo) esperar(ini time.Time, fim <-chan struct{}) bool {
	gasto := time.Since(ini)
	for {
		_, _, passo := r.ajuste()
		// a captura não passa de dois terços do tempo, para não pesar no PC
		falta := time.Until(ini.Add(max(passo, gasto*3/2)))
		if falta <= 0 {
			select {
			case <-fim:
				return false
			default:
				return true
			}
		}
		t := time.NewTimer(falta)
		select {
		case <-fim:
			t.Stop()
			return false
		case <-t.C:
			return true
		case <-r.acorda:
			t.Stop()
			r.mu.Lock()
			forte := time.Since(r.toque) < 5*time.Millisecond
			r.mu.Unlock()
			if forte { // dá um instante para o programa de lá desenhar
				time.Sleep(7 * time.Millisecond)
				return true
			}
		}
	}
}
