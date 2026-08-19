#!/usr/bin/env bash
# Aula 2 · §3 — O DIA 5, duas vezes.
#
# Rodada 1: defesas desligadas, retry imediato. O degrau chega, o pool passa
#           do cotovelo, timeouts viram retries, retries viram carga: o sistema
#           se ataca (retry storm).
# Rodada 2: load shedding + retry budget ligados, cliente com backoff+jitter.
#           O sistema recusa parte do tráfego EXPLICITAMENTE — e os que entram
#           continuam rápidos. Recusar tráfego é proteger tráfego.
set -euo pipefail
cd "$(dirname "$0")"; . ./_lib.sh
exige_api

DUR=${DUR:-40}
DEGRAU=${DEGRAU:-12}
RPS=${RPS:-12}

rodada() { # $1 = retry policy, $2 = rótulo
  passo "disparando o degrau: ${RPS} rps → $((RPS*3)) rps no segundo ${DEGRAU} (retry: $1)"
  curl -fsS -X POST "$API/v1/loadgen/parar" >/dev/null || true
  curl -fsS -X POST "$API/v1/loadgen/iniciar" -d "{
    \"duracao_s\": $DUR, \"rps_base\": $RPS, \"fator_degrau\": 3,
    \"degrau_em_s\": $DEGRAU, \"retry\": \"$1\", \"timeout_ms\": 1500, \"mix_leitura_pct\": 50
  }" >/dev/null

  for _ in $(seq $((DUR+3))); do
    sleep 1
    rodando=$(curl -fsS "$API/v1/loadgen" | json "d['rodando']")
    [ "$rodando" = "False" ] && break
  done

  curl -fsS "$API/v1/loadgen" | python3 -c "
import sys, json
d = json.load(sys.stdin)
s = d['serie']; deg = d['cenario']['degrau_em_s']
antes  = [p for p in s if p['t'] <  deg and p['enviado'] > 0]
depois = [p for p in s if p['t'] >= deg and p['enviado'] > 0]
def resumo(fase, ps):
    if not ps: return
    ofe = sum(p['oferecido'] for p in ps); env = sum(p['enviado'] for p in ps)
    err = sum(p['recusado']+p['sobrecarga']+p['timeout'] for p in ps)
    shed = sum(p['sobrecarga'] for p in ps)
    p99 = max(p['p99_ms'] for p in ps)
    ampl = env/ofe if ofe else 1
    print(f'  {fase:12s} demanda={ofe:5d}  no fio={env:5d}  amplificacao={ampl:4.2f}x  '
          f'recusas/erros={err:4d} (sobrecarga explicita: {shed})  pior p99={p99:7.0f} ms')
resumo('antes', antes); resumo('depois ($2)', depois)
print(f\"  intencoes que o cliente abandonou: {d['intencoes_desistidas']}\")"
}

titulo "RODADA 1 — o incidente (defesas OFF, retry imediato)"
curl -fsS -X POST "$API/v1/defesas" -d '{"shedding":false,"retry_budget":false,"bulkhead":false,"baldes_conta_quente":1}' >/dev/null
rodada "imediato" "sem defesas"
nota "amplificacao > 1 = o trafego no fio e a demanda MAIS os retries que o proprio sistema causou"
pausa

titulo "RODADA 2 — as defesas da §3.3 (shedding + retry budget + backoff/jitter)"
curl -fsS -X POST "$API/v1/defesas" -d '{"shedding":true,"retry_budget":true}' >/dev/null
ok "load shedding LIGADO (capacidade simultanea limitada, excesso recebe 503 imediato)"
ok "retry budget LIGADO (retries acima de ~10% do trafego recebem 429)"
rodada "backoff_jitter" "com defesas"

titulo "Leitura"
nota "1) na rodada 1, depois do degrau, 'no fio' descola da demanda: retry storm"
nota "2) na rodada 2 aparecem recusas EXPLICITAS (503/429) — e o p99 de quem entrou fica menor"
nota "3) a idempotencia (Aula 1) impediu cobranca dupla nas duas rodadas; disponibilidade e outro problema"
nota "acompanhe ao vivo no painel: $API/#dia5 e a curva em $API/#filas"
