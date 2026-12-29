package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	pAbreClip  = user32.NewProc("OpenClipboard")
	pFechaClip = user32.NewProc("CloseClipboard")
	pEsvazia   = user32.NewProc("EmptyClipboard")
	pPegaClip  = user32.NewProc("GetClipboardData")
	pPoeClip   = user32.NewProc("SetClipboardData")
	pTemClip   = user32.NewProc("IsClipboardFormatAvailable")
	pSeqClip   = user32.NewProc("GetClipboardSequenceNumber")
	pRegClip   = user32.NewProc("RegisterClipboardFormatW")
	pArrasta   = shell32.NewProc("DragQueryFileW")
	pAloca     = kernel32.NewProc("GlobalAlloc")
	pTranca    = kernel32.NewProc("GlobalLock")
	pSolta     = kernel32.NewProc("GlobalUnlock")
	pTamanho   = kernel32.NewProc("GlobalSize")
	pLibera    = kernel32.NewProc("GlobalFree")
	pPastaConh = shell32.NewProc("SHGetKnownFolderPath")
	pCoLibera  = syscall.NewLazyDLL("ole32.dll").NewProc("CoTaskMemFree")
)

const (
	cfDIB     = 8
	cfUnicode = 13
	cfArquivo = 15
)

type clipWin struct {
	muda      chan struct{}
	fmtPNG    uintptr
	fmtEfeito uintptr
	fmtOculto uintptr
}

func novaAreaTransf() (areaTransf, error) {
	r := func(n string) uintptr { x, _, _ := pRegClip.Call(uintptr(unsafe.Pointer(w16(n)))); return x }
	c := &clipWin{muda: make(chan struct{}, 1), fmtPNG: r("PNG"), fmtEfeito: r("Preferred DropEffect"),
		fmtOculto: r("ExcludeClipboardContentFromMonitorProcessing")}
	go func() {
		antes, _, _ := pSeqClip.Call()
		for {
			time.Sleep(250 * time.Millisecond)
			if n, _, _ := pSeqClip.Call(); n != antes {
				antes = n
				select {
				case c.muda <- struct{}{}:
				default:
				}
			}
		}
	}()
	return c, nil
}

func (c *clipWin) Viva() bool             { return true }
func (c *clipWin) Mudou() <-chan struct{} { return c.muda }

// comClip abre a área de transferência; outro programa pode estar usando por um instante.
func comClip(f func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	nidMu.Lock()
	j := nid.jan
	nidMu.Unlock()
	for i := 0; i < 40; i++ {
		if r, _, _ := pAbreClip.Call(j); r != 0 {
			defer pFechaClip.Call()
			return f()
		}
		time.Sleep(25 * time.Millisecond)
	}
	return errors.New("outro programa está segurando a área de transferência")
}

func temFmt(f uintptr) bool { r, _, _ := pTemClip.Call(f); return r != 0 }

func pegarFmt(f uintptr) []byte {
	h, _, _ := pPegaClip.Call(f)
	if h == 0 {
		return nil
	}
	n, _, _ := pTamanho.Call(h)
	p, _, _ := pTranca.Call(h)
	if p == 0 || n == 0 || n > maxImagem*4 {
		return nil
	}
	defer pSolta.Call(h)
	return append([]byte(nil), unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), int(n))...)
}

func porFmt(f uintptr, b []byte) error {
	h, _, _ := pAloca.Call(2, uintptr(max(len(b), 1)))
	if h == 0 {
		return errors.New("sem memória")
	}
	p, _, _ := pTranca.Call(h)
	copy(unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), max(len(b), 1)), b)
	pSolta.Call(h)
	if r, _, e := pPoeClip.Call(f, h); r == 0 {
		pLibera.Call(h)
		return e
	}
	return nil
}

func (c *clipWin) Ler() (r conteudo, err error) {
	var dib []byte
	err = comClip(func() error {
		switch {
		case temFmt(cfArquivo):
			h, _, _ := pPegaClip.Call(cfArquivo)
			n, _, _ := pArrasta.Call(h, 0xFFFFFFFF, 0, 0)
			for i := uintptr(0); i < n && i < maxItens; i++ {
				t, _, _ := pArrasta.Call(h, i, 0, 0)
				b := make([]uint16, t+1)
				pArrasta.Call(h, i, uintptr(unsafe.Pointer(&b[0])), t+1)
				r.lista = append(r.lista, syscall.UTF16ToString(b))
			}
			r.tipo = "arquivos"
		case temFmt(cfUnicode):
			b := pegarFmt(cfUnicode)
			if len(b) < 2 {
				return errVazia
			}
			t := syscall.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(&b[0])), len(b)/2))
			r.tipo, r.dados = "texto", bytes.ReplaceAll([]byte(t), []byte("\r\n"), []byte("\n"))
			r.oculto = temFmt(c.fmtOculto)
		case temFmt(c.fmtPNG):
			r.tipo, r.dados = "imagem", pegarFmt(c.fmtPNG)
		case temFmt(cfDIB):
			dib = pegarFmt(cfDIB)
		}
		return nil
	})
	if err == nil && dib != nil {
		r.dados, err = dibParaPNG(dib)
		r.tipo = "imagem"
	}
	if err == nil && (r.tipo == "" || len(r.dados) == 0 && len(r.lista) == 0) {
		err = errVazia
	}
	return
}

func (c *clipWin) Escrever(t conteudo) error {
	var dib []byte
	if t.tipo == "imagem" {
		var err error
		if dib, err = pngParaDIB(t.dados); err != nil {
			return err
		}
	}
	return comClip(func() error {
		pEsvazia.Call()
		switch t.tipo {
		case "texto":
			s := bytes.ReplaceAll(bytes.ReplaceAll(t.dados, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
			return porFmt(cfUnicode, bytes16(string(bytes.ReplaceAll(s, []byte{0}, nil))+"\x00"))
		case "imagem":
			porFmt(c.fmtPNG, t.dados)
			return porFmt(cfDIB, dib)
		case "arquivos":
			// DROPFILES: cabeçalho de 20 bytes, nomes em UTF-16 e zero duplo no fim
			b := make([]byte, 20)
			b[0], b[16] = 20, 1
			for _, p := range t.lista {
				b = append(b, bytes16(p+"\x00")...)
			}
			if err := porFmt(cfArquivo, append(b, 0, 0)); err != nil {
				return err
			}
			return porFmt(c.fmtEfeito, []byte{1, 0, 0, 0}) // copiar, não mover
		}
		return errVazia
	})
}

func bytes16(s string) []byte {
	var b []byte
	for _, r := range s {
		if r > 0xFFFF {
			r -= 0x10000
			b = binary.LittleEndian.AppendUint16(b, uint16(0xD800+r>>10))
			b = binary.LittleEndian.AppendUint16(b, uint16(0xDC00+r&0x3FF))
		} else {
			b = binary.LittleEndian.AppendUint16(b, uint16(r))
		}
	}
	return b
}

func dibParaPNG(b []byte) ([]byte, error) {
	ruim := errors.New("formato de imagem não suportado")
	if len(b) < 40 {
		return nil, ruim
	}
	u32 := func(o int) int { return int(int32(binary.LittleEndian.Uint32(b[o:]))) }
	cab, w, h, bpp, comp := u32(0), u32(4), u32(8), int(binary.LittleEndian.Uint16(b[14:])), u32(16)
	if w <= 0 || w > 20000 || h == 0 || h > 20000 || h < -20000 || bpp != 24 && bpp != 32 || comp != 0 && comp != 3 || cab < 40 {
		return nil, ruim
	}
	ini := cab
	if comp == 3 && cab == 40 {
		ini += 12
	}
	baixo := h > 0
	if !baixo {
		h = -h
	}
	st := (w*bpp/8 + 3) &^ 3
	if ini < 0 || len(b) < ini+st*h {
		return nil, ruim
	}
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := y
		if baixo {
			sy = h - 1 - y
		}
		l := b[ini+sy*st:]
		for x := 0; x < w; x++ {
			p := l[x*bpp/8:]
			m.SetNRGBA(x, y, color.NRGBA{p[2], p[1], p[0], 255})
		}
	}
	var o bytes.Buffer
	err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&o, m)
	return o.Bytes(), err
}

func pngParaDIB(b []byte) ([]byte, error) {
	cf, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if cf.Width > 20000 || cf.Height > 20000 || cf.Width*cf.Height > 100e6 {
		return nil, errors.New("imagem grande demais")
	}
	m, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	w, h := cf.Width, cf.Height
	st := (w*3 + 3) &^ 3
	o := make([]byte, 40+st*h)
	for i, v := range []uint32{40, uint32(w), uint32(h), 1 | 24<<16, 0, uint32(st * h)} {
		binary.LittleEndian.PutUint32(o[i*4:], v)
	}
	r := m.Bounds().Min
	for y := 0; y < h; y++ {
		l := o[40+(h-1-y)*st:]
		for x := 0; x < w; x++ {
			c := color.NRGBAModel.Convert(m.At(r.X+x, r.Y+y)).(color.NRGBA)
			// transparência vira fundo branco: o DIB não tem canal alfa
			f := func(v uint8) byte { return byte((int(v)*int(c.A) + 255*(255-int(c.A))) / 255) }
			l[x*3], l[x*3+1], l[x*3+2] = f(c.B), f(c.G), f(c.R)
		}
	}
	return o, nil
}

func pastaDownloads() string {
	g := [16]byte{0x90, 0xE2, 0x4D, 0x37, 0x3F, 0x12, 0x65, 0x45, 0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}
	var p *uint16
	if r, _, _ := pPastaConh.Call(uintptr(unsafe.Pointer(&g)), 0, 0, uintptr(unsafe.Pointer(&p))); r == 0 && p != nil {
		defer pCoLibera.Call(uintptr(unsafe.Pointer(p)))
		n := 0
		for *(*uint16)(unsafe.Add(unsafe.Pointer(p), n*2)) != 0 {
			n++
		}
		return syscall.UTF16ToString(unsafe.Slice(p, n))
	}
	return casaWin() + `\Downloads`
}
