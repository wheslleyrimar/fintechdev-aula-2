#!/usr/bin/env bash
# Aula 2 · §4.2 — O DICT lento sequestra o pool; o bulkhead contem o alagamento.
#
# Deixamos o DICT externo respondendo em ~5s e disparamos:
#   - 6 resolucoes de chave SEM cache (elas vao ESPERAR o DICT), e
#   - 6 consultas de saldo, que nao tem NADA a ver com o DICT.
# Sem bulkhead, o saldo entra na fila da lentidao alheia (falha em cascata).
# Com bulkhead, a lentidao ocupa no maximo N slots dedicados: o saldo nem sente.
set -euo pipefail
cd "$(dirname "$0")"; . ./_lib.sh
exige_api

sonda() {
  passo "6 resolucoes de chave (fresco=1, sem cache) + 6 consultas de saldo, simultaneas"
  local t0; t0=$(python3 -c 'import time; print(time.time())')
  for _ in $(seq 6); do
    curl -sS -o /dev/null -w "  dict : HTTP %{http_code} em %{time_total}s\n" \
      "$API/v1/bacen/dict/bruno@bancobeta.com.br?fresco=1" &
  done
  sleep 0.2
  for _ in $(seq 6); do
    curl -sS -o /dev/null -w "  saldo: HTTP %{http_code} em %{time_total}s\n" \
      "$API/v1/contas/carteira:ana/saldo" &
  done
  wait
  python3 -c "import time; print(f'  (rajada inteira: {time.time()-$t0:.2f}s)')"
}

titulo "Preparando o cenario: DICT externo fica LENTO (~5s por consulta)"
curl -fsS -X POST "$BACEN/admin/config" -d '{"dict_p99_ms": 5000}' >/dev/null
ok "dict_p99_ms=5000 no simulador (mexa ao vivo tambem: POST $BACEN/admin/config)"

titulo "RODADA 1 — sem bulkhead: a falha em cascata"
curl -fsS -X POST "$API/v1/defesas" -d '{"bulkhead":false,"shedding":false,"max_in_flight":8}' >/dev/null
nota "pool simultaneo do monolito apertado (8) para a turma VER o esgotamento"
sonda
nota "as consultas de SALDO ficaram lentas sem ter culpa: o DICT comeu o pool de todo mundo"
pausa

titulo "RODADA 2 — bulkhead LIGADO (4 slots dedicados ao DICT)"
curl -fsS -X POST "$API/v1/defesas" -d '{"bulkhead":true,"bulkhead_size":4}' >/dev/null
sonda
nota "resolucoes alem dos 4 slots falham RAPIDO (503 DICT_SOBRECARREGADO) — e o saldo voltou aos milissegundos"

titulo "Encerrando: DICT normalizado, pool de volta ao padrao"
curl -fsS -X POST "$BACEN/admin/config" -d '{"dict_p99_ms": 300}' >/dev/null
curl -fsS -X POST "$API/v1/defesas" -d '{"max_in_flight":24}' >/dev/null
ok "bulkhead segue ligado — em producao ele nao e demo, e padrao"
nota "as tres defesas da §4.2: bulkhead (pools isolados) + circuit breaker (ja existia, Aula 1) + timeout calibrado (~1s, nao 6s)"
