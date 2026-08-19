// Aula 2 · §7 — Teste de DEGRAU com k6 (https://k6.io).
//
// A dica que a maioria erra: um teste que sobe o trafego suavemente ate o alvo
// NAO reproduz o dia 5. O degrau salta de 30% para 300% de uma vez — e e o
// salto que expoe pool, autoscaling lento e retry storm.
// Teste suave mede capacidade; teste de degrau mede sobrevivencia.
//
// Rodar:  k6 run scripts/k6_degrau.js          (com `make up` de pe)
// O loadgen embutido (POST /v1/loadgen/iniciar) faz o mesmo sem instalar nada;
// este script existe para mostrar a ferramenta de industria equivalente.
import http from 'k6/http';
import { check, sleep } from 'k6';

const API = __ENV.API || 'http://localhost:8080';

export const options = {
  scenarios: {
    degrau: {
      executor: 'ramping-arrival-rate',
      startRate: 10, timeUnit: '1s',
      preAllocatedVUs: 200,
      stages: [
        { duration: '15s', target: 10 }, // manha normal do dia 5
        { duration: '1s', target: 30 },  // salario caiu: 3x SEM rampa
        { duration: '25s', target: 30 },
        { duration: '1s', target: 10 },
        { duration: '10s', target: 10 }, // o pico passou — quanto sobrou de fila?
      ],
    },
  },
  thresholds: {
    // A fitness function do game day: se o p99 estourar o alvo, o teste FALHA
    // — e o pipeline que o rodou bloqueia o deploy. §2, fitness disparada.
    http_req_duration: ['p(99)<8000'],
    checks: ['rate>0.5'],
  },
};

export default function () {
  if (Math.random() < 0.5) {
    const r = http.get(`${API}/v1/contas/carteira:ana/saldo`);
    check(r, { 'leitura ok': (x) => x.status === 200 });
    return;
  }
  const e2e = http.post(`${API}/v1/pix/e2e`).json('e2e_id');
  const r = http.post(`${API}/v1/pix/pagamentos`, JSON.stringify({
    e2e_id: e2e, conta_pagador: 'carteira:ana',
    chave_recebedor: 'joao@techpix.com.br', valor_centavos: 1, descricao: 'k6 degrau',
  }), { headers: { 'Content-Type': 'application/json' } });
  // 503/429 explicitos sao as DEFESAS trabalhando — nao contam como quebra.
  check(r, { 'pagamento ok ou recusa explicita': (x) => [200, 201, 202, 429, 503].includes(x.status) });
  sleep(0.05);
}
