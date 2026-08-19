# Roteiro da Aula 2 — o que mostrar, em que ordem

Cada seção do conteúdo tem uma tela do painel (http://localhost:8080) e/ou uma
demo de terminal. O painel conduz a aula inteira sem abrir terminal; as demos
existem para quando o projetor recusar o navegador.

> Antes de começar: `make up` e um `make demo-ana` rápido para aquecer o sistema
> (e relembrar a Aula 1 — os três toques continuam funcionando aqui).

| Momento da aula | Conteúdo | Painel | Terminal |
|---|---|---|---|
| Abertura — "hoje a produção fala" | §0 | **Visão geral** | — |
| O monólito não é o vilão; fronteiras reais | §1 | Visão geral (módulos) | `make test` (arch_test = a regra de ouro que quebra o build) |
| Arquitetura evolutiva; fitness functions | §2 | **Fitness functions** | `make fitness2` |
| A curva ρ/(1−ρ); a regra dos 70% | §3.1 | **Curva de filas** | `curl :8080/v1/filas` |
| O dia 5 ao vivo: degrau + retry storm | §3.2 | **O dia 5** (rodada 1: defesas off, retry imediato) | `make demo-dia5` |
| As três defesas | §3.3 | O dia 5 (rodada 2: ligar shedding/budget, retry backoff+jitter) | idem |
| Fratura 1: ponto quente do ledger | §4.1 | **As duas fraturas** (rajada com 1 balde) | `make demo-baldes` |
| Fratura 2: DICT síncrono esgota o pool | §4.2 | As duas fraturas (DICT lento; bulkhead on/off) | `make demo-bulkhead` |
| A reunião do dia seguinte ("vamos reescrever!") | §5 | — (é conversa) | — |
| Strangler Fig | §5.1 | **Outbox & CQRS** (slider do strangler) | — |
| Dual write e o Outbox | §5.3 | Outbox & CQRS (ligar escrita dupla, ver o evento sumir) | `make demo-outbox` |
| CQRS de verdade; os três saldos | §5.4 | Visão geral (um saldo, três leituras) | `curl :8080/v1/contas/carteira:ana/saldo` |
| O quarto consumidor: reconciliação | §5.5 | **Reconciliação** (buraco negro) | `make demo-reconcile-pi` |
| Quanto o particionamento compra | §6 | **Particionamento** (sliders + baldes reais) | `curl ':8080/v1/filas/particionamento?pct_quente=15'` |
| Ferramentas com nome | §7 | — (cada tela cita a sua: ArchUnit→arch_test, Resilience4j→bulkhead/breaker, Debezium→relay, Kafka→barramento, k6→`scripts/k6_degrau.js`, Redis→cache do saldo) | — |
| ADR-002 da aula | §8 | — | ler `docs/ADR-003-outbox-cqrs-caminho-de-leitura.md` (nota de numeração no topo) |
| Fecho: fronteiras no olho são um problema | §9 | Visão geral (retrato final) | — |

## Os dois momentos de maior efeito

1. **O degrau, duas vezes** (`#dia5`). Rode a rodada 1 inteira antes de falar de
   defesa: deixe a turma ver a linha amarela (enviado) descolar da azul
   (oferecido) — o sistema se atacando. Só então ligue as defesas COM O TRÁFEGO
   CORRENDO e rode de novo.
2. **O evento perdido** (`#outbox`). Ligue a escrita dupla, pague meia dúzia de
   Pix, e espere a fitness function ficar vermelha. A frase que fecha:
   *"o extrato nunca mais fica sabendo — e nenhum alarme tocou, exceto o que
   nós construímos"*.

## Estado das alavancas no início da aula

Tudo nasce desligado de propósito (compose): `shedding=false`,
`retry_budget=false`, `bulkhead=false`, `baldes=1`, `strangler=0%`,
`outbox=transacional`. A aula é a história de ligá-las — na ordem em que a dor
aparece.

## Se algo der errado no meio

- `make reset && make up` — recomeça do zero em ~2 minutos.
- O painel não abre? As demos de terminal cobrem as mesmas seções.
- O loadgen parece fraco/forte demais para a máquina: ajuste `RPS base` na
  própria tela (o pool de 20 conexões é o gargalo pretendido; não suba
  `DB_MAX_CONNS`, suba o RPS).
