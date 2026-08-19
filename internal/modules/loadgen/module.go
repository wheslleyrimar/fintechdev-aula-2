// Package loadgen encena o DIA 5 (Aula 2 · §3) contra o próprio TechPix.
//
// É um cliente como outro qualquer: fala com a API pública por HTTP, gera o
// E2E ID no lado do cliente (como manda a Aula 1) e — o ponto da aula — decide
// COMO reagir a falhas:
//
//	nenhum          desiste na primeira falha
//	imediato        retry na hora, sem backoff nem jitter: a tempestade
//	backoff_jitter  espera exponencial + aleatoriedade: a defesa da §3.3
//
// O perfil de carga é um TESTE DE DEGRAU, não uma rampa suave: o tráfego salta
// de uma vez (30% → 300%), porque é o degrau que expõe pool, autoscaling lento
// e retry storm. Teste suave mede capacidade; teste de degrau mede sobrevivência.
package loadgen

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/wheslleyrimar/techpix/internal/platform/httpx"
	"github.com/wheslleyrimar/techpix/internal/platform/ids"
)

type Perfil struct {
	DuracaoS      int     `json:"duracao_s"`
	RPSBase       int     `json:"rps_base"`
	FatorDegrau   float64 `json:"fator_degrau"`
	DegrauEmS     int     `json:"degrau_em_s"`
	Retry         string  `json:"retry"` // nenhum | imediato | backoff_jitter
	TimeoutMs     int     `json:"timeout_ms"`
	MixLeituraPct int     `json:"mix_leitura_pct"`
}

// Ponto é um segundo de observação — a série que o painel plota.
type Ponto struct {
	T          int     `json:"t"`
	Oferecido  int64   `json:"oferecido"`  // intenções novas (demanda real)
	Enviado    int64   `json:"enviado"`    // requisições no fio (demanda + retries)
	Retries    int64   `json:"retries"`
	OK         int64   `json:"ok"`
	Recusado   int64   `json:"recusado"`   // 4xx de negócio
	Sobrecarga int64   `json:"sobrecarga"` // 429/503 — as defesas reagindo
	Timeout    int64   `json:"timeout"`
	P99Ms      float64 `json:"p99_ms"`
}

type balde struct {
	Ponto
	lat []float64
	mu  sync.Mutex
}

type Module struct {
	baseURL string
	ispb    string

	mu      sync.Mutex
	rodando bool
	cancela context.CancelFunc
	perfil  Perfil
	inicio  time.Time
	baldes  []*balde
	desisti int64 // intenções abandonadas após esgotar as tentativas
}

func New(porta, ispb string) *Module {
	return &Module{baseURL: "http://127.0.0.1:" + porta, ispb: ispb}
}

func (m *Module) Nome() string { return "loadgen" }

func (m *Module) Rotas(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/loadgen", m.handleEstado)
	mux.HandleFunc("POST /v1/loadgen/iniciar", m.handleIniciar)
	mux.HandleFunc("POST /v1/loadgen/parar", m.handleParar)
}

// ---------------------------------------------------------------------------
// Controle
// ---------------------------------------------------------------------------

func normalizar(p Perfil) Perfil {
	if p.DuracaoS <= 0 || p.DuracaoS > 180 {
		p.DuracaoS = 60
	}
	if p.RPSBase <= 0 || p.RPSBase > 200 {
		p.RPSBase = 12
	}
	if p.FatorDegrau < 1 || p.FatorDegrau > 5 {
		p.FatorDegrau = 3
	}
	if p.DegrauEmS <= 0 || p.DegrauEmS >= p.DuracaoS {
		p.DegrauEmS = p.DuracaoS / 3
	}
	switch p.Retry {
	case "nenhum", "imediato", "backoff_jitter":
	default:
		p.Retry = "nenhum"
	}
	if p.TimeoutMs < 200 || p.TimeoutMs > 10000 {
		p.TimeoutMs = 1500
	}
	if p.MixLeituraPct < 0 || p.MixLeituraPct > 100 {
		p.MixLeituraPct = 50
	}
	return p
}

func (m *Module) handleIniciar(w http.ResponseWriter, r *http.Request) {
	var p Perfil
	if !httpx.DecodeJSON(w, r, &p) {
		return
	}
	p = normalizar(p)

	m.mu.Lock()
	if m.rodando {
		m.mu.Unlock()
		httpx.Fail(w, http.StatusConflict, "JA_RODANDO", "um cenario ja esta em curso; pare-o primeiro", nil)
		return
	}
	ctx, cancela := context.WithCancel(context.Background())
	m.rodando = true
	m.cancela = cancela
	m.perfil = p
	m.inicio = time.Now()
	m.desisti = 0
	m.baldes = make([]*balde, p.DuracaoS)
	for i := range m.baldes {
		m.baldes[i] = &balde{Ponto: Ponto{T: i}}
	}
	m.mu.Unlock()

	go m.rodar(ctx, p)
	httpx.JSON(w, http.StatusAccepted, map[string]any{"cenario": p, "nota": "acompanhe em GET /v1/loadgen"})
}

func (m *Module) handleParar(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	if m.cancela != nil {
		m.cancela()
	}
	m.mu.Unlock()
	httpx.JSON(w, http.StatusOK, map[string]any{"parado": true})
}

// ---------------------------------------------------------------------------
// O gerador
// ---------------------------------------------------------------------------

func (m *Module) rodar(ctx context.Context, p Perfil) {
	defer func() {
		m.mu.Lock()
		m.rodando = false
		m.mu.Unlock()
	}()

	cliente := &http.Client{Timeout: time.Duration(p.TimeoutMs) * time.Millisecond}
	// Teto de concorrência do gerador: proteção da MÁQUINA do professor, não
	// do sistema — o sistema se protege sozinho (ou não; essa é a aula).
	vagas := make(chan struct{}, 600)

	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()

	fim := time.After(time.Duration(p.DuracaoS) * time.Second)
	var fracao float64

	for {
		select {
		case <-ctx.Done():
			return
		case <-fim:
			return
		case <-tick.C:
			segundo := int(time.Since(m.inicio).Seconds())
			if segundo >= p.DuracaoS {
				return
			}
			rps := float64(p.RPSBase)
			if segundo >= p.DegrauEmS {
				rps *= p.FatorDegrau // o degrau: sem rampa, sem aviso — como no dia 5
			}
			fracao += rps / 10
			n := int(fracao)
			fracao -= float64(n)

			for i := 0; i < n; i++ {
				select {
				case vagas <- struct{}{}:
					go func() {
						defer func() { <-vagas }()
						m.umaIntencao(ctx, cliente, p)
					}()
				default:
					// gerador saturado: conta como intenção abandonada
					m.mu.Lock()
					m.desisti++
					m.mu.Unlock()
				}
			}
		}
	}
}

// umaIntencao é UMA vontade do usuário — que pode virar várias requisições,
// dependendo da política de retry. O E2E ID nasce aqui e SOBREVIVE às
// tentativas: a idempotência da Aula 1 protege a correção; a Aula 2 mostra
// que ela não protege a disponibilidade (cada retry consome recurso).
func (m *Module) umaIntencao(ctx context.Context, cliente *http.Client, p Perfil) {
	leitura := rand.Intn(100) < p.MixLeituraPct
	e2e := ""
	if !leitura {
		e2e = ids.NewE2EID(m.ispb, time.Now())
	}

	b := m.baldeAtual()
	if b == nil {
		return
	}
	b.mu.Lock()
	b.Oferecido++
	b.mu.Unlock()

	maxTentativas := 1
	if p.Retry != "nenhum" {
		maxTentativas = 3
	}

	for tentativa := 0; tentativa < maxTentativas; tentativa++ {
		if ctx.Err() != nil {
			return
		}
		classe := m.umaRequisicao(cliente, p, leitura, e2e, tentativa)
		if classe == "ok" || classe == "recusado" {
			return // sucesso, ou recusa de negócio: retry não muda um "não"
		}
		if tentativa == maxTentativas-1 {
			break
		}
		if p.Retry == "backoff_jitter" {
			// A defesa da §3.3: intervalo exponencial + componente ALEATÓRIO.
			// Sem o jitter, mil clientes que falharam juntos voltam juntos —
			// tempestades sincronizadas.
			base := time.Duration(100*(1<<tentativa)) * time.Millisecond
			jitter := time.Duration(rand.Int63n(int64(base) + 1))
			select {
			case <-ctx.Done():
				return
			case <-time.After(base + jitter):
			}
		}
		// "imediato": volta na hora, sem esperar — o combustível da tempestade.
	}

	m.mu.Lock()
	m.desisti++
	m.mu.Unlock()
}

func (m *Module) umaRequisicao(cliente *http.Client, p Perfil, leitura bool, e2e string, tentativa int) string {
	var req *http.Request
	if leitura {
		req, _ = http.NewRequest(http.MethodGet, m.baseURL+"/v1/contas/carteira:ana/saldo", nil)
	} else {
		corpo := fmt.Sprintf(`{"e2e_id":%q,"conta_pagador":"carteira:ana","chave_recebedor":"joao@techpix.com.br","valor_centavos":1,"descricao":"dia 5"}`, e2e)
		req, _ = http.NewRequest(http.MethodPost, m.baseURL+"/v1/pix/pagamentos", bytes.NewReader([]byte(corpo)))
		req.Header.Set("Content-Type", "application/json")
	}
	if tentativa > 0 {
		// O cabeçalho que o retry budget do gateway observa (§3.3).
		req.Header.Set("X-Retry-Attempt", fmt.Sprintf("%d", tentativa))
	}

	b := m.baldeAtual()
	inicio := time.Now()
	resp, err := cliente.Do(req)
	ms := float64(time.Since(inicio).Microseconds()) / 1000

	classe := "ok"
	switch {
	case err != nil:
		classe = "timeout"
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
		classe = "sobrecarga"
	case resp.StatusCode >= 500:
		classe = "timeout" // 5xx conta como falha retentável
	case resp.StatusCode >= 400:
		classe = "recusado"
	}
	if resp != nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}

	if b != nil {
		b.mu.Lock()
		b.Enviado++
		if tentativa > 0 {
			b.Retries++
		}
		switch classe {
		case "ok":
			b.OK++
		case "recusado":
			b.Recusado++
		case "sobrecarga":
			b.Sobrecarga++
		case "timeout":
			b.Timeout++
		}
		b.lat = append(b.lat, ms)
		b.mu.Unlock()
	}
	return classe
}

func (m *Module) baldeAtual() *balde {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.baldes == nil {
		return nil
	}
	s := int(time.Since(m.inicio).Seconds())
	if s < 0 || s >= len(m.baldes) {
		return nil
	}
	return m.baldes[s]
}

// ---------------------------------------------------------------------------
// Estado / série temporal
// ---------------------------------------------------------------------------

func (m *Module) handleEstado(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	rodando := m.rodando
	perfil := m.perfil
	inicio := m.inicio
	desisti := m.desisti
	baldes := m.baldes
	m.mu.Unlock()

	serie := []Ponto{}
	decorrido := 0
	if baldes != nil {
		decorrido = int(time.Since(inicio).Seconds())
		for i, b := range baldes {
			if i > decorrido {
				break
			}
			b.mu.Lock()
			pt := b.Ponto
			if len(b.lat) > 0 {
				cp := append([]float64(nil), b.lat...)
				sort.Float64s(cp)
				pt.P99Ms = cp[int(0.99*float64(len(cp)-1))]
			}
			b.mu.Unlock()
			serie = append(serie, pt)
		}
	}

	httpx.JSON(w, http.StatusOK, map[string]any{
		"rodando":              rodando,
		"cenario":              perfil,
		"decorrido_s":          decorrido,
		"intencoes_desistidas": desisti,
		"serie":                serie,
		"nota": "『oferecido』 e a demanda real; 『enviado』 inclui retries. Quando enviado " +
			"descola de oferecido, o sistema esta recebendo a demanda MAIS as retentativas que " +
			"ele proprio causou — o retry storm se enxerga nessa distancia.",
	})
}
