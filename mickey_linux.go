package main

import "errors"

// No Linux, por enquanto, o computador pode ser o CLIENTE do modo Mickey (recebe
// os movimentos e injeta, reaproveitando a injeção que já funciona). O papel de
// SERVIDOR (captura global do mouse/teclado) ainda é só no Windows — a captura
// global no X11 vem na próxima etapa, feita com cuidado porque um grab mal feito
// trava o desktop. No Wayland não há como capturar globalmente sem o compositor.

var (
	errWaylandMk  = errors.New("no Linux o modo Mickey precisa de X11; o Wayland não deixa capturar o mouse e o teclado globalmente")
	errX11EmObras = errors.New("ser o computador com o mouse/teclado no modo Mickey ainda é só no Windows; no Linux (X11) vem na próxima etapa")
)

// telaPrimaria devolve o tamanho da tela primária, reaproveitando a captura de
// tela que já existe (serve para o lado cliente posicionar o cursor virtual).
func telaPrimaria() (int, int) {
	cap, err := novaCaptura()
	if err != nil {
		return 0, 0
	}
	defer cap.Fechar()
	ms := cap.Monitores()
	if len(ms) == 0 {
		return 0, 0
	}
	return ms[0].W, ms[0].H
}

func novaCapturaMickey(borda byte) (capturaMickey, error) {
	if noWayland() { // noWayland() == "está no Wayland"
		return nil, errWaylandMk
	}
	return nil, errX11EmObras
}
