# Política de segurança

## Reportando uma vulnerabilidade

Não abra uma issue pública. Use o **relato privado de vulnerabilidades** do GitHub: aba **Security → Report a vulnerability** deste repositório.

Inclua os passos para reproduzir, a versão ou o commit e o impacto que você enxerga. Respondo assim que possível, sem prazo garantido, pois é um projeto mantido por uma pessoa.

## Modelo de segurança

- O OndaTV foi feito para a rede local. Ative `IPTV_AUTH_USER`/`IPTV_AUTH_PASS` se outras pessoas usam a rede, e nunca exponha a porta direto na internet.
- As rotas `/stream/{token}` e `/live/{token}` dispensam login para que TVs DLNA consigam tocar. Os tokens são cifrados (AES-GCM), emitidos pelo servidor e valem 24 h. Quem tem o token consegue ver aquele stream.
- Senhas de provedores ficam em `playlists.json` (permissão 600) no diretório de dados e nunca são devolvidas pela API.
- O proxy recusa conectar a endereços internos, salvo com `IPTV_ALLOW_PRIVATE_UPSTREAM=true`.
