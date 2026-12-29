package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	pAttach    = kernel32.NewProc("AttachConsole")
	pSetStd    = kernel32.NewProc("SetStdHandle")
	pMutex     = kernel32.NewProc("CreateMutexW")
	pSessao    = kernel32.NewProc("ProcessIdToSessionId")
	pRegSet    = advapi32.NewProc("RegSetValueExW")
	pRegDel    = advapi32.NewProc("RegDeleteValueW")
	pRegCreate = advapi32.NewProc("RegCreateKeyExW")
	pShellExec = shell32.NewProc("ShellExecuteW")
	pTransmite = user32.NewProc("SendMessageTimeoutW")
	pCaixa     = user32.NewProc("MessageBoxW")
)

func w16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func destinoPadrao() string {
	d := os.Getenv("LOCALAPPDATA")
	if d == "" {
		d, _ = os.UserCacheDir()
	}
	return filepath.Join(d, "Programs", "Rifty", "rifty.exe")
}

// destino é onde o programa está instalado; sem instalação, a pasta padrão.
// O registro só tem valor quando a pasta padrão não aceitou o programa.
func destino() string {
	if v, _, err := regLer(regRifty, "Programa"); err == nil && v != "" {
		if _, err := os.Stat(v); err == nil {
			return v
		}
	}
	return destinoPadrao()
}

// lugares onde tentar instalar, em ordem. Há antivírus e regras de empresa que
// proíbem .exe dentro de AppData, então existe uma segunda pasta.
func lugares() []string {
	l := []string{destinoPadrao()}
	if h := casaWin(); h != "" {
		l = append(l, filepath.Join(h, "Rifty", "rifty.exe"))
	}
	if d := destino(); len(l) > 1 && strings.EqualFold(d, l[1]) {
		l[0], l[1] = l[1], l[0] // atualiza primeiro onde já está
	}
	return l
}

// fixarDestino anota onde o programa ficou e tira do PATH a pasta anterior.
func fixarDestino(d string) error {
	antes := destino()
	var err error
	if strings.EqualFold(d, destinoPadrao()) {
		err = regApagar(regRifty, "Programa")
	} else {
		err = regGravar(regRifty, "Programa", d, syscall.REG_SZ)
	}
	if err == nil && !strings.EqualFold(antes, d) {
		err = mudarPath(false, filepath.Dir(antes))
	}
	return err
}

// ficarAqui é a última saída: nenhuma pasta aceitou, então o programa fica onde
// a pessoa abriu. Dentro do zip não serve, porque o Windows apaga depois.
func ficarAqui(eu string) error {
	if t := strings.ToLower(os.TempDir()); eu == "" || strings.HasPrefix(strings.ToLower(eu), strings.TrimRight(t, `\`)) {
		return errors.New("extraia o zip para uma pasta antes de abrir o Rifty")
	}
	return fixarDestino(eu)
}

// preso diz se o erro é de arquivo em uso por outro programa. O antivírus faz
// isso com todo .exe recém-gravado: segura por alguns instantes para examinar.
func preso(err error) bool {
	const compartilhamento, trava = syscall.Errno(32), syscall.Errno(33)
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, compartilhamento) || errors.Is(err, trava)
}

// insistir repete f enquanto o arquivo estiver preso, até o prazo.
func insistir(prazo time.Duration, f func() error) error {
	fim := time.Now().Add(prazo)
	for espera := 20 * time.Millisecond; ; espera = min(espera*2, 400*time.Millisecond) {
		err := f()
		if err == nil || !preso(err) || time.Now().After(fim) {
			return err
		}
		time.Sleep(espera)
	}
}

func renomear(de, para string) error {
	return insistir(3*time.Second, func() error { return os.Rename(de, para) })
}

// Os dois arquivos estão na mesma pasta. Uma troca recusada deixa o antigo intacto.
func trocarArquivo(novo, d string) error {
	if err := os.Rename(novo, d); err != nil {
		return erroPreso(err)
	}
	return nil
}

// arquivoEmUso diz se a gravação falhou porque algo está segurando o arquivo
// (o Rifty antigo, quase sempre). Nesse caso vale parar o antigo e tentar de novo.
func arquivoEmUso(err error) bool { return preso(err) }

func erroPreso(err error) error {
	if preso(err) || errors.Is(err, syscall.Errno(225)) { // 225: apagado por ter "vírus"
		return fmt.Errorf("o Windows não deixou gravar o programa. Feche o Rifty que já está aberto (ou reinicie o computador) e tente de novo. Se continuar, consulte a mensagem do Windows e o Histórico de proteção. (%w)", err)
	}
	return err
}

// limparVelhos apaga sobras de atualizações. O que ainda está em uso fica para a próxima.
func limparVelhos() { limparSobras(destino(), "*.velho") }

// limparOutrosLugares some com cópias do Rifty em pastas de instalação que não a
// atual: depois de instalar, só a versão nova fica no computador.
func limparOutrosLugares() {
	d := destino()
	for _, l := range lugares() {
		if mesmoLocal(l, d) {
			continue
		}
		limparSobras(l, "*.velho", "*.novo")
		if apagarSeDistribuido(l, func(f *os.File, n int64) bool { return edicaoAnterior(hashDistribuido(f, n), "windows", versao) }) {
			os.Remove(filepath.Dir(l)) // somente se vazia
		}
	}
	limparVelhos()
}

func limparSobras(d string, tipos ...string) {
	for _, t := range tipos {
		l, _ := filepath.Glob(d + t)
		for _, v := range l {
			os.Remove(v)
		}
	}
}

// garantirParado encerra um Rifty antigo que não atendeu ao pedido de sair.
func garantirParado() {
	for i := 0; i < 30; i++ {
		if !outroRodando() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	s, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer syscall.CloseHandle(s)
	sessao := func(pid uint32) (n uint32) { pSessao.Call(uintptr(pid), uintptr(unsafe.Pointer(&n))); return }
	eu := uint32(os.Getpid())
	e := syscall.ProcessEntry32{Size: uint32(unsafe.Sizeof(syscall.ProcessEntry32{}))}
	for err = syscall.Process32First(s, &e); err == nil; err = syscall.Process32Next(s, &e) {
		n := strings.ToLower(syscall.UTF16ToString(e.ExeFile[:]))
		if e.ProcessID == eu || (n != "rifty.exe" && !strings.HasPrefix(n, "rifty (")) || sessao(e.ProcessID) != sessao(eu) {
			continue
		}
		if h, err := syscall.OpenProcess(syscall.PROCESS_TERMINATE, false, e.ProcessID); err == nil {
			registrar("encerrando o Rifty antigo, que não respondeu (processo %d)", e.ProcessID)
			syscall.TerminateProcess(h, 1)
			syscall.CloseHandle(h)
		}
	}
	os.Remove(arquivo("painel"))
	time.Sleep(500 * time.Millisecond)
}

func apagarPrograma() error {
	d := destino()
	limparVelhos()
	limparSobras(d, "*.novo")
	if err := os.Remove(d); err != nil && !errors.Is(err, os.ErrNotExist) {
		t := filepath.Join(os.TempDir(), "rifty-"+hex.EncodeToString(aleatorio(4))+".velho")
		if err := renomear(d, t); err != nil {
			return erroPreso(err)
		}
	}
	os.Remove(filepath.Dir(d)) // só sai se ficou vazia
	regApagar(regRifty, "Programa")
	return mudarPath(false, filepath.Dir(d))
}

// ---------- registro (só a conta do usuário, sem administrador) ----------

const (
	regRun = `Software\Microsoft\Windows\CurrentVersion\Run`
	regAmb = `Environment`

	regRifty = `Software\Rifty`
)

func regLer(chave, nome string) (string, uint32, error) {
	return regLerDe(syscall.HKEY_CURRENT_USER, chave, nome)
}

func regLerDe(raiz syscall.Handle, chave, nome string) (string, uint32, error) {
	var h syscall.Handle
	if e := syscall.RegOpenKeyEx(raiz, w16(chave), 0, syscall.KEY_READ, &h); e != nil {
		return "", 0, e
	}
	defer syscall.RegCloseKey(h)
	var tipo, n uint32
	if e := syscall.RegQueryValueEx(h, w16(nome), nil, &tipo, nil, &n); e != nil {
		return "", 0, e
	}
	if tipo != syscall.REG_SZ && tipo != syscall.REG_EXPAND_SZ {
		return "", tipo, errors.New("tipo inesperado no registro")
	}
	if n == 0 {
		return "", tipo, nil
	}
	b := make([]uint16, n/2+2)
	n = uint32(len(b) * 2)
	if e := syscall.RegQueryValueEx(h, w16(nome), nil, &tipo, (*byte)(unsafe.Pointer(&b[0])), &n); e != nil {
		return "", 0, e
	}
	return syscall.UTF16ToString(b), tipo, nil
}

func regGravar(chave, nome, valor string, tipo uint32) error {
	var h syscall.Handle
	if r, _, _ := pRegCreate.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(w16(chave))), 0, 0, 0,
		uintptr(syscall.KEY_SET_VALUE), 0, uintptr(unsafe.Pointer(&h)), 0); r != 0 {
		return syscall.Errno(r)
	}
	defer syscall.RegCloseKey(h)
	v, err := syscall.UTF16FromString(valor)
	if err != nil {
		return err
	}
	if r, _, _ := pRegSet.Call(uintptr(h), uintptr(unsafe.Pointer(w16(nome))), 0, uintptr(tipo),
		uintptr(unsafe.Pointer(&v[0])), uintptr(len(v)*2)); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func regApagar(chave, nome string) error {
	var h syscall.Handle
	if e := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, w16(chave), 0, syscall.KEY_SET_VALUE, &h); e != nil {
		return nil
	}
	defer syscall.RegCloseKey(h)
	if r, _, _ := pRegDel.Call(uintptr(h), uintptr(unsafe.Pointer(w16(nome)))); r != 0 && syscall.Errno(r) != syscall.ERROR_FILE_NOT_FOUND {
		return syscall.Errno(r)
	}
	return nil
}

func ligarInicio() error {
	return regGravar(regRun, "Rifty", `"`+destino()+`" servico`, syscall.REG_SZ)
}
func desligarInicio() error { return regApagar(regRun, "Rifty") }
func inicioLigado() bool    { v, _, err := regLer(regRun, "Rifty"); return err == nil && v != "" }

func noCaminho() error { return mudarPath(true, filepath.Dir(destino())) }

// mudarPath põe ou tira a pasta d do PATH do usuário, sem tocar no resto.
func mudarPath(por bool, d string) error {
	v, tipo, err := regLer(regAmb, "Path")
	if err == syscall.ERROR_FILE_NOT_FOUND {
		v, tipo, err = "", syscall.REG_EXPAND_SZ, nil
	}
	if err != nil {
		return fmt.Errorf("não consegui ler o PATH: %w", err)
	}
	var outros []string
	tem := false
	for _, p := range strings.Split(v, ";") {
		if strings.EqualFold(strings.TrimRight(strings.TrimSpace(p), `\`), d) {
			tem = true
		} else {
			outros = append(outros, p)
		}
	}
	if tem == por {
		return nil
	}
	n := strings.Join(outros, ";")
	if por {
		n = strings.TrimRight(v, ";")
		if n != "" {
			n += ";"
		}
		n += d
	}
	if err := regGravar(regAmb, "Path", n, tipo); err != nil {
		return err
	}
	// avisa o Windows, para os próximos terminais já acharem o comando
	pTransmite.Call(0xFFFF, 0x001A, 0, uintptr(unsafe.Pointer(w16("Environment"))), 2, 2000, 0)
	return nil
}

// ---------- processo ----------

func iniciar() error {
	p := euMesmo()
	if instalado() {
		p = destino()
	}
	return insistir(10*time.Second, func() error { // recém-gravado, o antivírus pode segurar
		c := exec.Command(p, "servico")
		c.Dir = os.Getenv("SystemRoot")
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x00000008 | 0x00000200}
		return c.Start()
	})
}

// instalaSozinho: no Windows, dois cliques já deixam o Rifty na pasta dele.
const instalaSozinho = true

// rodarServico deixa um processo leve vigiando o Rifty de verdade: se ele quebrar,
// volta sozinho e o motivo fica anotado. Num PC sem ninguém por perto, isso é a
// diferença entre perder e não perder o acesso.
func rodarServico(args []string) error {
	if filho() {
		return servico(args)
	}
	for quedas := 0; ; {
		var fim finalzinho
		ini := time.Now()
		var c *exec.Cmd
		err := insistir(10*time.Second, func() error {
			c = exec.Command(euMesmo(), append([]string{"servico"}, args...)...)
			c.Env = append(os.Environ(), "RIFTY_FILHO=1")
			c.Dir = os.Getenv("SystemRoot")
			c.Stderr = &fim
			c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
			return c.Start()
		})
		if err != nil { // não deu para criar outro processo: roda aqui mesmo
			return servico(args)
		}
		if err = c.Wait(); err == nil {
			return nil // pediram para parar, ou já havia outro rodando
		}
		if c.ProcessState.ExitCode() == saidaErro {
			return errors.New(strings.TrimSpace(fim.String()))
		}
		if quedas++; time.Since(ini) > 10*time.Minute {
			quedas = 1
		}
		registroDoComando()
		registrar("o Rifty parou de repente (%v) e vai voltar. Últimas linhas:\n%s", err, fim.String())
		time.Sleep(time.Duration(min(quedas*2, 60)) * time.Second)
	}
}

// finalzinho guarda só o fim do que é escrito nele.
type finalzinho struct {
	mu sync.Mutex
	b  []byte
}

func (f *finalzinho) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.b = append(f.b, p...); len(f.b) > 12<<10 {
		f.b = append([]byte(nil), f.b[len(f.b)-6<<10:]...)
	}
	return len(p), nil
}

func (f *finalzinho) String() string { f.mu.Lock(); defer f.mu.Unlock(); return string(f.b) }

func trancar() bool {
	r, livre := tranca()
	return r == 0 || livre
}

func tranca() (uintptr, bool) {
	h := sha256.Sum256([]byte(strings.ToLower(pasta())))
	r, _, e := pMutex.Call(0, 0, uintptr(unsafe.Pointer(w16(`Local\Rifty-`+hex.EncodeToString(h[:8])))))
	return r, e != syscall.ERROR_ALREADY_EXISTS
}

func outroRodando() bool {
	r, livre := tranca()
	if r != 0 {
		syscall.CloseHandle(syscall.Handle(r))
	}
	return r != 0 && !livre
}

// prepararTerminal: o app não abre janela preta; se foi chamado de um cmd, escreve nele.
func prepararTerminal() {
	if h, err := syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE); err == nil && h != 0 && h != syscall.InvalidHandle {
		if t, err := syscall.GetFileType(h); err == nil && t != syscall.FILE_TYPE_UNKNOWN {
			return
		}
	}
	if r, _, _ := pAttach.Call(uintptr(^uint32(0))); r == 0 {
		return
	}
	if f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		os.Stdout, os.Stderr = f, f
		out := syscall.STD_OUTPUT_HANDLE
		pSetStd.Call(uintptr(uint32(out)), f.Fd())
	}
	fmt.Println()
}

// erroVisivel mostra uma caixa quando o app foi aberto com dois cliques.
func erroVisivel(t string) {
	if h, err := syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE); err == nil && h != 0 && h != syscall.InvalidHandle {
		return
	}
	pCaixa.Call(0, uintptr(unsafe.Pointer(w16(t))), uintptr(unsafe.Pointer(w16("Rifty"))), 0x30)
}

func casaWin() string { h, _ := os.UserHomeDir(); return h }

// --- Atalho no menu Iniciar, pra o Rifty aparecer com ícone fora da aba ---

var (
	oledll    = syscall.NewLazyDLL("ole32.dll")
	pCoInit   = oledll.NewProc("CoInitializeEx")
	pCoCreate = oledll.NewProc("CoCreateInstance")
	pCoUninit = oledll.NewProc("CoUninitialize")
)

type guidWin struct {
	D1 uint32
	D2 uint16
	D3 uint16
	D4 [8]byte
}

// GUIDs do IShellLink (COM). É o jeito oficial de criar um atalho .lnk, tudo
// dentro do processo — sem chamar powershell, que o antivírus costuma estranhar.
var (
	clsidShellLink = guidWin{0x00021401, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLink   = guidWin{0x000214F9, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile = guidWin{0x0000010B, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// comCall chama o método idx da vtable de um objeto COM.
func comCall(obj uintptr, idx int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

func menuIniciar() string {
	ad := os.Getenv("APPDATA")
	if ad == "" {
		return ""
	}
	return filepath.Join(ad, `Microsoft\Windows\Start Menu\Programs\Rifty.lnk`)
}

// criarAtalho cria (ou atualiza) o .lnk apontando pro programa, com o ícone dele.
func criarAtalho(lnk, alvo, desc string) (erro error) {
	if lnk == "" || alvo == "" {
		return nil
	}
	defer func() { // o atalho é um extra: nada em COM pode derrubar a instalação
		if r := recover(); r != nil {
			erro = fmt.Errorf("atalho: %v", r)
		}
	}()
	runtime.LockOSThread() // COM é por thread; prende enquanto mexe
	defer runtime.UnlockOSThread()
	if hr, _, _ := pCoInit.Call(0, 0x2); int32(hr) >= 0 { // COINIT_APARTMENTTHREADED
		defer pCoUninit.Call()
	}
	var psl uintptr
	r, _, _ := pCoCreate.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)), 0, 0x1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidShellLink)), uintptr(unsafe.Pointer(&psl)))
	if int32(r) < 0 || psl == 0 {
		return fmt.Errorf("CoCreateInstance 0x%x", uint32(r))
	}
	defer comCall(psl, 2)                                             // Release
	comCall(psl, 20, uintptr(unsafe.Pointer(w16(alvo))))              // SetPath
	comCall(psl, 17, uintptr(unsafe.Pointer(w16(alvo))), 0)           // SetIconLocation(alvo, 0)
	comCall(psl, 9, uintptr(unsafe.Pointer(w16(filepath.Dir(alvo))))) // SetWorkingDirectory
	if desc != "" {
		comCall(psl, 7, uintptr(unsafe.Pointer(w16(desc)))) // SetDescription
	}
	var ppf uintptr
	if r := comCall(psl, 0, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&ppf))); int32(r) < 0 || ppf == 0 {
		return fmt.Errorf("QueryInterface 0x%x", uint32(r))
	}
	defer comCall(ppf, 2)                                                         // Release
	if r := comCall(ppf, 6, uintptr(unsafe.Pointer(w16(lnk))), 1); int32(r) < 0 { // Save(lnk, TRUE)
		return fmt.Errorf("Save 0x%x", uint32(r))
	}
	return nil
}

func instalarApp() {
	os.MkdirAll(filepath.Dir(menuIniciar()), 0o755)
	if err := criarAtalho(menuIniciar(), destino(), "Acesso remoto entre dois computadores"); err != nil {
		registrar("não deu para criar o atalho no menu Iniciar: %v", err)
	}
}

func removerApp() { os.Remove(menuIniciar()) }
