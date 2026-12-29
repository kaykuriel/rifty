<!-- Coloque o logo em docs/logo.png para ele aparecer aqui -->
<p align="center">
  <img src="docs/logo.png" alt="Rifty" width="140" onerror="this.style.display='none'">
</p>

<h1 align="center">Rifty</h1>

<p align="center">
  Acesso remoto próprio, direto entre dois computadores (P2P), sem servidor pago e sem mensalidade.<br>
  Linux e Windows, num único binário.
</p>

<p align="center">
  <a href="https://github.com/kaykuriel/rifty/releases/latest"><img src="https://img.shields.io/github/v/release/kaykuriel/rifty?label=vers%C3%A3o" alt="versão"></a>
  <img src="https://img.shields.io/badge/plataformas-Linux%20%7C%20Windows-informational" alt="plataformas">
  <img src="https://img.shields.io/badge/licen%C3%A7a-MIT-green" alt="licença">
</p>

---

## O que é

O Rifty deixa você ver e controlar outro computador pela internet, como o AnyDesk ou o
LogMeIn — mas a conexão é **direta entre os dois PCs** (P2P, criptografada), sem passar por
servidor de ninguém e sem custo. É um binário só: o mesmo arquivo instala, roda em segundo
plano e abre o painel no navegador.

## Recursos

- **Acesso remoto** com vídeo fluido e controle de mouse/teclado.
- **Dois modos**: acesso com pedido na hora (alguém aceita na tela) ou acesso não supervisionado com senha.
- **Chat** entre os dois lados, em janela flutuante.
- **Transferência de arquivos** e **área de transferência** compartilhada.
- **Multi-monitor**.
- **Liga no boot** (serviço do usuário, sem precisar de administrador no Linux).
- Conexão **P2P criptografada** (WebRTC/DTLS-SRTP).

## Instalação

Baixe o pacote da sua plataforma na página de **[Releases](https://github.com/kaykuriel/rifty/releases/latest)**.

### Linux (x86_64)

```bash
cd ~/Downloads
tar xzf Rifty-*-Linux-x86_64.tar.gz
cd Rifty
chmod +x rifty
./rifty instalar
```

Instala em `~/.local/bin/rifty`, liga no boot (serviço do systemd do usuário) e abre o painel.
Depois, é só rodar `rifty` para reabrir o painel, ou `rifty status` para ver o estado.

### Windows (x64)

1. Baixe `Rifty-*-Windows-x64.zip` e extraia.
2. Abra a pasta `Rifty` e execute `rifty.exe`.
3. Ele se instala, liga no boot e abre o painel.

> **Leia a seção [Antivírus](#antivírus) antes** — no Windows é provável que o antivírus reclame.

## Antivírus

**Isto é esperado e não é um vírus.** O Rifty faz as mesmas coisas que um programa de
acesso remoto precisa fazer — capturar a tela, controlar mouse/teclado, iniciar junto com o
sistema — e isso, para um antivírus, **parece** com o comportamento de um malware de acesso
remoto. Como o programa ainda **não é assinado digitalmente** (o certificado é pago), o
Windows SmartScreen e alguns antivírus podem bloquear ou colocar em quarentena.

O que você pode fazer:

- **Conferir o download**: cada release traz o arquivo `SHA256SUMS.txt`. Compare o hash do
  que você baixou (`sha256sum` no Linux, `Get-FileHash` no PowerShell) com o publicado.
- **Permitir o arquivo conferido** no seu antivírus (adicionar exceção para o `rifty.exe`
  que você verificou). Faça isso só com o arquivo cujo hash você conferiu.
- **Reportar como falso positivo**, o que ajuda todo mundo:
  - Microsoft Defender: https://www.microsoft.com/wdsi/filesubmission
  - Bitdefender: https://www.bitdefender.com/consumer/support/answer/29358/

O código é aberto justamente para isso: qualquer um (e os próprios antivírus) pode auditar e
confirmar que o binário publicado corresponde a este código.

## Como usar (resumo)

1. Instale o Rifty nos **dois** computadores.
2. No computador que você quer acessar, abra o painel e anote o **código** (ou defina uma senha).
3. No outro, abra o painel, digite o código e peça acesso. Quem está sendo acessado aceita na tela
   (ou o acesso entra direto com a senha).

## Atualizar

Baixe o pacote novo da página de Releases e instale por cima (mesmos passos da instalação) —
ele substitui a versão anterior no lugar. _(Atualização automática pelo GitHub: em breve.)_

## Compilar do código

Precisa do [Go 1.22+](https://go.dev/dl/). As dependências já vêm em `vendor/`, então compila
offline, sem baixar nada:

```bash
# Linux
CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags "-s -w" -o rifty .

# Windows (cross-compile a partir do Linux)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags "-s -w -H windowsgui" -o rifty.exe .
```

O build é **reprodutível**: compilar este código gera um binário idêntico, byte a byte, ao
publicado nas Releases — é assim que dá para confiar que o executável corresponde à fonte.

## Privacidade e segurança

- A conexão é **ponto a ponto e criptografada** (WebRTC/DTLS-SRTP). O vídeo e o controle não
  passam por servidor de terceiros.
- Só use para controlar **computadores seus** ou com permissão clara de quem está do outro lado.
- Relatos de segurança: veja [SECURITY.md](SECURITY.md).

## Licença

[MIT](LICENSE). Dependências de terceiros em `LICENCAS.txt`.
