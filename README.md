# OndaTV

[![ci](https://github.com/RafaelFernandesBR/ondatv/actions/workflows/ci.yml/badge.svg)](https://github.com/RafaelFernandesBR/ondatv/actions/workflows/ci.yml)
[![Licença: MIT](https://img.shields.io/badge/licen%C3%A7a-MIT-blue.svg)](LICENSE)

Gerenciador e player web, leve, para listas IPTV (M3U e Xtream Codes). Feito para rodar em um Raspberry Pi 3 (cerca de 20 MB de RAM) e assistir pelo navegador.

> **Aviso legal:** o OndaTV é só um gerenciador e player. Ele **não hospeda, não fornece e não indica** conteúdo, canais ou listas. Cada usuário é responsável por usar apenas listas e serviços que tem direito de acessar, de acordo com a lei do seu país. Os autores não se responsabilizam pelo uso feito do programa.

## Recursos

- Várias listas: link M3U, ou servidor + usuário + senha (Xtream). Colar um link `get.php?username=…&password=…` já é detectado como Xtream.
- Ao vivo, filmes e séries (com temporadas e episódios), com categorias, busca e "carregar mais" (sem rolagem infinita).
- Reprodução no navegador (HLS via hls.js) ou envio direto para Smart TVs compatíveis com **DLNA/UPnP** (como Samsung Tizen) na rede local. O Pi só repassa os dados, **não transcodifica**.
- Proxy embutido: o navegador nunca vê a URL do provedor nem a sua senha, e não há erro de CORS ou conteúdo misto.
- Interface pensada para leitor de tela: HTML semântico, região de avisos `aria-live`, foco gerenciado.

## Instalação (Docker)

```sh
git clone https://github.com/RafaelFernandesBR/ondatv.git && cd ondatv
cp .env.example .env        # ajuste IPTV_DATA_PATH, IPTV_UID/GID e, se quiser, login
mkdir -p "$(grep IPTV_DATA_PATH .env | cut -d= -f2)"
docker compose up -d --build
```

Abra `http://<ip-do-servidor>:8088`.

## Configuração (variáveis de ambiente)

| Variável | Padrão | Descrição |
|---|---|---|
| `IPTV_ADDR` | `:8088` | Endereço de escuta |
| `IPTV_DATA_DIR` | `/data` | Listas, cache e chave dos tokens |
| `IPTV_AUTH_USER` / `IPTV_AUTH_PASS` | vazio | Login HTTP Basic (defina os dois) |
| `IPTV_PUBLIC_URL` | vazio | Endereço do servidor na rede local para TVs DLNA (ex.: `http://192.168.1.17:8088`), útil com Tailscale ou proxy reverso |
| `IPTV_LIVE_RELAY` | `true` | Usa relay contínuo MPEG-TS com buffer circular e reconexão transparente para canais ao vivo enviados à TV |
| `IPTV_RELAY_BUFFER_MB` | `2` | Tamanho do buffer circular em memória por canal ativo no relay (1 a 8 MB) |
| `IPTV_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `IPTV_ALLOW_PRIVATE_UPSTREAM` | `false` | Permite provedores em IPs da rede local (no Docker, também em `.env`) |

## Desenvolvimento

```sh
go test ./...                 # testes
go test -race ./...           # com detector de corrida (precisa de cgo/gcc)
IPTV_DATA_DIR=./data go run ./cmd/ondatv
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build ./cmd/ondatv   # Raspberry Pi
```

Arquitetura em camadas: `transport/httpapi → service → domain ← adapters` (`storage`, `m3u`, `xtream`, `streamproxy`, `httpclient`, `catalog`, `dlna`). Só `cmd/ondatv` conhece todas as peças.

## Segurança

> **Sem `IPTV_AUTH_USER`/`IPTV_AUTH_PASS`, qualquer pessoa que alcance a porta controla o servidor e suas listas.** Nunca exponha o OndaTV direto na internet. Para acesso remoto, use VPN (como Tailscale) ou um proxy reverso com HTTPS e login. Para reportar uma vulnerabilidade, veja [SECURITY.md](SECURITY.md).

- Use só na rede local (ou atrás de um proxy reverso com HTTPS). Ative o login se outras pessoas usam a rede.
- Senhas ficam em `playlists.json` (permissão 600) dentro de `IPTV_DATA_DIR`. A API nunca as devolve.
- Os endereços do proxy são tokens cifrados (AES-GCM) emitidos pelo servidor, com validade de 24 h. As rotas `/stream/{token}` e `/live/{token}` dispensam HTTP Basic Auth para que TVs DLNA consigam reproduzir o vídeo usando o token. O endpoint `/api/diagnostics` permanece protegido pelo login. O proxy também recusa conectar a endereços internos, a menos que `IPTV_ALLOW_PRIVATE_UPSTREAM=true`.
- A comunicação DLNA só permite conectar a endereços privados da rede local (RFC 1918), bloqueando loopback e IPs externos.

## Limitações

- Sem transcodificação: MKV, HEVC ou áudio AC3/EAC3 podem não tocar no navegador.
- Guia de programação (EPG) ainda não está disponível.

## Licença

MIT, veja [LICENSE](LICENSE). O player usa o [hls.js](https://github.com/video-dev/hls.js) (Apache-2.0), veja [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
