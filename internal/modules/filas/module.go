// Package filas coloca a teoria de filas da Aula 2 · §3 em cima do recurso
// mais disputado do TechPix: o pool de conexões do Postgres.
//
// A curva ρ/(1−ρ) deixa de ser slide e vira medição: um amostrador lê a
// ocupação do pool várias vezes por segundo, e o endpoint devolve a utilização
// REAL ao lado da tabela canônica — para a turma ver onde o sistema está na
// curva enquanto o gerador de carga aperta.
package filas

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/wheslleyrimar/techpix/internal/platform/httpx"
	"github.com/wheslleyrimar/techpix/internal/platform/pg"
)

type amostra struct {
	quando    time.Time
	ocupadas  int32
	esperando int64 // aquisições que tiveram de esperar por conexão (acumulado)
}

type Module struct {
	db *pg.DB

	mu       sync.RWMutex
	amostras []amostra // janela circular de ~60s
	idx      int
	cheio    bool
}

const maxAmostras = 240 // 60s a 4 amostras/s

func New(db *pg.DB) *Module {
	return &Module{db: db, amostras: make([]amostra, maxAmostras)}
}

func (m *Module) Nome() string { return "filas" }

func (m *Module) Rotas(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/filas", m.handleFilas)
	mux.HandleFunc("GET /v1/filas/particionamento", m.handleParticionamento)
}

// Iniciar liga o amostrador do pool: 4 leituras por segundo.
func (m *Module) Iniciar(ctx context.Context) {
	go func() {
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				st := m.db.Pool.Stat()
				m.mu.Lock()
				m.amostras[m.idx] = amostra{
					quando:    time.Now(),
					ocupadas:  st.AcquiredConns(),
					esperando: st.EmptyAcquireCount(),
				}
				m.idx = (m.idx + 1) % maxAmostras
				if m.idx == 0 {
					m.cheio = true
				}
				m.mu.Unlock()
			}
		}
	}()
}

// utilizacaoJanela devolve a utilização média do pool nos últimos `d`.
func (m *Module) utilizacaoJanela(d time.Duration) (float64, int) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	limite := time.Now().Add(-d)
	max := m.db.Pool.Config().MaxConns
	if max <= 0 {
		return 0, 0
	}

	n, soma := 0, 0.0
	total := maxAmostras
	if !m.cheio {
		total = m.idx
	}
	for i := 0; i < total; i++ {
		a := m.amostras[i]
		if a.quando.Before(limite) {
			continue
		}
		soma += float64(a.ocupadas) / float64(max)
		n++
	}
	if n == 0 {
		return 0, 0
	}
	return soma / float64(n), n
}

func (m *Module) handleFilas(w http.ResponseWriter, r *http.Request) {
	rho5s, n := m.utilizacaoJanela(5 * time.Second)
	rho30s, _ := m.utilizacaoJanela(30 * time.Second)
	st := m.db.Pool.Stat()

	zona := "verde: abaixo da regra dos 70%"
	switch {
	case rho5s >= 0.95:
		zona = "vermelha: 'parece travado' — o denominador quase zerou"
	case rho5s >= 0.80:
		zona = "vermelha: depois do cotovelo, cada ponto de utilizacao custa caro"
	case rho5s >= 0.70:
		zona = "amarela: passou da regra dos 70% — a folga acabou"
	}

	httpx.JSON(w, http.StatusOK, map[string]any{
		"recurso": "pool de conexoes do Postgres (o L da Lei de Little)",
		"pool": map[string]any{
			"max_conexoes":          m.db.Pool.Config().MaxConns,
			"ocupadas_agora":        st.AcquiredConns(),
			"ociosas_agora":         st.IdleConns(),
			"aquisicoes_totais":     st.AcquireCount(),
			"aquisicoes_que_esperaram": st.EmptyAcquireCount(),
			"espera_acumulada_ms":   st.AcquireDuration().Milliseconds(),
		},
		"utilizacao": map[string]any{
			"rho_5s":         arredondar(rho5s, 3),
			"rho_30s":        arredondar(rho30s, 3),
			"amostras_5s":    n,
			"fator_espera":   arredondar(FatorEspera(rho5s), 1),
			"zona":           zona,
		},
		"curva_mm1": CurvaCanonica(),
		"formula":   "tempo de espera ∝ ρ / (1 − ρ)  —  M/M/1, chegadas aleatorias, um servidor",
		"conselho": "nunca dimensionem um sistema financeiro para operar acima de 70% de " +
			"utilizacao no pico. A folga que parece desperdicio e o que separa 'lento' de 'fora do ar'.",
	})
}

// handleParticionamento é a conta da §6: quanto o particionamento REALMENTE
// compra quando existe uma chave quente. Parâmetros na query string para o
// painel brincar com os sliders.
func (m *Module) handleParticionamento(w http.ResponseWriter, r *http.Request) {
	particoes := paramInt(r, "particoes", 8)
	pctQuente := paramFloat(r, "pct_quente", 15) / 100
	utilizacao := paramFloat(r, "utilizacao_media", 60) / 100

	sim := SimularParticionamento(particoes, pctQuente, utilizacao)
	httpx.JSON(w, http.StatusOK, map[string]any{
		"simulacao": sim,
		"caminhos_de_solucao": []string{
			"sub-particionar a conta quente em N baldes (implementado aqui: pix_a_liquidar, ver /v1/ledger/conta-quente)",
			"agregar antes de escrever (acumular creditos numa janela curta — e o acumulado precisa de um lugar duravel: outbox de novo)",
			"isolar a conta quente numa particao dedicada (bulkhead aplicado a dados)",
		},
		"licao": "antes de particionar, MECAM a distribuicao real das chaves. Se 15% do volume esta " +
			"numa chave, o particionamento sozinho nao salva — e descobrir isso depois de uma migracao " +
			"de meses e uma das formas mais caras de aprender.",
	})
}

func paramInt(r *http.Request, nome string, def int) int {
	if v := r.URL.Query().Get(nome); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 128 {
			return n
		}
	}
	return def
}

func paramFloat(r *http.Request, nome string, def float64) float64 {
	if v := r.URL.Query().Get(nome); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 && f <= 100 {
			return f
		}
	}
	return def
}
