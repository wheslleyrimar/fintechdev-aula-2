#!/usr/bin/env bash
# Aula 2 · §5.5 — Reconciliacao ledger × Conta PI, por E2E ID.
#
# O SPI vira buraco negro: LIQUIDA (final, irrevogavel) e nao responde.
# O extrato da Conta PI sabe; nosso livro (ainda) nao. A reconciliacao enxerga
# a diferenca — e acompanha ate os dois livros convergirem.
set -euo pipefail
cd "$(dirname "$0")"; . ./_lib.sh
exige_api

resumo() {
  curl -sS "$API/v1/reconciliacao" | python3 -c "
import sys, json
d = json.load(sys.stdin)
u = d['ultimo_ciclo']
print(f\"  bateu={u.get('bateu',0)}  em_transito={u.get('em_transito',0)}  \"
      f\"so_nosso={u.get('so_nosso',0)}  SO_BACEN={u.get('so_bacen',0)}  valor_difere={u.get('valor_divergente',0)}\")
for dv in d['divergencias_recentes'][:5]:
    print(f\"    [{dv['status']:9s}] {dv['tipo']:16s} e2e=...{dv['e2e_id'][-11:]}  {dv.get('resolucao') or dv['detalhe']}\")"
}

titulo "O SPI vira BURACO NEGRO (liquida e engole a resposta)"
curl -fsS -X POST "$BACEN/admin/config" -d '{"spi_taxa_buraco_negro": 1.0}' >/dev/null
ok "spi_taxa_buraco_negro = 1.0"

passo "pagando 1 Pix no escuro (a resposta vai demorar o timeout inteiro, ~8s)"
e2e=$(curl -fsS -X POST "$API/v1/pix/e2e" | json "d['e2e_id']")
status=$(curl -sS -o /dev/null -w "%{http_code}" -X POST "$API/v1/pix/pagamentos" -d "{
  \"e2e_id\":\"$e2e\",\"conta_pagador\":\"carteira:ana\",
  \"chave_recebedor\":\"joao@techpix.com.br\",\"valor_centavos\":4200}")
nota "HTTP $status — desfecho DESCONHECIDO: o pagamento ficou RESERVED (E2E ...${e2e: -11})"

passo "os dois livros, agora"
nosso=$(curl -sS "$API/v1/pix/pagamentos/$e2e" | json "d['status']")
echo "  nosso livro : $nosso"
bacen_tem=$(curl -sS "$BACEN/spi/v1/conta-pi/extrato" | python3 -c "
import sys, json
d = json.load(sys.stdin)
print('LIQUIDADO' if any(m['e2e_id'] == '$e2e' for m in d['movimentos']) else 'ausente')")
echo "  Conta PI    : $bacen_tem"
falha "dinheiro se moveu em moeda de banco central e o nosso livro nao sabe"

passo "a reconciliacao ledger × Conta PI ve a diferenca"
curl -fsS -X POST "$API/v1/reconciliacao/executar" >/dev/null
resumo
nota "dentro da janela tecnica e 'em transito'; se persistir, abre SO_BACEN — alarme, gente olhando AGORA"

passo "fechando o buraco e deixando a reconciliacao de pendentes (Aula 1) completar o registro"
curl -fsS -X POST "$BACEN/admin/config" -d '{"spi_taxa_buraco_negro": 0}' >/dev/null
nota "aguardando ~12s (RECONCILER_AFTER_S=10) ..."
sleep 12
nosso=$(curl -sS "$API/v1/pix/pagamentos/$e2e" | json "d['status']")
ok "nosso livro agora: $nosso"
curl -fsS -X POST "$API/v1/reconciliacao/executar" >/dev/null
resumo

titulo "Leitura"
nota "duas fontes independentes + uma chave que costura tudo (E2E ID) = o sistema que salva"
nota "quando todos os outros falharem em silencio. Divergencia abre INVESTIGACAO, nunca correcao automatica;"
nota "a correcao, quando existir, entra como lancamento NOVO. O passado nao se edita."
