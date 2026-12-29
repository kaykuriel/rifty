package main

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// Ícone perto do relógio: mostra que o Rifty está ligado e avisa de acessos.

var (
	shell32 = syscall.NewLazyDLL("shell32.dll")

	pNotifica  = shell32.NewProc("Shell_NotifyIconW")
	pClasse    = user32.NewProc("RegisterClassExW")
	pCriaJan   = user32.NewProc("CreateWindowExW")
	pDefProc   = user32.NewProc("DefWindowProcW")
	pGetMsg    = user32.NewProc("GetMessageW")
	pDespacha  = user32.NewProc("DispatchMessageW")
	pIcone     = user32.NewProc("LoadIconW")
	pRegMsg    = user32.NewProc("RegisterWindowMessageW")
	pMenu      = user32.NewProc("CreatePopupMenu")
	pItem      = user32.NewProc("AppendMenuW")
	pMostraMn  = user32.NewProc("TrackPopupMenu")
	pApagaMn   = user32.NewProc("DestroyMenu")
	pCursor    = user32.NewProc("GetCursorPos")
	pFrente    = user32.NewProc("SetForegroundWindow")
	pModulo    = kernel32.NewProc("GetModuleHandleW")
	nid        notifica
	nidMu      sync.Mutex
	bandApp    *app
	bandSair   func()
	bandUso    string // quem está acessando este computador
	bandIcones [2]uintptr
	recriaIcon uintptr
)

type notifica struct {
	tam       uint32
	jan       uintptr
	id, flags uint32
	msg       uint32
	icone     uintptr
	dica      [128]uint16
	est, masc uint32
	texto     [256]uint16
	versao    uint32
	titulo    [64]uint16
	infoFlags uint32
	guid      [4]uint32
	balao     uintptr
}

type classe struct {
	tam, estilo       uint32
	proc              uintptr
	ext1, ext2        int32
	inst, icone, curs uintptr
	fundo             uintptr
	menu, nome        *uint16
	iconePeq          uintptr
}

func notificar(op uintptr) { pNotifica.Call(op, uintptr(unsafe.Pointer(&nid))) }

func copiar16(d []uint16, s string) {
	u, _ := syscall.UTF16FromString(s)
	if len(u) > len(d) {
		u = append(u[:len(d)-1:len(d)-1], 0)
	}
	copy(d, u)
}

func procJanela(h, m, w, l uintptr) uintptr {
	switch {
	case m == 0x8001 && l == 0x0202: // clique
		go bandApp.abrirPainel()
	case m == 0x8001 && l == 0x0205: // botão direito
		menuBandeja(h)
	case m == recriaIcon && m != 0: // o Explorer reiniciou
		nidMu.Lock()
		notificar(0)
		nidMu.Unlock()
	default:
		r, _, _ := pDefProc.Call(h, m, w, l)
		return r
	}
	return 0
}

func menuBandeja(h uintptr) {
	nidMu.Lock()
	uso := bandUso
	nidMu.Unlock()
	mn, _, _ := pMenu.Call()
	item := func(id uintptr, t string) { pItem.Call(mn, 0, id, uintptr(unsafe.Pointer(w16(t)))) }
	item(1, "Abrir o painel")
	if uso != "" {
		pItem.Call(mn, 0x800, 0, 0)
		item(3, "Encerrar o acesso de "+uso)
	}
	pItem.Call(mn, 0x800, 0, 0)
	item(2, "Fechar o Rifty")
	var p [2]int32
	pCursor.Call(uintptr(unsafe.Pointer(&p)))
	pFrente.Call(h)
	r, _, _ := pMostraMn.Call(mn, 0x0100|0x0002, uintptr(p[0]), uintptr(p[1]), 0, h, 0)
	pPosta.Call(h, 0, 0, 0) // sem isto, o menu pode ficar preso na tela
	pApagaMn.Call(mn)
	switch r {
	case 1:
		go bandApp.abrirPainel()
	case 2:
		go func() { tirarIcone(); bandSair() }()
	case 3:
		go bandApp.agirIlha("encerrar")
	}
}

func bandeja(a *app, sair func()) {
	runtime.LockOSThread()
	bandApp, bandSair = a, sair
	inst, _, _ := pModulo.Call(0)
	nome := w16("RiftyBandeja")
	c := classe{proc: syscall.NewCallback(procJanela), inst: inst, nome: nome}
	c.tam = uint32(unsafe.Sizeof(c))
	pClasse.Call(uintptr(unsafe.Pointer(&c)))
	j, _, _ := pCriaJan.Call(0, uintptr(unsafe.Pointer(nome)), uintptr(unsafe.Pointer(w16("Rifty"))), 0, 0, 0, 0, 0, 0, 0, inst, 0)
	if j == 0 {
		return
	}
	recriaIcon, _, _ = pRegMsg.Call(uintptr(unsafe.Pointer(w16("TaskbarCreated"))))
	nidMu.Lock()
	for i := range bandIcones {
		bandIcones[i], _, _ = pIcone.Call(inst, uintptr(i+1))
	}
	nid.tam, nid.jan, nid.id, nid.msg = uint32(unsafe.Sizeof(nid)), j, 1, 0x8001
	nid.flags = 1 | 2 | 4
	vestirIcone()
	notificar(0)
	nidMu.Unlock()
	var m [8]uintptr
	for {
		r, _, _ := pGetMsg.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pDespacha.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// vestirIcone escolhe o desenho e a dica. Quem chama segura nidMu.
func vestirIcone() {
	nid.icone = bandIcones[0]
	dica := "Rifty ligado"
	if bandUso != "" {
		nid.icone, dica = bandIcones[1], bandUso+" está acessando este computador"
	}
	nid.dica = [128]uint16{}
	copiar16(nid.dica[:], dica)
}

// bandejaUso marca o ícone enquanto alguém está conectado. No acesso com senha não
// há janela de aviso, e este é o sinal de que o computador está em uso.
func bandejaUso(quem string) {
	nidMu.Lock()
	defer nidMu.Unlock()
	if bandUso == quem {
		return
	}
	bandUso = quem
	if nid.jan != 0 {
		vestirIcone()
		notificar(1)
	}
}

func tirarIcone() { nidMu.Lock(); notificar(2); nidMu.Unlock() }

func avisar(titulo, texto string, importante bool) {
	nidMu.Lock()
	defer nidMu.Unlock()
	if nid.jan == 0 {
		return
	}
	copiar16(nid.titulo[:], titulo)
	copiar16(nid.texto[:], texto)
	nid.infoFlags = 1
	if importante {
		nid.infoFlags = 2
	}
	nid.flags = 1 | 2 | 4 | 0x10
	notificar(1)
	nid.flags = 1 | 2 | 4
}
