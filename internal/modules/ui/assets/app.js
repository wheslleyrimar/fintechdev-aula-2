/* ===========================================================================
   Painel da Aula 2 — TechPix depois do dia 5
   Vanilla JS, zero dependência. O painel é só mais um cliente da API pública:
   ele não tem atalho nenhum para dentro do sistema.
   =========================================================================== */

const API = location.origin;
let BACEN = 'http://localhost:9090';

/* ── utilidades ─────────────────────────────────────────── */
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];

function el(tag, attrs = {}, ...filhos) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === 'class') n.className = v;
    else if (k === 'html') n.innerHTML = v;
    else if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else if (v !== null && v !== undefined) n.setAttribute(k, v);
  }
  for (const f of filhos.flat()) {
    if (f === null || f === undefined || f === false) continue;
    n.append(f.nodeType ? f : document.createTextNode(String(f)));
  }
  return n;
}

const brl = (c) => (c / 100).toLocaleString('pt-BR', { style: 'currency', currency: 'BRL' });
const ms = (v) => (v >= 1000 ? (v / 1000).toFixed(2) + 's' : Math.round(v) + 'ms');
const pct = (v) => (v * 100).toFixed(1) + '%';

async function pedir(url, opcoes = {}) {
  const t0 = performance.now();
  try {
    const r = await fetch(url, {
      ...opcoes,
      headers: { 'Content-Type': 'application/json', ...(opcoes.headers || {}) },
    });
    const texto = await r.text();
    let corpo = null;
    try { corpo = texto ? JSON.parse(texto) : null; } catch { corpo = { bruto: texto }; }
    return { ok: r.ok, status: r.status, corpo, ms: performance.now() - t0 };
  } catch (e) {
    return { ok: false, status: 0, corpo: { erro: { mensagem: String(e) } }, ms: performance.now() - t0 };
  }
}

const api = {
  get: (p) => pedir(API + p),
  post: (p, corpo) => pedir(API + p, { method: 'POST', body: JSON.stringify(corpo || {}) }),
};
const bacen = {
  get: (p) => pedir(BACEN + p),
  post: (p, corpo) => pedir(BACEN + p, { method: 'POST', body: JSON.stringify(corpo || {}) }),
};

function brinde(msg, tipo = '') {
  const n = el('div', { class: 'brinde-item ' + tipo }, msg);
  $('#brinde').append(n);
  setTimeout(() => { n.style.opacity = '0'; setTimeout(() => n.remove(), 300); }, 4600);
}

function kpi(rot, val, classe = '') {
  return el('div', { class: 'kpi' },
    el('div', { class: 'kpi-rot' }, rot),
    el('div', { class: 'kpi-val ' + classe }, val));
}

function trocar(alvo, ...conteudo) {
  const n = typeof alvo === 'string' ? $(alvo) : alvo;
  if (!n) return;
  n.replaceChildren(...conteudo.flat().filter(Boolean));
}

function checkItem(c) {
  return el('div', { class: 'check-item' },
    el('div', { class: 'check-selo ' + (c.aprovado ? 'ok' : 'falhou') }, c.aprovado ? '✓' : '✗'),
    el('div', {},
      el('div', { class: 'check-nome' }, c.nome),
      el('div', { class: 'check-inv' }, c.invariante),
      el('div', { class: 'check-det' }, c.detalhe)));
}

function checkMini(ok, texto) {
  return el('div', { class: 'check-mini' },
    el('b', { style: `color:var(--${ok ? 'ok' : 'perigo'})` }, ok ? '✓' : '✗'), texto);
}

async function novoE2E() {
  const r = await api.post('/v1/pix/e2e');
  return r.corpo?.e2e_id;
}

async function pagarPix(valorCentavos = 100, chave = 'joao@techpix.com.br') {
  const e2e = await novoE2E();
  if (!e2e) return { ok: false, corpo: { erro: { mensagem: 'sem E2E' } } };
  return api.post('/v1/pix/pagamentos', {
    e2e_id: e2e, conta_pagador: 'carteira:ana',
    chave_recebedor: chave, valor_centavos: valorCentavos, descricao: 'painel aula 2',
  });
}

/* ── defesas (alavancas de runtime) ─────────────────────── */
async function defesas() { return (await api.get('/v1/defesas')).corpo; }
async function mudarDefesa(m) {
  const r = await api.post('/v1/defesas', m);
  if (r.ok) sincronizarControles(r.corpo.alavancas);
  return r;
}

// Todos os controles espelhados (dia5 e outras abas) ficam coerentes entre si.
function sincronizarControles(a) {
  if (!a) return;
  const set = (id, v) => { const n = $(id); if (n) n.checked = v; };
  const val = (id, v) => { const n = $(id); if (n && document.activeElement !== n) n.value = v; };
  set('#d5-shed', a.shedding); set('#d5-budget', a.retry_budget); set('#d5-bulk', a.bulkhead);
  set('#fr-bulk', a.bulkhead);
  val('#d5-cap', a.max_in_flight);
  val('#d5-baldes', a.baldes_conta_quente); trocar('#d5-baldes-v', String(a.baldes_conta_quente));
  val('#fr-baldes', a.baldes_conta_quente); trocar('#fr-baldes-v', String(a.baldes_conta_quente));
  val('#pt-baldes', a.baldes_conta_quente); trocar('#pt-baldes-v', String(a.baldes_conta_quente));
  val('#ob-strangler', a.strangler_pct); trocar('#ob-strangler-v', a.strangler_pct + '%');
}

/* ── gráficos (canvas cru) ──────────────────────────────── */
function prepararCanvas(cv) {
  const dpr = window.devicePixelRatio || 1;
  const w = cv.clientWidth, h = cv.clientHeight || parseInt(cv.getAttribute('height') || 200);
  cv.width = w * dpr; cv.height = h * dpr;
  const ctx = cv.getContext('2d');
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, w, h);
  return { ctx, w, h };
}

const COR = {
  forte: '#4da3ff', eventual: '#b98cff', ok: '#2ee6a8',
  aviso: '#ffc44d', perigo: '#ff6b6b', grade: 'rgba(159,176,195,.12)', texto: '#6b7d91',
};

// Linhas em série temporal. series: [{dados:[num], cor, largura}], max comum.
function grafLinhas(cv, series, opts = {}) {
  const { ctx, w, h } = prepararCanvas(cv);
  const M = { esq: 34, dir: 8, topo: 8, baixo: 18 };
  const gw = w - M.esq - M.dir, gh = h - M.topo - M.baixo;

  const max = opts.max || Math.max(1, ...series.flatMap((s) => s.dados)) * 1.15;
  const n = Math.max(2, opts.n || Math.max(...series.map((s) => s.dados.length)));

  ctx.strokeStyle = COR.grade; ctx.fillStyle = COR.texto; ctx.font = '10px ui-monospace,monospace';
  for (let i = 0; i <= 4; i++) {
    const y = M.topo + (gh * i) / 4;
    ctx.beginPath(); ctx.moveTo(M.esq, y); ctx.lineTo(w - M.dir, y); ctx.stroke();
    ctx.fillText(opts.rotY ? opts.rotY(max * (1 - i / 4)) : Math.round(max * (1 - i / 4)), 2, y + 3);
  }
  if (opts.marcaX != null && opts.marcaX < n) {
    const x = M.esq + (gw * opts.marcaX) / (n - 1);
    ctx.strokeStyle = COR.aviso; ctx.setLineDash([5, 4]);
    ctx.beginPath(); ctx.moveTo(x, M.topo); ctx.lineTo(x, h - M.baixo); ctx.stroke();
    ctx.setLineDash([]);
    ctx.fillStyle = COR.aviso; ctx.fillText(opts.marcaXRot || 'degrau', x + 3, M.topo + 10);
  }

  for (const s of series) {
    if (!s.dados.length) continue;
    ctx.strokeStyle = s.cor; ctx.lineWidth = s.largura || 2; ctx.beginPath();
    s.dados.forEach((v, i) => {
      const x = M.esq + (gw * i) / (n - 1);
      const y = M.topo + gh * (1 - Math.min(v, max) / max);
      i === 0 ? ctx.moveTo(x, y) : ctx.lineTo(x, y);
    });
    ctx.stroke();
  }
  ctx.lineWidth = 1;
}

// A curva ρ/(1−ρ) com o marcador "você está aqui".
function grafCurvaFilas(cv, rhoAtual) {
  const { ctx, w, h } = prepararCanvas(cv);
  const M = { esq: 36, dir: 12, topo: 10, baixo: 24 };
  const gw = w - M.esq - M.dir, gh = h - M.topo - M.baixo;
  const maxY = 20; // fator de espera até 20 (95% => 19)
  const X = (rho) => M.esq + gw * rho;
  const Y = (f) => M.topo + gh * (1 - Math.min(f, maxY) / maxY);

  // zonas
  ctx.fillStyle = 'rgba(46,230,168,.06)'; ctx.fillRect(X(0), M.topo, X(0.7) - X(0), gh);
  ctx.fillStyle = 'rgba(255,196,77,.07)'; ctx.fillRect(X(0.7), M.topo, X(0.8) - X(0.7), gh);
  ctx.fillStyle = 'rgba(255,107,107,.08)'; ctx.fillRect(X(0.8), M.topo, X(1) - X(0.8), gh);

  ctx.strokeStyle = COR.grade; ctx.fillStyle = COR.texto; ctx.font = '10px ui-monospace,monospace';
  for (const rho of [0, 0.5, 0.7, 0.8, 0.9, 0.95]) {
    ctx.fillText(Math.round(rho * 100) + '%', X(rho) - 8, h - 8);
  }
  for (const f of [1, 5, 10, 19]) {
    ctx.fillText(String(f), 6, Y(f) + 3);
    ctx.beginPath(); ctx.moveTo(M.esq, Y(f)); ctx.lineTo(w - M.dir, Y(f)); ctx.stroke();
  }

  // regra dos 70%
  ctx.strokeStyle = COR.aviso; ctx.setLineDash([6, 4]);
  ctx.beginPath(); ctx.moveTo(X(0.7), M.topo); ctx.lineTo(X(0.7), h - M.baixo); ctx.stroke();
  ctx.setLineDash([]);

  // a curva
  ctx.strokeStyle = COR.forte; ctx.lineWidth = 2.5; ctx.beginPath();
  for (let rho = 0; rho <= 0.955; rho += 0.005) {
    const f = rho / (1 - rho);
    rho === 0 ? ctx.moveTo(X(rho), Y(f)) : ctx.lineTo(X(rho), Y(f));
  }
  ctx.stroke(); ctx.lineWidth = 1;

  // o TechPix agora
  if (rhoAtual != null) {
    const rho = Math.min(rhoAtual, 0.95);
    const f = rho / (1 - rho);
    ctx.fillStyle = COR.perigo;
    ctx.beginPath(); ctx.arc(X(rho), Y(f), 6, 0, Math.PI * 2); ctx.fill();
    ctx.font = 'bold 11px ui-monospace,monospace';
    ctx.fillText('ρ=' + Math.round(rhoAtual * 100) + '%', X(rho) + 10, Y(f) - 6);
  }
}

// Barras por partição, para o simulador da §6.
function grafParticoes(cv, particoes) {
  const { ctx, w, h } = prepararCanvas(cv);
  const M = { esq: 34, dir: 8, topo: 10, baixo: 20 };
  const gw = w - M.esq - M.dir, gh = h - M.topo - M.baixo;
  const maxY = Math.max(1.1, ...particoes.map((p) => p.utilizacao)) * 1.05;

  ctx.strokeStyle = COR.grade; ctx.fillStyle = COR.texto; ctx.font = '10px ui-monospace,monospace';
  for (const m of [0.5, 0.7, 1.0]) {
    const y = M.topo + gh * (1 - m / maxY);
    ctx.beginPath(); ctx.moveTo(M.esq, y); ctx.lineTo(w - M.dir, y); ctx.stroke();
    ctx.fillText(Math.round(m * 100) + '%', 2, y + 3);
  }
  const y100 = M.topo + gh * (1 - 1 / maxY);
  ctx.strokeStyle = COR.perigo; ctx.setLineDash([5, 4]);
  ctx.beginPath(); ctx.moveTo(M.esq, y100); ctx.lineTo(w - M.dir, y100); ctx.stroke();
  ctx.setLineDash([]);

  const bw = Math.min(48, (gw / particoes.length) * 0.7);
  particoes.forEach((p, i) => {
    const x = M.esq + (gw * (i + 0.5)) / particoes.length - bw / 2;
    const bh = gh * (Math.min(p.utilizacao, maxY) / maxY);
    ctx.fillStyle = p.utilizacao >= 1 ? COR.perigo : p.utilizacao >= 0.8 ? COR.aviso : p.quente ? COR.eventual : COR.forte;
    ctx.fillRect(x, M.topo + gh - bh, bw, bh);
    if (particoes.length <= 16) {
      ctx.fillStyle = COR.texto;
      ctx.fillText(p.quente ? '🔥' + i : String(i), x + bw / 2 - 6, h - 6);
    }
  });
}

/* ── navegação ──────────────────────────────────────────── */
let SECAO_ATUAL = null;
let TIMER = null;

function irPara(nome) {
  if (!SECOES[nome]) nome = 'visao';
  SECAO_ATUAL = nome;
  $$('#nav a').forEach((a) => a.classList.toggle('ativo', a.dataset.secao === nome));
  $$('.secao').forEach((s) => s.classList.toggle('ativa', s.id === 'secao-' + nome));

  clearInterval(TIMER);
  const s = SECOES[nome];
  if (s.montar && !s.montada) { s.montar(); s.montada = true; }
  if (s.atualizar) { s.atualizar(); TIMER = setInterval(s.atualizar, s.intervalo || 2000); }
}

/* ═════════════════════ VISÃO GERAL ═════════════════════ */
const secVisao = {
  montar() {
    $('#btn-visao-saldo').addEventListener('click', secVisao.consultarSaldos);
  },
  async atualizar() {
    const [d, f, o, contas] = await Promise.all([
      api.get('/v1/defesas'), api.get('/v1/filas'), api.get('/v1/outbox'), api.get('/v1/contas'),
    ]);

    if (d.ok) {
      const a = d.corpo.alavancas;
      sincronizarControles(a);
      trocar('#visao-alavancas',
        checkMini(a.shedding, `load shedding ${a.shedding ? 'LIGADO' : 'desligado'} (cap. ${a.max_in_flight})`),
        checkMini(a.retry_budget, `retry budget ${a.retry_budget ? 'LIGADO' : 'desligado'} (${a.retry_budget_pct}%)`),
        checkMini(a.bulkhead, `bulkhead DICT ${a.bulkhead ? 'LIGADO' : 'desligado'} (${a.bulkhead_size} slots)`),
        checkMini(a.baldes_conta_quente > 1, `conta quente em ${a.baldes_conta_quente} balde(s)`),
        checkMini(a.outbox_modo === 'transacional', `outbox: ${a.outbox_modo}`),
        checkMini(true, `strangler: ${a.strangler_pct}% na rota nova`));
      trocar('#config-resumo',
        `shed ${a.shedding ? 'on' : 'off'} · budget ${a.retry_budget ? 'on' : 'off'} · bulk ${a.bulkhead ? 'on' : 'off'} · ${a.baldes_conta_quente} balde(s)`);
    }
    if (f.ok) {
      const u = f.corpo.utilizacao;
      const cls = u.rho_5s >= 0.8 ? 'perigo' : u.rho_5s >= 0.7 ? 'aviso' : 'ok';
      trocar('#visao-fila',
        kpi('ρ (5s)', pct(u.rho_5s), cls),
        kpi('fator de espera', String(u.fator_espera), cls),
        kpi('conexões', `${f.corpo.pool.ocupadas_agora}/${f.corpo.pool.max_conexoes}`));
    }
    if (o.ok) {
      trocar('#visao-outbox',
        kpi('pendentes', String(o.corpo.pendentes), o.corpo.pendentes > 50 ? 'aviso' : ''),
        kpi('publicados', String(o.corpo.publicados)),
        kpi('lag', ms(o.corpo.mais_antigo_ms), o.corpo.mais_antigo_ms > 5000 ? 'perigo' : ''));
    }
    if (contas.ok) {
      const sel = $('#visao-conta');
      if (sel && !sel.options.length) {
        sel.replaceChildren(...(contas.corpo.clientes || []).map((c) =>
          el('option', { value: c.conta }, `${c.conta} — ${c.titular} (${c.saldo})`)));
      }
    }
    const ping = await api.get('/healthz');
    const p = $('#status-api');
    p.textContent = ping.ok ? 'API ok' : 'API fora';
    p.className = 'pill ' + (ping.ok ? 'ok' : 'ruim');
    const pb = await bacen.get('/healthz');
    const b = $('#status-bacen');
    b.textContent = pb.ok ? 'BACEN sim ok' : 'BACEN fora';
    b.className = 'pill ' + (pb.ok ? 'ok' : 'ruim');
  },
  async consultarSaldos() {
    const conta = $('#visao-conta').value || 'carteira:ana';
    const r = await api.get(`/v1/contas/${conta}/saldo`);
    if (!r.ok) return brinde('falha ao consultar saldo', 'erro');
    const c = r.corpo;
    const bloco = (rot, valor, extra, cor) => el('div', { class: 'contraste' },
      el('span', { class: 'contraste-rot' }, rot),
      el('span', { class: 'contraste-val forte', style: `color:var(--${cor})` }, valor),
      el('span', { class: 'mini' }, extra));
    trocar('#visao-saldos',
      bloco('FORTE — autoriza pagamento', c.forte.saldo, 'SUM sobre o log, SERIALIZABLE', 'forte'),
      bloco('EVENTUAL — extrato', c.eventual.saldo,
        `projeção por evento · ${ms(c.eventual.ms_desde_ultima_projecao)} desde a última`, 'eventual'),
      bloco('CACHE — o app lê aqui', c.cache.saldo,
        `${c.cache.hit ? 'hit' : 'miss (aqueceu)'} · ${c.cache.latencia_us.toFixed(0)} µs`, 'ok'));
  },
};

/* ═════════════════════ O DIA 5 ═════════════════════ */
const secDia5 = {
  montar() {
    $('#btn-d5-iniciar').addEventListener('click', secDia5.iniciar);
    $('#btn-d5-parar').addEventListener('click', () => api.post('/v1/loadgen/parar'));
    $('#d5-shed').addEventListener('change', (e) => mudarDefesa({ shedding: e.target.checked }));
    $('#d5-budget').addEventListener('change', (e) => mudarDefesa({ retry_budget: e.target.checked }));
    $('#d5-bulk').addEventListener('change', (e) => mudarDefesa({ bulkhead: e.target.checked }));
    $('#d5-cap').addEventListener('change', (e) => mudarDefesa({ max_in_flight: +e.target.value }));
    $('#d5-baldes').addEventListener('input', (e) => {
      trocar('#d5-baldes-v', e.target.value);
      mudarDefesa({ baldes_conta_quente: +e.target.value });
    });
  },
  async iniciar() {
    const r = await api.post('/v1/loadgen/iniciar', {
      duracao_s: +$('#d5-dur').value, rps_base: +$('#d5-rps').value,
      fator_degrau: +$('#d5-fator').value, degrau_em_s: +$('#d5-degrau').value,
      retry: $('#d5-retry').value, timeout_ms: +$('#d5-timeout').value, mix_leitura_pct: 50,
    });
    if (!r.ok) brinde(r.corpo?.erro?.mensagem || 'falha ao iniciar', 'erro');
    else brinde('dia 5 em curso — acompanhe o degrau', 'ok');
  },
  intervalo: 1000,
  async atualizar() {
    const [lg, fl, df] = await Promise.all([
      api.get('/v1/loadgen'), api.get('/v1/filas'), api.get('/v1/defesas'),
    ]);
    if (lg.ok) {
      const { rodando, cenario, serie, decorrido_s, intencoes_desistidas } = lg.corpo;
      trocar('#d5-status', rodando
        ? `rodando: ${decorrido_s}s / ${cenario.duracao_s}s · retry=${cenario.retry} · desistências=${intencoes_desistidas}`
        : `parado · última rodada: retry=${cenario?.retry || '—'} · desistências=${intencoes_desistidas || 0}`);

      const s = serie || [];
      grafLinhas($('#d5-grafico-rps'), [
        { dados: s.map((p) => p.oferecido), cor: COR.forte, largura: 2.5 },
        { dados: s.map((p) => p.enviado), cor: COR.aviso, largura: 2 },
        { dados: s.map((p) => p.recusado + p.sobrecarga + p.timeout), cor: COR.perigo, largura: 1.5 },
      ], { n: cenario?.duracao_s || 60, marcaX: cenario?.degrau_em_s, marcaXRot: 'o degrau' });

      const maxLat = Math.max(500, ...s.map((p) => p.p99_ms)) * 1.15;
      grafLinhas($('#d5-grafico-lat'), [
        { dados: s.map((p) => p.p99_ms), cor: COR.eventual, largura: 2.5 },
      ], { n: cenario?.duracao_s || 60, max: maxLat, marcaX: cenario?.degrau_em_s, rotY: (v) => ms(v) });
    }
    if (fl.ok) {
      const u = fl.corpo.utilizacao;
      trocar('#d5-leitura',
        `pool agora: ρ=${pct(u.rho_5s)} → fator de espera ${u.fator_espera} — ${u.zona}`);
    }
    if (df.ok) {
      const g = df.corpo.guarda;
      trocar('#d5-guarda',
        kpi('em voo', `${g.em_voo}/${g.capacidade}`, g.em_voo >= g.capacidade ? 'perigo' : ''),
        kpi('pico', String(g.pico_em_voo)),
        kpi('recusas shedding', String(g.recusas_shedding), g.recusas_shedding > 0 ? 'aviso' : ''),
        kpi('retries na janela', `${g.retries_na_janela}/${g.trafego_na_janela}`),
        kpi('share de retries', g.share_retries_pct.toFixed(1) + '%',
          g.share_retries_pct > g.retry_budget_pct ? 'perigo' : ''),
        kpi('recusas budget', String(g.recusas_retry_budget), g.recusas_retry_budget > 0 ? 'aviso' : ''));
      sincronizarControles(df.corpo.alavancas);
    }
  },
};

/* ═════════════════════ CURVA DE FILAS ═════════════════════ */
const secFilas = {
  intervalo: 1500,
  async atualizar() {
    const r = await api.get('/v1/filas');
    if (!r.ok) return;
    const { pool, utilizacao, curva_mm1 } = r.corpo;

    grafCurvaFilas($('#fl-curva'), utilizacao.rho_5s);

    const cls = utilizacao.rho_5s >= 0.8 ? 'perigo' : utilizacao.rho_5s >= 0.7 ? 'aviso' : 'ok';
    trocar('#fl-kpis',
      kpi('ρ agora (5s)', pct(utilizacao.rho_5s), cls),
      kpi('ρ (30s)', pct(utilizacao.rho_30s)),
      kpi('fator de espera', String(utilizacao.fator_espera), cls),
      kpi('conexões', `${pool.ocupadas_agora}/${pool.max_conexoes}`),
      kpi('esperaram na fila', String(pool.aquisicoes_que_esperaram),
        pool.aquisicoes_que_esperaram > 0 ? 'aviso' : ''));

    const t = $('#fl-tabela');
    t.replaceChildren(
      el('thead', {}, el('tr', {},
        el('th', {}, 'utilização ρ'), el('th', {}, 'fator ρ/(1−ρ)'), el('th', {}, 'leitura'))),
      el('tbody', {}, curva_mm1.map((l) => {
        const aqui = Math.abs(l.utilizacao - utilizacao.rho_5s) < 0.05;
        return el('tr', { class: aqui ? 'destaque-linha' : '' },
          el('td', { class: 'num' }, Math.round(l.utilizacao * 100) + '%'),
          el('td', { class: 'num' }, String(l.fator_espera)),
          el('td', {}, l.leitura + (aqui ? '  ← você está aqui' : '')));
      })));
  },
};

/* ═════════════════════ FRATURAS ═════════════════════ */
const secFraturas = {
  montar() {
    $('#fr-baldes').addEventListener('input', (e) => {
      trocar('#fr-baldes-v', e.target.value);
      mudarDefesa({ baldes_conta_quente: +e.target.value });
    });
    $('#btn-fr-contencao').addEventListener('click', secFraturas.rajada);
    $('#btn-fr-dict-lento').addEventListener('click', async () => {
      await bacen.post('/admin/config', { dict_p99_ms: 5000 });
      brinde('DICT agora responde em ~5s — a dependência externa azedou', 'erro');
    });
    $('#btn-fr-dict-ok').addEventListener('click', async () => {
      await bacen.post('/admin/config', { dict_p99_ms: 300 });
      brinde('DICT normalizado (~300ms)', 'ok');
    });
    $('#fr-bulk').addEventListener('change', (e) => mudarDefesa({ bulkhead: e.target.checked }));
    $('#btn-fr-sonda').addEventListener('click', secFraturas.sondar);
  },
  intervalo: 2500,
  async atualizar() {
    const r = await api.get('/v1/bacen/estado');
    if (!r.ok) return;
    const b = r.corpo.bulkhead || {};
    const uso = b.uso || {};
    trocar('#fr-dict-estado',
      kpi('bulkhead', b.ativo ? 'LIGADO' : 'desligado', b.ativo ? 'ok' : ''),
      kpi('slots em uso', `${uso.em_uso ?? 0}/${b.capacidade ?? '—'}`),
      kpi('pico', String(uso.pico ?? 0)),
      kpi('recusas (falha rápida)', String(uso.recusas ?? 0), (uso.recusas ?? 0) > 0 ? 'aviso' : ''));
  },

  async rajada() {
    const n = Math.min(30, Math.max(2, +$('#fr-n').value || 12));
    const btn = $('#btn-fr-contencao');
    btn.disabled = true;
    trocar('#fr-veredito', '');

    const antes = (await api.get('/v1/latencia')).corpo?.contadores || {};
    const t0 = performance.now();
    const tiros = await Promise.all(Array.from({ length: n }, () => pagarPix(100)));
    const total = performance.now() - t0;
    const depois = (await api.get('/v1/latencia')).corpo?.contadores || {};

    const ok = tiros.filter((t) => t.ok).length;
    const retries = (depois['ledger.serialization_retry'] || 0) - (antes['ledger.serialization_retry'] || 0);
    const lats = tiros.map((t) => t.ms).sort((a, b) => a - b);
    const p99 = lats[Math.floor(0.99 * (lats.length - 1))];

    const cq = (await api.get('/v1/ledger/conta-quente')).corpo;
    const baldesAtivos = $('#fr-baldes').value;

    trocar('#fr-resultado',
      kpi('disparos', String(n)),
      kpi('aprovados', String(ok), ok === n ? 'ok' : 'aviso'),
      kpi('retries de serialização', String(retries), retries > 5 ? 'perigo' : retries > 0 ? 'aviso' : 'ok'),
      kpi('pior latência', ms(p99)),
      kpi('tempo da rajada', ms(total)));

    const v = $('#fr-veredito');
    v.className = 'veredito' + (retries > 5 ? ' ruim' : '');
    v.innerHTML = retries > 5
      ? `<strong>${retries} colisões</strong> no lock da conta de trânsito com ${baldesAtivos} balde(s): é a fila única do dia 5. Suba os baldes e repita.`
      : `Com ${baldesAtivos} balde(s), a rajada atravessou com <strong>${retries} colisões</strong>. ` +
        (cq ? `Saldo agregado de pix_a_liquidar: ${cq.saldo_agregado} (soma de ${Object.keys(cq.baldes || {}).length} contas).` : '');
    btn.disabled = false;
  },

  // A demo da falha em cascata: consultas de DICT sem cache seguram o pool;
  // medimos o que acontece com quem não tem NADA a ver com o DICT.
  async sondar() {
    const btn = $('#btn-fr-sonda');
    btn.disabled = true;
    trocar('#fr-dict-resultado', el('div', { class: 'vazio-msg' }, 'sondando: 6 resoluções de chave (sem cache) + 6 consultas de saldo…'));

    const dict = Array.from({ length: 6 }, () =>
      api.get('/v1/bacen/dict/bruno@bancobeta.com.br?fresco=1'));
    await new Promise((r) => setTimeout(r, 150)); // as consultas do DICT entram primeiro
    const saldos = Array.from({ length: 6 }, () => api.get('/v1/contas/carteira:ana/saldo'));

    const [rd, rs] = await Promise.all([Promise.all(dict), Promise.all(saldos)]);
    const mDict = rd.map((r) => r.ms).sort((a, b) => a - b);
    const mSaldo = rs.map((r) => r.ms).sort((a, b) => a - b);
    const sobrecarga = rd.filter((r) => r.status === 503).length;

    const cartao = (titulo, medias, extra, ruim) => el('div', { class: 'cartao', style: 'margin:0' },
      el('h3', {}, titulo),
      el('div', { class: 'kpis' },
        kpi('mais rápida', ms(medias[0])),
        kpi('mais lenta', ms(medias[medias.length - 1]), ruim ? 'perigo' : 'ok')),
      el('p', { class: 'nota' }, extra));

    trocar('#fr-dict-resultado',
      cartao('Resolução de chave (depende do DICT)', mDict,
        sobrecarga > 0
          ? `${sobrecarga} de 6 recusadas na hora pelo bulkhead (503) — falha rápida e explícita.`
          : 'todas esperaram o DICT — cada uma segurando um slot do pool o tempo inteiro.',
        mDict[mDict.length - 1] > 2000 && sobrecarga === 0),
      cartao('Consulta de saldo (NADA a ver com o DICT)', mSaldo,
        mSaldo[mSaldo.length - 1] > 1500
          ? 'o saldo entrou na fila da lentidão dos outros: falha em cascata.'
          : 'o saldo continuou em milissegundos: a lentidão externa ficou contida.',
        mSaldo[mSaldo.length - 1] > 1500));
    btn.disabled = false;
  },
};

/* ═════════════════════ OUTBOX & CQRS ═════════════════════ */
const secOutbox = {
  montar() {
    $('#btn-ob-pagar').addEventListener('click', async () => {
      const r = await pagarPix(100);
      brinde(r.ok ? 'Pix enviado — observe o evento nascer e ser publicado' : 'falha no Pix', r.ok ? 'ok' : 'erro');
    });
    $('#btn-ob-quebrar').addEventListener('click', async () => {
      await mudarDefesa({ outbox_modo: 'escrita_dupla', escrita_dupla_perda: 0.3 });
      brinde('escrita dupla LIGADA: 30% dos eventos vão se perder entre o commit e o publish', 'erro');
    });
    $('#btn-ob-consertar').addEventListener('click', async () => {
      await mudarDefesa({ outbox_modo: 'transacional' });
      brinde('outbox transacional de volta: fato e evento na mesma transação', 'ok');
    });
    $('#ob-strangler').addEventListener('input', (e) => {
      trocar('#ob-strangler-v', e.target.value + '%');
      mudarDefesa({ strangler_pct: +e.target.value });
    });
  },
  intervalo: 1500,
  async atualizar() {
    const [o, ev, f2, lat] = await Promise.all([
      api.get('/v1/outbox'), api.get('/v1/outbox/eventos'),
      api.get('/v1/fitness/aula2'), api.get('/v1/latencia'),
    ]);
    if (o.ok) {
      const c = o.corpo;
      trocar('#ob-estado',
        kpi('modo', c.modo, c.modo === 'transacional' ? 'ok' : 'perigo'),
        kpi('pendentes', String(c.pendentes)),
        kpi('publicados', String(c.publicados)),
        kpi('lag do relay', ms(c.mais_antigo_ms + 0)));
      trocar('#ob-modo-nota', c.modo === 'transacional'
        ? `fato + evento na MESMA transação · relay a cada ${c.relay_intervalo_ms}ms (+${c.relay_atraso_prop_ms}ms de atraso didático) · consumidores: ${(c.consumidores || []).join(', ')}`
        : `⚠ ESCRITA DUPLA com ${Math.round(c.escrita_dupla_perda * 100)}% de perda: o evento é publicado FORA da transação — pague alguns Pix e veja o extrato parar de saber deles.`);
    }
    if (ev.ok) {
      const t = $('#ob-eventos');
      t.replaceChildren(
        el('thead', {}, el('tr', {},
          el('th', {}, '#'), el('th', {}, 'tipo'), el('th', {}, 'e2e'), el('th', {}, 'publicado'))),
        el('tbody', {}, (ev.corpo.eventos || []).slice(0, 10).map((e) => {
          let tipoFato = '';
          try { tipoFato = JSON.parse(e.payload)?.tipo || ''; } catch { }
          return el('tr', {},
            el('td', { class: 'num' }, String(e.id)),
            el('td', {}, el('span', { class: 'tag neutro' }, tipoFato || e.tipo)),
            el('td', { class: 'num' }, (e.e2e_id || '—').slice(-11)),
            el('td', {}, e.publicado_em
              ? el('span', { class: 'tag ok' }, '✓ ' + ms(e.latencia_publicacao_ms))
              : el('span', { class: 'tag aviso' }, 'na fila')));
        })));
    }
    if (f2.ok || f2.status === 500) {
      const checks = (f2.corpo.checks || []).filter((c) =>
        ['projecao_sem_perda', 'outbox_fluindo'].includes(c.nome));
      trocar('#ob-fitness', checks.map((c) => checkMini(c.aprovado, `${c.nome}: ${c.detalhe}`)));
      const perda = checks.find((c) => c.nome === 'projecao_sem_perda');
      const v = $('#ob-veredito');
      if (perda && !perda.aprovado) {
        v.className = 'veredito ruim';
        v.innerHTML = `<strong>Evento perdido.</strong> ${perda.detalhe}. O fato existe no ledger; o extrato nunca vai ficar sabendo — até alguém reprocessar o log. Este é o dual write problem, ao vivo.`;
      } else if (perda) {
        v.className = 'veredito';
        v.innerHTML = 'Nenhum lançamento órfão: <strong>tudo que entrou no log chegou ao extrato.</strong> É o que o modo transacional garante por construção.';
      }
    }
    if (lat.ok) {
      const c = lat.corpo.contadores || {};
      const q = lat.corpo.quantis_por_passo || {};
      trocar('#ob-strangler-kpis',
        kpi('rota antiga', String(c['dict.rota_antiga'] || 0)),
        kpi('rota nova', String(c['dict.rota_nova'] || 0), 'ok'),
        kpi('p99 antiga', q['dict.consulta_rota_antiga'] ? ms(q['dict.consulta_rota_antiga'].p99_ms) : '—'),
        kpi('p99 nova', q['dict.consulta_rota_nova'] ? ms(q['dict.consulta_rota_nova'].p99_ms) : '—'));
    }
  },
};

/* ═════════════════════ RECONCILIAÇÃO ═════════════════════ */
const secRecon = {
  montar() {
    $('#btn-rc-executar').addEventListener('click', async () => {
      await api.post('/v1/reconciliacao/executar');
      secRecon.atualizar();
    });
    $('#btn-rc-buraco').addEventListener('click', async () => {
      await bacen.post('/admin/config', { spi_taxa_buraco_negro: 1.0 });
      brinde('SPI em modo buraco negro: liquida e NÃO responde', 'erro');
    });
    $('#btn-rc-normal').addEventListener('click', async () => {
      await bacen.post('/admin/config', { spi_taxa_buraco_negro: 0 });
      brinde('SPI voltou a responder', 'ok');
    });
    $('#btn-rc-pagar').addEventListener('click', async () => {
      const btn = $('#btn-rc-pagar');
      btn.disabled = true;
      brinde('pagando… se o SPI for buraco negro, a resposta demora o timeout inteiro (~8s)');
      const r = await pagarPix(100);
      btn.disabled = false;
      const st = r.corpo?.pagamento?.status;
      brinde(r.status === 202
        ? 'desfecho DESCONHECIDO: pagamento ficou RESERVED. O extrato do BACEN já sabe; nosso livro ainda não.'
        : `pagamento ${st || r.status}`, r.status === 202 ? 'erro' : 'ok');
      secRecon.atualizar();
    });
    trocar('#rc-regras',
      checkMini(true, 'divergência abre INVESTIGAÇÃO — nunca correção automática'),
      checkMini(true, 'correção entra como lançamento NOVO, vinculado ao original'),
      checkMini(true, 'a costura entre os dois livros é o E2E ID'));
  },
  intervalo: 2500,
  async atualizar() {
    const r = await api.get('/v1/reconciliacao');
    if (!r.ok) return;
    const u = r.corpo.ultimo_ciclo || {};
    trocar('#rc-resumo',
      kpi('bateu', String(u.bateu ?? 0), 'ok'),
      kpi('em trânsito', String(u.em_transito ?? 0)),
      kpi('só no nosso', String(u.so_nosso ?? 0), u.so_nosso > 0 ? 'aviso' : ''),
      kpi('SÓ NO BACEN', String(u.so_bacen ?? 0), u.so_bacen > 0 ? 'perigo' : 'ok'),
      kpi('valor difere', String(u.valor_divergente ?? 0), u.valor_divergente > 0 ? 'perigo' : ''));

    const linhas = (r.corpo.divergencias_recentes || []).map((d) => el('tr', {},
      el('td', {}, el('span', {
        class: 'tag ' + (d.tipo === 'SO_BACEN' ? 'perigo' : d.tipo === 'SO_NOSSO' ? 'aviso' : 'neutro'),
      }, d.tipo)),
      el('td', { class: 'num' }, (d.e2e_id || '').slice(-11)),
      el('td', {}, d.detalhe),
      el('td', {}, el('span', { class: 'tag ' + (d.status === 'ABERTA' ? 'aviso' : 'ok') },
        d.status + (d.resolucao ? ' · ' + d.resolucao.slice(0, 60) : ''))),
    ));
    const t = $('#rc-divergencias');
    t.replaceChildren(
      el('thead', {}, el('tr', {},
        el('th', {}, 'tipo'), el('th', {}, 'e2e'), el('th', {}, 'detalhe'), el('th', {}, 'situação'))),
      el('tbody', {}, linhas.length ? linhas :
        el('tr', {}, el('td', { colspan: 4 }, el('div', { class: 'vazio-msg' },
          'nenhuma divergência — 99,9-e-alguma-coisa por cento das vezes, é assim mesmo')))));
  },
};

/* ═════════════════════ PARTICIONAMENTO ═════════════════════ */
const secPart = {
  montar() {
    for (const [id, rot] of [['#pt-n', '#pt-n-v'], ['#pt-quente', '#pt-quente-v'], ['#pt-util', '#pt-util-v']]) {
      $(id).addEventListener('input', (e) => {
        trocar(rot, e.target.value + (id === '#pt-n' ? '' : '%'));
        secPart.simular();
      });
    }
    $('#pt-baldes').addEventListener('input', (e) => {
      trocar('#pt-baldes-v', e.target.value);
      mudarDefesa({ baldes_conta_quente: +e.target.value });
    });
    secPart.simular();
  },
  intervalo: 2500,
  async simular() {
    const r = await api.get(`/v1/filas/particionamento?particoes=${$('#pt-n').value}` +
      `&pct_quente=${$('#pt-quente').value}&utilizacao_media=${$('#pt-util').value}`);
    if (!r.ok) return;
    const s = r.corpo.simulacao;
    grafParticoes($('#pt-grafico'), s.por_particao);
    const v = $('#pt-conclusao');
    v.className = 'veredito' + (s.gargalo_utilizacao >= 0.8 ? ' ruim' : '');
    v.innerHTML = `<strong>${s.particoes} partições valem ${s.capacidade_efetiva_em_particoes}.</strong> ` +
      `Gargalo: ρ=${Math.round(s.gargalo_utilizacao * 100)}% na partição quente. ${s.conclusao}.`;
  },
  async atualizar() {
    const r = await api.get('/v1/ledger/conta-quente');
    if (!r.ok) return;
    const baldes = Object.entries(r.corpo.baldes || {}).sort(([a], [b]) => a.localeCompare(b));
    const max = Math.max(1, ...baldes.map(([, v]) => Math.abs(v)));
    trocar('#pt-baldes-viz',
      el('div', { class: 'contraste' },
        el('span', { class: 'contraste-rot' }, 'saldo agregado (a leitura que ficou mais cara)'),
        el('span', { class: 'contraste-val forte' }, r.corpo.saldo_agregado)),
      baldes.map(([code, cents]) => el('div', { style: 'display:flex;align-items:center;gap:10px' },
        el('code', { style: 'flex:none;min-width:150px' }, code),
        el('div', { class: 'barra-mini', style: 'flex:1' },
          el('div', { style: `width:${Math.max(2, (Math.abs(cents) / max) * 100)}%` })),
        el('span', { class: 'mini', style: 'flex:none;min-width:90px;text-align:right' }, brl(cents)))));
  },
};

/* ═════════════════════ FITNESS ═════════════════════ */
const secFitness = {
  intervalo: 3000,
  async atualizar() {
    const [f1, f2] = await Promise.all([api.get('/v1/fitness'), api.get('/v1/fitness/aula2')]);
    const preencher = (corpo, ok, alvo, selo) => {
      const aprovado = corpo?.aprovado ?? false;
      const s = $(selo);
      s.textContent = aprovado ? 'APROVADO' : 'VIOLADO';
      s.className = 'selo ' + (aprovado ? 'ok' : 'falhou');
      trocar(alvo, (corpo?.checks || []).map(checkItem));
    };
    if (f1.corpo) preencher(f1.corpo, f1.ok, '#ft-checks-1', '#ft-selo-1');
    if (f2.corpo) preencher(f2.corpo, f2.ok, '#ft-checks-2', '#ft-selo-2');
  },
};

/* ── arranque ───────────────────────────────────────────── */
const SECOES = {
  visao: secVisao, dia5: secDia5, filas: secFilas, fraturas: secFraturas,
  outbox: secOutbox, reconciliacao: secRecon, particionamento: secPart, fitness: secFitness,
};

window.addEventListener('hashchange', () => irPara(location.hash.slice(1)));

(async function boot() {
  const info = await api.get('/v1/info');
  if (info.ok && info.corpo.bacen_publico) BACEN = info.corpo.bacen_publico;
  irPara(location.hash.slice(1) || 'visao');
})();
