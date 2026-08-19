// Package guarda é a BORDA defendida da Aula 2 · §3.3 — o que o Gateway/BFF
// ganhou depois do dia 5.
//
// Duas defesas moram aqui, ambas ligáveis ao vivo (POST /v1/defesas):
//
//	LOAD SHEDDING   com a defesa LIGADA, o excesso recebe 503 imediato; os que
//	                entraram continuam rápidos. Com a defesa DESLIGADA, todo
//	                mundo entra e todo mundo ESPERA — é o sistema "andando na
//	                areia" do dia 5. Recusar tráfego é uma forma de proteger
//	                tráfego.
//
//	RETRY BUDGET    retentativas (cabeçalho X-Retry-Attempt) acima de ~10% do
//	                tráfego são recusadas com 429. Acima desse ponto, insistir
//	                causa mais dano do que resolver: o tráfego que chega não é
//	                mais a demanda real, é a demanda MAIS as retentativas que o
//	                próprio sistema causou.
package guarda

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/wheslleyrimar/techpix/internal/platform/httpx"
	"github.com/wheslleyrimar/techpix/internal/platform/obs"
	"github.com/wheslleyrimar/techpix/internal/platform/tune"
)

// prefixosProtegidos delimita o "pool de threads" do monólito: as rotas de
// domínio que disputam os mesmos recursos (banco, DICT, SPI). As rotas de
// observação (métricas, defesas, painel) ficam FORA — enxergar o incidente
// não pode depender dos recursos que o incidente esgotou.
var prefixosProtegidos = []string{
	"/v1/pix/",
	"/v1/contas",
	"/v1/ledger/",
	"/v1/bacen/dict/",
}

type Guarda struct {
	knobs *tune.Estado

	mu       sync.Mutex
	emVoo    int
	picoVoo  int
	shedTotal int64
	budgetTotal int64

	// janela deslizante de 10s para o retry budget
	janela [10]struct {
		segundo int64
		total   int64
		retries int64
	}
}

func New(knobs *tune.Estado) *Guarda { return &Guarda{knobs: knobs} }

func protegida(caminho string) bool {
	for _, p := range prefixosProtegidos {
		if strings.HasPrefix(caminho, p) {
			return true
		}
	}
	return false
}

func (g *Guarda) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !protegida(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}

		ehRetry := r.Header.Get("X-Retry-Attempt") != ""

		// --- Retry budget: a conta é global, não por cliente.
		if recusar := g.contabilizarRetry(ehRetry); recusar {
			g.mu.Lock()
			g.budgetTotal++
			g.mu.Unlock()
			obs.Inc("guarda.retry_budget_recusa")
			w.Header().Set("Retry-After", "2")
			httpx.Fail(w, http.StatusTooManyRequests, "RETRY_BUDGET_EXCEDIDO",
				"as retentativas passaram do orcamento global: neste ponto, insistir causa mais dano do que resolver. "+
					"Aguarde com backoff exponencial e jitter.", nil)
			return
		}

		// --- Load shedding / fila do pool.
		shedding, capacidade := g.knobs.SheddingAtivo()
		if !g.entrar(r, shedding, capacidade) {
			obs.Inc("guarda.shed")
			w.Header().Set("Retry-After", "1")
			httpx.Fail(w, http.StatusServiceUnavailable, "SOBRECARGA",
				"capacidade simultanea esgotada: recusando rapido para manter rapidos os que ja entraram "+
					"(load shedding, §3.3). Tente novamente com backoff e jitter.", nil)
			return
		}
		defer g.sair()

		next.ServeHTTP(w, r)
	})
}

// entrar disputa um slot do "pool". Com shedding LIGADO, pool cheio = recusa
// imediata. Com shedding DESLIGADO, a requisição ESPERA o slot vagar — a fila
// invisível que fez o dia 5 parecer câmera lenta.
func (g *Guarda) entrar(r *http.Request, shedding bool, capacidade int) bool {
	for {
		g.mu.Lock()
		if g.emVoo < capacidade {
			g.emVoo++
			if g.emVoo > g.picoVoo {
				g.picoVoo = g.emVoo
			}
			g.mu.Unlock()
			return true
		}
		if shedding {
			g.shedTotal++
			g.mu.Unlock()
			return false
		}
		g.mu.Unlock()

		obs.Inc("guarda.espera_na_fila")
		select {
		case <-r.Context().Done():
			return false // o cliente desistiu esperando — e provavelmente vai retentar
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (g *Guarda) sair() {
	g.mu.Lock()
	if g.emVoo > 0 {
		g.emVoo--
	}
	g.mu.Unlock()
}

// contabilizarRetry registra a chegada na janela deslizante e responde se um
// retry deve ser recusado pelo orçamento.
func (g *Guarda) contabilizarRetry(ehRetry bool) bool {
	ativo, pct := g.knobs.RetryBudgetAtivo()

	agora := time.Now().Unix()
	idx := agora % 10

	g.mu.Lock()
	defer g.mu.Unlock()

	b := &g.janela[idx]
	if b.segundo != agora {
		b.segundo, b.total, b.retries = agora, 0, 0
	}
	b.total++
	if ehRetry {
		b.retries++
	}

	if !ativo || !ehRetry {
		return false
	}

	var total, retries int64
	for i := range g.janela {
		if agora-g.janela[i].segundo < 10 {
			total += g.janela[i].total
			retries += g.janela[i].retries
		}
	}
	// Volume mínimo antes de aplicar o orçamento: com 3 requisições na janela,
	// porcentagem não significa nada.
	if total < 20 {
		return false
	}
	return float64(retries)/float64(total)*100 > pct
}

// Estado alimenta GET /v1/defesas e o painel.
func (g *Guarda) Estado() map[string]any {
	shedding, capacidade := g.knobs.SheddingAtivo()
	_, pct := g.knobs.RetryBudgetAtivo()

	agora := time.Now().Unix()
	g.mu.Lock()
	defer g.mu.Unlock()

	var total, retries int64
	for i := range g.janela {
		if agora-g.janela[i].segundo < 10 {
			total += g.janela[i].total
			retries += g.janela[i].retries
		}
	}
	share := 0.0
	if total > 0 {
		share = float64(retries) / float64(total) * 100
	}

	return map[string]any{
		"em_voo":              g.emVoo,
		"pico_em_voo":         g.picoVoo,
		"capacidade":          capacidade,
		"shedding_ativo":      shedding,
		"recusas_shedding":    g.shedTotal,
		"retry_budget_pct":    pct,
		"retries_na_janela":   retries,
		"trafego_na_janela":   total,
		"share_retries_pct":   share,
		"recusas_retry_budget": g.budgetTotal,
	}
}
