# Segurança

## Antivírus e SmartScreen (falso positivo)

O Rifty é uma ferramenta de **acesso remoto**: ele captura a tela, controla mouse e teclado e
inicia junto com o sistema. Esse comportamento é legítimo, mas, visto de fora, é parecido com o
de um malware de acesso remoto (RAT). Como o binário **ainda não tem assinatura digital** (o
certificado de code signing é pago), é normal o Windows SmartScreen ou alguns antivírus
avisarem ou bloquearem.

### Como conferir que o binário é o oficial

Cada release publica `SHA256SUMS.txt` com o hash de cada arquivo. Confira antes de confiar:

```bash
# Linux
sha256sum Rifty-*-Linux-x86_64.tar.gz

# Windows (PowerShell)
Get-FileHash .\Rifty-*-Windows-x64.zip -Algorithm SHA256
```

O valor tem que bater com o do `SHA256SUMS.txt` da release. Como o build é **reprodutível**,
você (ou um antivírus) pode compilar este código e obter o mesmo binário, byte a byte.

### Reportar falso positivo

Isso ajuda a destravar para todos os usuários:

- **Microsoft Defender:** https://www.microsoft.com/wdsi/filesubmission
- **Bitdefender:** https://www.bitdefender.com/consumer/support/answer/29358/

## Relatar uma vulnerabilidade

Se você encontrar uma falha de segurança, **não abra uma issue pública**. Abra um
[Security Advisory privado](https://github.com/kaykuriel/rifty/security/advisories/new)
ou entre em contato em particular com o mantenedor. Descreva o passo a passo para reproduzir e
o impacto. Resposta assim que possível.

## Boas práticas de uso

- Use o Rifty só entre **computadores seus** ou com permissão clara de quem está do outro lado.
- Prefira o acesso com **pedido na hora** (alguém aceita na tela) quando possível.
- Para acesso não supervisionado, use uma **senha forte**.
- A conexão é criptografada ponto a ponto (WebRTC/DTLS-SRTP) e não passa por servidores de terceiros.
