# TechPix — código da Aula 2 · Fintech Dev

> "Num dia 5, hora do almoço, o tráfego triplicou em vinte minutos.
> O sistema não caiu — ficou lento. Cada vez mais lento. Foi pior."

O **mesmo monólito modular** da Aula 1 (Go + Docker), agora **depois do dia 5**:
o incidente é reproduzível sob demanda, e cada defesa que a aula constrói liga
ao vivo, com o tráfego correndo — teoria de filas medida no pool de verdade,
retry storm com as três defesas, bulkhead na aresta do DICT, conta quente em
baldes, Outbox + CQRS por evento, strangler fig e a reconciliação ledger ×
Conta PI por E2E ID.

Tudo que a aula afirma, aqui roda — e quebra quando deve quebrar.

---

## Subir em 2 minutos

```bash
make up          # postgres + bacen-sim + techpix
make painel      # abre http://localhost:8080
```

Requisitos: Docker e `make`. Go só é necessário para rodar fora do container.

---

## O painel da aula

Tudo acontece em **http://localhost:8080** — servido pelo próprio monólito, sem
npm, sem bundler, sem CDN.

| Tela | Seção | O que a turma vê |
|---|---|---|
| **Visão geral** | — | as alavancas de runtime, o pipeline de eventos e **um saldo com três leituras** (forte, eventual, cache) |
| **O dia 5** | §3 | teste de **degrau** com gráficos ao vivo: demanda real × tráfego no fio (o retry storm é a distância entre as linhas), p99, e as defesas ligando com o tráfego correndo |
| **Curva de filas** | §3.1 | a curva ρ/(1−ρ) com um marcador "**você está aqui**" alimentado pela ocupação real do pool |
| **As duas fraturas** | §4 | rajada no ponto quente (1 balde vs 8) e o DICT lento sequestrando o pool — com e sem bulkhead |
| **Outbox & CQRS** | §5.3–5.4 | o evento nascendo na mesma transação do fato; o modo **escrita dupla** perdendo eventos ao vivo; o slider do strangler fig |
| **Reconciliação** | §5.5 | buraco negro no SPI → o extrato da Conta PI sabe, nosso livro não → a divergência abre e converge |
| **Particionamento** | §6 | o simulador da conta que ninguém faz (chave quente + Lei de Amdahl) e os baldes reais de `pix_a_liquidar` |
| **Fitness functions** | §2 | as contínuas (Aula 1 + Aula 2) rodando agora; as disparadas explicadas |

O painel é só mais um cliente da API pública: não tem atalho nenhum para dentro
do sistema.

---

## As mesmas demos, por terminal

| Comando | Seção | O que acontece |
|---|---|---|
| `make demo-dia5` | §3 | o degrau DUAS vezes: retry storm sem defesas; shedding + retry budget + backoff/jitter com |
| `make demo-baldes` | §4.1, §6 | 12 Pix simultâneos: colisões de serialização com 1 balde vs 8 |
| `make demo-bulkhead` | §4.2 | DICT a 5s: o saldo entra na fila dos outros — até o bulkhead conter |
| `make demo-outbox` | §5.3 | escrita dupla perde 30% dos eventos; a fitness function acusa; o transacional torna o bug impossível |
| `make demo-reconcile-pi` | §5.5 | buraco negro: liquidou lá, não registrou aqui; a conciliação por E2E ID enxerga e acompanha |
| `make test` | §2 | fitness **disparadas**: arquitetura (arch_test) + domínio (28+ testes) |
| `make fitness2` | §2 | fitness **contínuas** da Aula 2, contra o sistema em uso |

As demos da Aula 1 (`demo-ana`, `demo-dict`, `demo-eventual`, `demo-reconcile`,
`demo-contencao`) continuam funcionando — é o mesmo sistema, evoluído.

---

## O que está implementado, seção por seção

### §1 — O monólito não é o vilão

- As fronteiras da Aula 1 continuam verificadas pelo compilador (`internal/`).
- Novo: [tests/arch_test.go](tests/arch_test.go) — o nosso **ArchUnit**. Regra 1:
  nenhum módulo importa o `internal/` de outro. Regra 2: dependência entre
  módulos só existe se declarada no mapa de arquitetura. Import distraído
  **quebra o build**.

### §2 — Arquitetura evolutiva: fitness functions

- **Disparadas** (CI): `make test` — arquitetura + invariantes de domínio +
  as novas da Aula 2 (evento atômico com o fato, rollback sem evento fantasma,
  consumidor idempotente).
- **Contínuas** (produção): `GET /v1/fitness` (Aula 1) e `GET /v1/fitness/aula2`
  (outbox fluindo, projeção sem perda, Conta PI sem divergência grave, p99 do
  pagamento dentro do alvo).
- **Holística** (game day): o gerador de degrau embutido e
  [scripts/k6_degrau.js](scripts/k6_degrau.js) — teste de degrau, não de rampa.

### §3 — A matemática do dia 5

- `GET /v1/filas`: a curva M/M/1 **e a utilização real do pool** (amostrador de
  4 Hz sobre o pgxpool), com fator de espera e zona (verde/amarela/vermelha).
- Módulo `loadgen`: o dia 5 sob demanda — perfil de **degrau**, políticas de
  retry do cliente (`nenhum` / `imediato` / `backoff_jitter`), série por segundo
  com `oferecido` vs `enviado` (o retry storm é a diferença).
- As três defesas (§3.3), todas com alavanca ao vivo em `POST /v1/defesas`:
  - **backoff exponencial + jitter** — no cliente (loadgen) e nos retries do SSI;
  - **retry budget** — retentativas (cabeçalho `X-Retry-Attempt`) acima de ~10%
    do tráfego levam 429;
  - **load shedding** — capacidade simultânea explícita; excesso leva 503 com
    `Retry-After` (desligado, o excesso ESPERA — o "andar na areia" do dia 5).

### §4 — Anatomia da fratura

- **Fratura 1 (ponto quente):** reproduzível com a rajada; resolvida pelo
  sub-particionamento em baldes (ADR-004).
- **Fratura 2 (DICT síncrono):** `dict_p99_ms` do simulador sobe para 5000 ao
  vivo; sem bulkhead, a consulta de saldo entra na fila da lentidão alheia
  (falha em cascata). **Bulkhead** com slots dedicados e falha rápida
  (`503 DICT_SOBRECARREGADO`); circuit breaker e timeout vêm da Aula 1 — o
  timeout do compose está frouxo (6s) *de propósito*, para a fratura doer.

### §5 — Desacoplamento incremental

- **Outbox Pattern** ([ADR-003](docs/ADR-003-outbox-cqrs-caminho-de-leitura.md)):
  todo `RegistrarTx` grava o evento `TransacaoRegistrada` **na mesma transação**
  do fato, numa tabela append-only com guarda de imutabilidade (só
  `published_at` muda, uma vez).
- **Relay**: poller (no lugar do Debezium — comece assim) que entrega aos
  consumidores em ordem, "pelo menos uma vez"; barramento em memória no lugar
  do Kafka, com os mesmos papéis.
- **Modo `escrita_dupla`**: a demo do bug — publica fora da transação, com
  perda configurável. A fitness function `projecao_sem_perda` acusa em segundos.
- **CQRS de verdade (§5.4)**: `statement` virou consumidor de eventos e mantém
  a "réplica Postgres" (extrato) **e** o "Redis" (saldo exibido em memória,
  invalidação por evento, reconstruível). `GET /v1/contas/{c}/saldo` devolve as
  **três** leituras lado a lado.
- **Strangler Fig (§5.1)**: fachada na resolução de chave; `strangler_pct`
  desvia 0→100% do tráfego da rota antiga (pool compartilhado) para a nova
  (bulkhead), com contadores e p99 por rota.
- **Reconciliação ledger × Conta PI (§5.5)**: o quarto consumidor. O simulador
  ganhou o extrato da Conta PI (`GET /spi/v1/conta-pi/extrato`); o módulo
  `reconcile` bate as duas listas por **E2E ID**: bateu / só no nosso (janela,
  depois investigação) / **só no BACEN (alarme)**. Divergência abre
  investigação — nunca correção automática.

### §6 — Quanto o particionamento compra

- `GET /v1/filas/particionamento?particoes=8&pct_quente=15&utilizacao_media=60`
  — a conta da aula: 8 partições com uma chave de 15% valem ~3,9 (Lei de
  Amdahl). Testada em [mm1_test.go](internal/modules/filas/mm1_test.go).
- O caso real: `pix_a_liquidar` em N baldes
  ([ADR-004](docs/ADR-004-conta-quente-em-baldes.md)), com o balde da reserva
  viajando no pagamento para a liquidação debitar o mesmo — invariante intacta.

### §7 — As ferramentas reais (o mapa nome → código)

| Da aula | Neste repositório |
|---|---|
| ArchUnit / import-linter | `tests/arch_test.go` |
| Resilience4j (bulkhead, breaker, retry, timeout) | `bacen/internal/bulkhead`, `bacen/internal/breaker`, `pg.esperar`, timeouts por cliente |
| Debezium (CDC) | o relay poller — mesmo papel, upgrade documentado |
| Kafka | barramento em memória do outbox — mesmos papéis (ordem, consumidores) |
| Redis (saldo exibido) | mapa em memória no `statement` — projeção por evento, reconstruível |
| Unleash / LaunchDarkly | `POST /v1/defesas` — flags de runtime com propagação imediata |
| k6 (teste de degrau) | `scripts/k6_degrau.js` + o loadgen embutido |

### §8 — ADRs

- [ADR-001 — Consistência forte no ledger](docs/ADR-001-consistencia-forte-no-ledger.md) *(Aula 1 — intacto; o dia 5 não o derrubou)*
- [ADR-002 — Monólito modular](docs/ADR-002-monolito-modular.md) *(Aula 1)*
- [ADR-003 — Outbox + CQRS para o caminho de leitura](docs/ADR-003-outbox-cqrs-caminho-de-leitura.md) *(o ADR desta aula)*
- [ADR-004 — Conta quente em baldes](docs/ADR-004-conta-quente-em-baldes.md) *(a resposta ao convite do fim da aula)*

---

## Anatomia do repositório

```
cmd/
  techpix/        o monólito (um deploy) — agora com a guarda na borda
  bacensim/       simulador do BACEN: DICT + SPI + extrato da Conta PI (EXTERNO)
internal/
  platform/       config, pg, httpx, ids, money, obs, modular
                  + tune   (as alavancas de runtime da Aula 2)
                  + guarda (load shedding + retry budget na borda)
  modules/
    ledger/       núcleo forte — agora emitindo evento na MESMA transação
    outbox/       Transactional Outbox + relay (poller) + modo escrita_dupla
    statement/    read models POR EVENTO: extrato, saldo projetado e "Redis"
    reconcile/    ledger × Conta PI por E2E ID; divergências como investigação
    filas/        curva M/M/1 medida no pool + simulador de particionamento
    loadgen/      o dia 5 sob demanda (degrau + políticas de retry)
    bacen/        camada anticorrupção: DICT (cache, breaker, BULKHEAD) e SPI
    pix/          orquestração + strangler fig + baldes da conta quente
    idempotency/  inalterado desde a Aula 1 — e continua salvando a Ana
    accounts/     contas de cliente, chaves, cash-in
    ui/           o painel da aula (assets embutidos via go:embed)
migrations/       schema — 004 adiciona outbox, divergências e os baldes
scripts/          as demos de aula + k6_degrau.js
tests/            fitness disparadas: arquitetura + domínio
docs/             ADRs e roteiro
```

---

## Alavancas para mexer ao vivo

**Sem reiniciar nada** — `POST /v1/defesas` (o painel tem os controles):

| Campo | Efeito na aula |
|---|---|
| `shedding` + `max_in_flight` | recusar rápido (503) vs enfileirar todo mundo — o coração da §3.3 |
| `retry_budget` + `retry_budget_pct` | corta retentativas acima do orçamento (429) |
| `bulkhead` + `bulkhead_size` | slots dedicados para o DICT; falha rápida quando lota |
| `baldes_conta_quente` (1–8) | fila única vs escrita espalhada no ponto quente |
| `strangler_pct` (0–100) | % da resolução de chave na rota nova |
| `outbox_modo` + `escrita_dupla_perda` | o padrão vs o bug, com taxa de perda |

E no simulador do BACEN (também sem reiniciar):

```bash
# O DICT fica lento (a Fratura 2 ao vivo)
curl -X POST localhost:9090/admin/config -d '{"dict_p99_ms": 5000}'

# SPI vira buraco negro (liquida e não responde) — a demo da reconciliação
curl -X POST localhost:9090/admin/config -d '{"spi_taxa_buraco_negro": 1.0}'
```

Via ambiente (reinício: `docker compose up -d techpix`): `DB_MAX_CONNS` (o
gargalo pretendido do dia 5), `RELAY_LAG_MS` (a janela eventual visível),
`RECON_PI_JANELA_S`, `P99_ALVO_MS`, `LEDGER_LOCK_MODE`, e todas da Aula 1.

---

## API (o que a Aula 2 acrescentou)

| Método | Rota | Para quê |
|---|---|---|
| `GET/POST` | `/v1/defesas` | ler e mudar as alavancas ao vivo |
| `GET` | `/v1/filas` | curva M/M/1 + utilização real do pool |
| `GET` | `/v1/filas/particionamento` | o simulador da chave quente (§6) |
| `POST` | `/v1/loadgen/iniciar` · `/parar` | o dia 5 sob demanda |
| `GET` | `/v1/loadgen` | série por segundo (oferecido, enviado, erros, p99) |
| `GET` | `/v1/outbox` · `/v1/outbox/eventos` | o pipeline e a caixa de saída |
| `GET` | `/v1/reconciliacao` | último ciclo + divergências |
| `POST` | `/v1/reconciliacao/executar` | conciliar agora (demo) |
| `POST` | `/v1/reconciliacao/divergencias/{id}/resolver` | encerrar investigação (com conclusão obrigatória) |
| `GET` | `/v1/ledger/conta-quente` | os baldes de `pix_a_liquidar` + saldo agregado |
| `GET` | `/v1/fitness/aula2` | as fitness contínuas novas |
| `GET` | `/v1/contas/{codigo}/saldo` | agora com TRÊS leituras: forte, eventual e cache |
| `GET` | `/v1/bacen/dict/{chave}?rota=antiga&fresco=1` | inspecionar o strangler e furar o cache (demos) |

A API da Aula 1 continua inteira (pagamentos, ledger, extrato, fitness, latência, métricas).

---

## O que este código deliberadamente NÃO faz

Honestidade também é conteúdo de aula. Fica para as próximas:

- **Fronteiras descobertas com técnica** — a aula fecha admitindo que os módulos
  foram desenhados "no olho". O event storming da Aula 3 resolve isso.
- **Kafka e Debezium de verdade** — os papéis estão aqui (log ordenado,
  consumidores, CDC-por-poller); as ferramentas entram quando a latência do
  poller virar problema *medido*.
- **Réplica de leitura física do Postgres** — a projeção separa os caminhos;
  a réplica é operação, não conceito novo.
- **Autoscaling, service mesh, canary** — o mecanismo (flags em runtime) já
  existe; a entrega progressiva é a Aula 8.
- **MED, devolução `pacs.004` pelo usuário, portabilidade de chave, segurança de
  transporte real (mTLS/RSFN/ICP)** — herdados da lista da Aula 1.

---

## Licença

[MIT](LICENSE). Use, modifique e leve para os seus projetos — inclusive os
alunos, sem pedir autorização. Só mantenha o aviso de copyright.

Os números do BACEN citados aqui valem para a data desta atualização. **O Pix
muda com frequência: revalide na fonte oficial antes de reusar em produção ou
em uma turma futura.**

---

## A pergunta para levar

> Qual recurso do SEU sistema está acima de 70% de utilização no pico —
> e o que exatamente acontece com ele quando o tráfego triplicar em vinte minutos?

Na Aula 1, três decisões estavam tomadas "na fé" e anotadas no ADR-001. Esta
aula mediu duas delas (o custo do serializable sob contenção e o atraso da
borda) e pagou a terceira com juros: o dia 5. A pendência nova está na linha
"Revisão" do ADR-003 — e o ADR-004 é a primeira resposta a ela.
