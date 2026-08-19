// Package reconcile é o QUARTO consumidor do desenho da Aula 2 (§5.5) — o que
// não é read model: ele compara dois livros que não se conhecem.
//
//	de um lado, o que o NOSSO ledger diz que liquidou (via interface do pix);
//	do outro, o extrato da Conta PI — o que o livro do BANCO CENTRAL diz.
//
// A costura é o E2E ID, o identificador que atravessa o curso inteiro: registro
// de idempotência, pacs.008, evento do outbox — e agora a conciliação.
//
// Cada comparação tem três resultados, em ordem crescente de gravidade:
//
//	BATEU            o caso normal; ninguém escreve post-mortem sobre ele.
//	SO_NOSSO         dentro da janela é trânsito; além dela, investigação.
//	SO_BACEN         dinheiro se moveu em moeda de banco central e nosso livro
//	                 não sabe. Alarme. Gente olhando AGORA.
//
// Duas regras de conduta valem mais que a implementação:
//  1. divergência abre INVESTIGAÇÃO, nunca correção automática;
//  2. a correção, quando vier, entra como lançamento NOVO, vinculado ao
//     original — o passado não se edita (ADR-001).
package reconcile

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/wheslleyrimar/techpix/internal/modules/bacen"
	"github.com/wheslleyrimar/techpix/internal/modules/pix"
	"github.com/wheslleyrimar/techpix/internal/modules/reconcile/internal/store"
	"github.com/wheslleyrimar/techpix/internal/platform/httpx"
	"github.com/wheslleyrimar/techpix/internal/platform/obs"
	"github.com/wheslleyrimar/techpix/internal/platform/pg"
)

const (
	TipoSoNosso        = "SO_NOSSO"
	TipoSoBacen        = "SO_BACEN"
	TipoValorDivergente = "VALOR_DIVERGENTE"
)

type Module struct {
	db      *pg.DB
	pix     pix.Service
	contaPI bacen.ContaPI

	intervalo   time.Duration
	janelaNosso time.Duration // trânsito tolerado para "está no nosso, falta no BACEN"
	janelaBacen time.Duration // folga mínima antes de alarmar "está no BACEN, falta no nosso"

	mu     sync.RWMutex
	ultimo Resumo
}

type Resumo struct {
	ExecutadoEm     time.Time `json:"executado_em"`
	Bateu           int       `json:"bateu"`
	EmTransito      int       `json:"em_transito"`
	SoNosso         int       `json:"so_nosso"`
	SoBacen         int       `json:"so_bacen"`
	ValorDivergente int       `json:"valor_divergente"`
	Convergidas     int       `json:"convergidas_neste_ciclo"`
	Erro            string    `json:"erro,omitempty"`
}

func New(db *pg.DB, p pix.Service, cpi bacen.ContaPI, intervalo, janelaNosso, janelaBacen time.Duration) *Module {
	return &Module{
		db: db, pix: p, contaPI: cpi,
		intervalo: intervalo, janelaNosso: janelaNosso, janelaBacen: janelaBacen,
	}
}

func (m *Module) Nome() string { return "reconcile" }

func (m *Module) Rotas(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/reconciliacao", m.handleEstado)
	mux.HandleFunc("POST /v1/reconciliacao/executar", m.handleExecutar)
	mux.HandleFunc("POST /v1/reconciliacao/divergencias/{id}/resolver", m.handleResolver)
}

func (m *Module) Iniciar(ctx context.Context) {
	go func() {
		t := time.NewTicker(m.intervalo)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				m.executar(ctx)
			}
		}
	}()
}

// executar é um ciclo completo de conciliação: bate as duas listas por E2E ID.
func (m *Module) executar(ctx context.Context) {
	resumo := Resumo{ExecutadoEm: time.Now()}
	defer func() {
		m.mu.Lock()
		m.ultimo = resumo
		m.mu.Unlock()
	}()

	nossos, err := m.pix.Liquidados(ctx, 500)
	if err != nil {
		resumo.Erro = "falha ao listar liquidados do nosso livro: " + err.Error()
		return
	}
	movimentos, err := m.contaPI.ExtratoContaPI()
	if err != nil {
		// O extrato do BACEN indisponível não é divergência — é cegueira
		// temporária. Registramos e tentamos no próximo ciclo.
		resumo.Erro = "extrato da Conta PI indisponivel: " + err.Error()
		obs.Inc("reconciliacao_pi.extrato_indisponivel")
		return
	}

	doBacen := map[string]bacen.MovimentoContaPI{}
	for _, mv := range movimentos {
		if mv.Status == bacen.StatusLiquidado {
			doBacen[mv.E2EID] = mv
		}
	}
	doNosso := map[string]pix.PagamentoLiquidado{}
	for _, n := range nossos {
		doNosso[n.E2EID] = n
	}

	agora := time.Now()

	// Lado 1: o que NÓS dizemos que liquidou.
	for _, n := range nossos {
		mv, ok := doBacen[n.E2EID]
		switch {
		case !ok && agora.Sub(n.LiquidadoEm) <= m.janelaNosso:
			resumo.EmTransito++ // o evento pode estar a caminho: trânsito normal
		case !ok:
			resumo.SoNosso++
			valor := n.ValorCentavos
			aberta, err := store.Abrir(ctx, m.db.Pool, n.E2EID, TipoSoNosso,
				"nosso ledger registra liquidacao; extrato da Conta PI nao mostra o movimento apos a janela",
				&valor, nil)
			if err == nil && aberta {
				obs.Inc("reconciliacao_pi.divergencia_so_nosso")
				slog.Warn("reconciliacao PI: liquidado no nosso livro, ausente no BACEN", "e2e_id", n.E2EID)
			}
		case mv.ValorCentavos != n.ValorCentavos:
			resumo.ValorDivergente++
			vn, vb := n.ValorCentavos, mv.ValorCentavos
			aberta, err := store.Abrir(ctx, m.db.Pool, n.E2EID, TipoValorDivergente,
				"os dois livros tem o movimento, com valores diferentes", &vn, &vb)
			if err == nil && aberta {
				obs.Inc("reconciliacao_pi.divergencia_valor")
			}
		default:
			resumo.Bateu++
			// Se este E2E ID já teve investigação aberta, o ciclo a conclui:
			// os livros convergiram. Nada de "consertar" ledger — só o registro
			// honesto de que a investigação terminou.
			if err := store.ResolverConvergencia(ctx, m.db.Pool, n.E2EID,
				"os dois livros convergiram em ciclo posterior — causa provavel: atraso de propagacao"); err == nil {
				resumo.Convergidas++
			}
		}
	}

	// Lado 2: o que o BACEN diz que liquidou e nosso livro NÃO tem.
	// Este é o grave — não existe janela confortável aqui, só a folga técnica
	// mínima para o pacs.002/reconciliação de pendentes completar o registro.
	for e2e, mv := range doBacen {
		if _, ok := doNosso[e2e]; ok {
			continue
		}
		if agora.Sub(mv.LiquidadoEm) <= m.janelaBacen {
			resumo.EmTransito++
			continue
		}
		resumo.SoBacen++
		valor := mv.ValorCentavos
		aberta, err := store.Abrir(ctx, m.db.Pool, e2e, TipoSoBacen,
			"dinheiro se moveu em moeda de banco central e o nosso livro nao sabe — investigar AGORA",
			nil, &valor)
		if err == nil && aberta {
			obs.Inc("reconciliacao_pi.divergencia_so_bacen")
			slog.Error("reconciliacao PI: ALARME — movimento no BACEN ausente no nosso ledger", "e2e_id", e2e)
		}
	}

	obs.Inc("reconciliacao_pi.ciclo")
}

// AbertasPorTipo alimenta a fitness function contínua: SO_BACEN aberta ≠ 0
// significa incidente, não métrica.
func (m *Module) AbertasPorTipo(ctx context.Context) (map[string]int64, error) {
	return store.AbertasPorTipo(ctx, m.db.Pool)
}

// ---------------------------------------------------------------------------
// HTTP
// ---------------------------------------------------------------------------

func (m *Module) handleEstado(w http.ResponseWriter, r *http.Request) {
	m.mu.RLock()
	ultimo := m.ultimo
	m.mu.RUnlock()

	abertas, err := store.Abertas(r.Context(), m.db.Pool)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "ERRO_INTERNO", err.Error(), nil)
		return
	}
	recentes, err := store.Recentes(r.Context(), m.db.Pool, 20)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "ERRO_INTERNO", err.Error(), nil)
		return
	}

	httpx.JSON(w, http.StatusOK, map[string]any{
		"ultimo_ciclo":          ultimo,
		"janela_transito_s":     int(m.janelaNosso.Seconds()),
		"janela_bacen_s":        int(m.janelaBacen.Seconds()),
		"intervalo_s":           int(m.intervalo.Seconds()),
		"divergencias_abertas":  abertas,
		"divergencias_recentes": recentes,
		"regras_de_conduta": []string{
			"divergencia abre investigacao, NUNCA correcao automatica",
			"a correcao entra como lancamento NOVO, vinculado ao original — o passado nao se edita",
		},
	})
}

func (m *Module) handleExecutar(w http.ResponseWriter, r *http.Request) {
	m.executar(r.Context())
	m.mu.RLock()
	ultimo := m.ultimo
	m.mu.RUnlock()
	httpx.JSON(w, http.StatusOK, map[string]any{"ciclo": ultimo})
}

func (m *Module) handleResolver(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "ID_INVALIDO", "id numerico obrigatorio", nil)
		return
	}
	var req struct {
		Resolucao string `json:"resolucao"`
	}
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if req.Resolucao == "" {
		httpx.Fail(w, http.StatusBadRequest, "RESOLUCAO_OBRIGATORIA",
			"toda investigacao encerrada precisa registrar a conclusao — e, se houve correcao, "+
				"ela foi um lancamento novo no ledger, nunca uma edicao", nil)
		return
	}
	ok, err := store.ResolverPorID(r.Context(), m.db.Pool, id, req.Resolucao)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "ERRO_INTERNO", err.Error(), nil)
		return
	}
	if !ok {
		httpx.Fail(w, http.StatusNotFound, "DIVERGENCIA_NAO_ABERTA", "divergencia inexistente ou ja resolvida", nil)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"resolvida": id, "resolucao": req.Resolucao})
}
