package guarda

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/wheslleyrimar/techpix/internal/platform/tune"
)

func knobsCom(shedding bool, capacidade int, budget bool, pct float64) *tune.Estado {
	k := tune.New()
	k.Aplicar(tune.Mudanca{
		Shedding: &shedding, MaxInFlight: &capacidade,
		RetryBudget: &budget, RetryBudgetPct: &pct,
	})
	return k
}

// Load shedding LIGADO: pool cheio devolve 503 imediato — recusar tráfego é
// proteger tráfego (§3.3).
func TestSheddingRecusaRapidoQuandoCheio(t *testing.T) {
	g := New(knobsCom(true, 1, false, 10))

	segura := make(chan struct{})
	entrou := make(chan struct{})
	lento := g.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entrou)
		<-segura
	}))

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodGet, "/v1/contas/carteira:ana/saldo", nil)
		lento.ServeHTTP(httptest.NewRecorder(), req)
	}()
	<-entrou // o único slot está ocupado

	rec := httptest.NewRecorder()
	lento.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/contas/carteira:ana/saldo", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("com shedding ligado e pool cheio, esperava 503; veio %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("um 503 de sobrecarga deve dizer QUANDO tentar de novo (Retry-After)")
	}

	close(segura)
	wg.Wait()
}

// Rotas fora do "pool" (observabilidade, defesas) nunca são recusadas:
// enxergar o incidente não pode depender do recurso que o incidente esgotou.
func TestRotasDeObservacaoNaoPassamPelaGuarda(t *testing.T) {
	g := New(knobsCom(true, 0, false, 10)) // capacidade "zero"... mas o Aplicar exige >0
	// capacidade mínima 1: ocupa o slot com uma protegida pendurada
	segura := make(chan struct{})
	entrou := make(chan struct{})
	h := g.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/defesas" {
			close(entrou)
			<-segura
		}
		w.WriteHeader(http.StatusOK)
	}))

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/pix/pagamentos/x", nil))
	}()
	<-entrou

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/defesas", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/v1/defesas nao disputa o pool protegido; veio %d", rec.Code)
	}

	close(segura)
	wg.Wait()
}

// Retry budget: acima do orçamento, retentativas levam 429 — insistir passou a
// causar mais dano do que resolver.
func TestRetryBudgetCortaAcimaDoOrcamento(t *testing.T) {
	g := New(knobsCom(false, 100, true, 10))
	ok := g.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// 30 requisições normais estabelecem o volume da janela.
	for i := 0; i < 30; i++ {
		ok.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/pix/pagamentos", nil))
	}

	// Retentativas até estourar 10%: as primeiras passam, depois corta.
	cortou := false
	for i := 0; i < 10; i++ {
		req := httptest.NewRequest(http.MethodPost, "/v1/pix/pagamentos", nil)
		req.Header.Set("X-Retry-Attempt", "1")
		rec := httptest.NewRecorder()
		ok.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			cortou = true
			break
		}
	}
	if !cortou {
		t.Fatal("o retry budget deveria ter cortado retentativas acima de 10% do trafego")
	}

	// Tráfego NOVO continua passando: o orçamento corta retry, não demanda.
	rec := httptest.NewRecorder()
	ok.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/pix/pagamentos", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("requisicao nova (nao-retry) deveria passar; veio %d", rec.Code)
	}

	_ = time.Now // janela é baseada em relogio; referencia mantida por clareza
}
