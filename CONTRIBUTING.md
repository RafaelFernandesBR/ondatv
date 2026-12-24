# Contribuindo

1. Rode `go test ./...` (e `go test -race ./...` em Linux/CI) e `gofmt -l .` antes de abrir um PR.
2. Respeite as camadas: `domain` não importa nada interno; `service` só conhece `domain`; adaptadores implementam interfaces do `domain`; só `cmd/ondatv` monta tudo.
3. Só biblioteca padrão, salvo motivo forte.
4. Nunca registre em log URLs de provedores, usuários ou senhas.
5. A interface deve continuar acessível por teclado e leitor de tela (HTML semântico, região `aria-live`, sem rolagem infinita).
