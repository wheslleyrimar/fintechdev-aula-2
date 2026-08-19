#!/usr/bin/env bash
# Aula 2 · §5.3 — Outbox Pattern vs escrita dupla, com evento perdido AO VIVO.
#
# Modo transacional: fato e evento nascem na MESMA transacao — nada se perde.
# Modo escrita_dupla: o evento e "publicado depois do commit"... e as vezes o
# depois nunca chega. O extrato para de saber de lancamentos que EXISTEM.
set -euo pipefail
cd "$(dirname "$0")"; . ./_lib.sh
exige_api

pagar() {
  e2e=$(curl -fsS -X POST "$API/v1/pix/e2e" | json "d['e2e_id']")
  curl -fsS -o /dev/null -X POST "$API/v1/pix/pagamentos" -d "{
    \"e2e_id\":\"$e2e\",\"conta_pagador\":\"carteira:ana\",
    \"chave_recebedor\":\"joao@techpix.com.br\",\"valor_centavos\":100}"
  echo "$e2e"
}

fitness_perda() {
  curl -sS "$API/v1/fitness/aula2" | python3 -c "
import sys, json
d = json.load(sys.stdin)
for c in d['checks']:
    if c['nome'] == 'projecao_sem_perda':
        selo = 'OK ' if c['aprovado'] else 'FALHOU'
        print(f\"  [{selo}] {c['nome']}: {c['detalhe']}\")"
}

titulo "MODO TRANSACIONAL — o padrao"
curl -fsS -X POST "$API/v1/defesas" -d '{"outbox_modo":"transacional"}' >/dev/null
passo "pagando 1 Pix e seguindo o evento"
e2e=$(pagar)
ok "pago (E2E ...${e2e: -11})"
sleep 1.5
curl -fsS "$API/v1/outbox" | python3 -c "
import sys, json
d = json.load(sys.stdin)
print(f\"  outbox: {d['publicados']} publicados, {d['pendentes']} pendentes, lag {d['mais_antigo_ms']:.0f} ms\")
print(f\"  consumidores: {', '.join(d['consumidores'])}\")"
fitness_perda
pausa

titulo "MODO ESCRITA DUPLA — o bug (30% dos eventos se perdem)"
curl -fsS -X POST "$API/v1/defesas" -d '{"outbox_modo":"escrita_dupla","escrita_dupla_perda":0.3}' >/dev/null
passo "pagando 10 Pix — cada um grava o fato e 'publica depois'"
for _ in $(seq 10); do pagar >/dev/null; done
ok "10 fatos no ledger"
nota "esperando 7s (mais que a tolerancia de 5s da fitness function)..."
sleep 7
fitness_perda
nota "lancamentos EXISTEM no ledger e NUNCA chegarao ao extrato: inconsistencia silenciosa"
nota "no painel ($API/#outbox), o saldo eventual de carteira:ana descolou do forte — e nao volta"
pausa

titulo "DE VOLTA AO TRANSACIONAL"
curl -fsS -X POST "$API/v1/defesas" -d '{"outbox_modo":"transacional"}' >/dev/null
ok "fato + evento atomicos de novo"
nota "os lancamentos orfaos ficam como cicatriz da demo: read model se reconstroi do log, e o log esta integro"
nota "a licao: nao e 'tome cuidado ao publicar' — e 'torne o estado intermediario IMPOSSIVEL por construcao'"
