# ADR-003 · Outbox + CQRS para o caminho de leitura

**Status:** Aceito · **Data:** 2026-08-06

> **Nota de numeração:** na Aula 2 este registro é apresentado como "ADR-002",
> porque a narrativa da aula só conhecia o ADR-001 (consistência forte). Este
> repositório já tinha registrado o monólito modular como ADR-002 — então aqui
> ele é o terceiro. A decisão é a mesma, número é catálogo.

## Contexto

No incidente do dia 5, o caminho de escrita do ledger sofreu contenção sob pico
de tráfego, e a leitura (extrato, saldo exibido, feed) competia pelos **mesmos
recursos** da escrita — mesmo processo, mesmos pools, mesmo banco.

O ADR-001 permanece válido: o ledger continua ACID e fortemente consistente no
núcleo. O problema não é a decisão de ser forte; é a leitura disputando o
recurso da escrita.

Publicar eventos "depois do commit", como passo separado, criaria o **dual
write problem**: gravar e cair antes de publicar deixa um fato que ninguém
nunca soube (o modo `escrita_dupla` deste repositório demonstra o bug ao vivo).

## Decisão

Toda escrita no ledger grava, **na mesma transação**, um evento
`TransacaoRegistrada` na tabela `outbox` (append-only, como o próprio ledger).

Um processo de **relay** (poller; caminho de maturidade: Debezium/CDC) publica
esses eventos de forma assíncrona para os consumidores:

- **statement** — extrato e saldo projetado (a "réplica Postgres") e o saldo
  exibido em memória (o papel do Redis): o caminho de leitura;
- **reconciliação** — o quarto consumidor, que bate o nosso livro contra o
  extrato da Conta PI por E2E ID (§5.5).

O caminho de leitura passa a ser alimentado **apenas por eventos** — nenhum
read model lê as tabelas do ledger diretamente.

## Consequências

**(+)** Escrita e leitura escalam de forma independente; a leitura sai da
frente do lock do ledger (a causa de metade do dia 5).

**(+)** Nenhuma perda de evento: fato e evento são atômicos (mesma transação).
Fitness function contínua vigia (`projecao_sem_perda`).

**(−)** O extrato passa a ter atraso eventual (100–300 ms) em relação ao
ledger — trade-off já previsto no ADR-001, agora **combinado com o produto**.

**(−)** Um componente novo (o relay) precisa ser operado e monitorado
(`GET /v1/outbox` expõe pendência e lag).

## Alternativas rejeitadas

**Publicar evento fora da transação.** REJEITADO: janela de escrita dupla,
risco de evento perdido — e de evento fantasma no rollback.

**Ler direto do ledger para tudo.** REJEITADO: é a causa raiz do incidente do
dia 5.

## Revisão

Medir, em produção, se a contenção no ponto quente do ledger cai depois que a
leitura para de competir pelo mesmo recurso. Se persistir, o próximo passo é
reparticionar a própria escrita do ledger — ver [ADR-004](ADR-004-conta-quente-em-baldes.md),
que ataca exatamente essa pendência.
