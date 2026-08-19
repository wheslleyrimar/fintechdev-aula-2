#!/usr/bin/env bash
# Aula 2 · §4.1 + §6 — O ponto quente do ledger, e a resposta em baldes.
#
# 12 Pix simultaneos. Com 1 balde, toda reserva credita a MESMA linha
# (pix_a_liquidar): fila no lock, retries de serializacao. Com 8 baldes, a
# escrita se espalha — e o saldo vira uma SOMA (leitura mais cara).
set -euo pipefail
cd "$(dirname "$0")"; . ./_lib.sh
exige_api

N=${N:-12}

contador() { curl -fsS "$API/v1/latencia" | json "d['contadores'].get('ledger.serialization_retry', 0)"; }

rajada() {
  local antes; antes=$(contador)
  local t0; t0=$(python3 -c 'import time; print(time.time())')
  for _ in $(seq "$N"); do
    (
      e2e=$(curl -fsS -X POST "$API/v1/pix/e2e" | json "d['e2e_id']")
      curl -fsS -o /dev/null -X POST "$API/v1/pix/pagamentos" -d "{
        \"e2e_id\":\"$e2e\",\"conta_pagador\":\"carteira:ana\",
        \"chave_recebedor\":\"joao@techpix.com.br\",\"valor_centavos\":100}" || true
    ) &
  done
  wait
  local depois; depois=$(contador)
  local dt; dt=$(python3 -c "import time; print(f'{time.time()-$t0:.2f}')")
  echo "  ${N} pagamentos em ${dt}s · colisoes de serializacao (retries do SSI): $((depois-antes))"
}

titulo "RODADA 1 — fila unica (1 balde): a Fratura 1 do dia 5"
curl -fsS -X POST "$API/v1/defesas" -d '{"baldes_conta_quente":1}' >/dev/null
rajada
nota "cada colisao e uma transacao abortada pelo SSI e refeita: latencia comida pelo PROPRIO sistema"
pausa

titulo "RODADA 2 — a conta quente em 8 baldes (§6, caminho 1)"
curl -fsS -X POST "$API/v1/defesas" -d '{"baldes_conta_quente":8}' >/dev/null
rajada

passo "o preco da leitura: o saldo agregado agora e uma soma"
curl -fsS "$API/v1/ledger/conta-quente" | python3 -c "
import sys, json
d = json.load(sys.stdin)
print(f\"  saldo agregado: {d['saldo_agregado']}\")
for code, cents in sorted(d['baldes'].items()):
    print(f'    {code:22s} {cents/100:12.2f}')"

titulo "Leitura"
nota "a decisao de consistencia forte (ADR-001) NAO mudou — mudou a implementacao dela"
nota "escrita rapida, leitura mais cara: a troca classica, agora explicita no plano de contas"
nota ""
nota "repare que as colisoes CAIRAM mas nao zeraram: os 12 Pix debitam a MESMA carteira (ana)."
nota "A carteira do pagador e o proximo ponto quente — exatamente a licao da §6: antes de"
nota "particionar, MECAM a distribuicao das chaves. (A linha 'Revisao' do ADR-004 ja esperava por isso.)"
