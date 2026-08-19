package statement

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wheslleyrimar/techpix/internal/modules/ledger"
	"github.com/wheslleyrimar/techpix/internal/modules/outbox"
	"github.com/wheslleyrimar/techpix/internal/modules/statement/internal/store"
	"github.com/wheslleyrimar/techpix/internal/platform/httpx"
	"github.com/wheslleyrimar/techpix/internal/platform/money"
	"github.com/wheslleyrimar/techpix/internal/platform/obs"
	"github.com/wheslleyrimar/techpix/internal/platform/pg"
)

const cursorNome = "statement"

// Module é o lado da LEITURA do CQRS — agora de verdade (Aula 2 · §5.4).
//
// Na Aula 1 este módulo fazia polling no log do ledger. Na Aula 2 ele virou um
// CONSUMIDOR do outbox: os eventos TransacaoRegistrada chegam pelo relay e
// materializam dois read models:
//
//	balances_projection / statement_entries  ->  a "réplica Postgres" (extrato, SQL rico)
//	cache em memória                         ->  o "Redis" (saldo exibido, leitura em µs)
//
// Os dois são PROJEÇÃO: apagou, reconstrói do log. O ledger nunca fica sabendo
// que eles existem.
type Module struct {
	db     *pg.DB
	ledger ledger.Service

	// O "Redis" da aula: chave-valor em memória, atualizado POR EVENTO
	// (invalidação por evento, não por TTL — §7, o quadro de caches).
	// Reconstruível: um miss lê da projeção e aquece.
	cacheMu    sync.RWMutex
	cacheSaldo map[string]money.Cents
}

var _ Service = (*Module)(nil)
var _ outbox.Consumidor = (*Module)(nil)

func New(db *pg.DB, l ledger.Service) *Module {
	return &Module{db: db, ledger: l, cacheSaldo: map[string]money.Cents{}}
}

func (m *Module) Nome() string           { return "statement" }
func (m *Module) NomeConsumidor() string { return "statement (extrato + saldo exibido)" }

func (m *Module) Rotas(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/contas/{codigo}/saldo", m.handleSaldo)
	mux.HandleFunc("GET /v1/contas/{codigo}/extrato", m.handleExtrato)
	mux.HandleFunc("GET /v1/projecao", m.handleProjecao)
}

// ---------------------------------------------------------------------------
// Consumidor do outbox: o evento vira extrato, saldo projetado e cache.
// ---------------------------------------------------------------------------

// Processar PRECISA ser idempotente: o relay entrega "pelo menos uma vez".
// A defesa é dupla: ON CONFLICT DO NOTHING no extrato, e o last_entry_id na
// projeção de saldo — um lançamento já aplicado nunca é somado de novo.
func (m *Module) Processar(ctx context.Context, e outbox.Evento) error {
	if e.Tipo != ledger.EventoTransacaoRegistrada {
		return nil
	}

	var ev ledger.EventoTransacao
	if err := json.Unmarshal(e.Payload, &ev); err != nil {
		return err
	}

	quentes := map[string]money.Cents{}

	err := m.db.InReadCommittedTx(ctx, func(tx pg.Tx) error {
		var maiorID int64
		for _, l := range ev.Lancamentos {
			proj, err := store.BuscarProjecaoPorID(ctx, tx, l.ContaID)
			if err != nil {
				return err
			}
			if l.LancamentoID <= proj.UltimoLancamento {
				continue // replay: este lançamento já foi projetado
			}

			assinado := int64(l.Valor)
			if l.Direcao == ledger.Debito {
				assinado = -assinado
			}
			if l.Natureza == "ATIVO" { // ativo tem saldo devedor
				assinado = -assinado
			}
			saldo := proj.SaldoCentavos + assinado

			bruto := store.LancamentoBruto{
				ID: l.LancamentoID, ContaID: l.ContaID, ContaCodigo: l.Conta,
				Natureza: l.Natureza, TransacaoID: ev.TransacaoID, E2EID: ev.E2EID,
				Tipo: ev.Tipo, Descricao: ev.Descricao, Direcao: string(l.Direcao),
				ValorCentavos: int64(l.Valor), OcorridoEm: ev.OcorridoEm,
			}
			if err := store.InserirExtrato(ctx, tx, bruto, assinado, saldo); err != nil {
				return err
			}
			if err := store.AplicarSaldo(ctx, tx, l.ContaID, saldo, l.LancamentoID); err != nil {
				return err
			}

			quentes[l.Conta] = money.Cents(saldo)
			if l.LancamentoID > maiorID {
				maiorID = l.LancamentoID
			}
		}

		if maiorID > 0 {
			if err := store.AvancarCursorAte(ctx, tx, cursorNome, maiorID); err != nil {
				return err
			}
		}
		obs.Add("projecao.lancamentos", int64(len(ev.Lancamentos)))
		return nil
	})
	if err != nil {
		return err
	}

	// O cache só aquece DEPOIS do commit da projeção: cache nunca fica na
	// frente do read model que o reconstrói.
	m.cacheMu.Lock()
	for conta, saldo := range quentes {
		m.cacheSaldo[conta] = saldo
	}
	m.cacheMu.Unlock()
	return nil
}

// ---------------------------------------------------------------------------
// Leituras eventuais
// ---------------------------------------------------------------------------

// SaldoCache é a leitura "Redis": memória, microssegundos, zero I/O.
// Miss aquece da projeção — cache-aside sobre o próprio read model.
func (m *Module) SaldoCache(ctx context.Context, conta string) (money.Cents, bool, error) {
	m.cacheMu.RLock()
	v, ok := m.cacheSaldo[conta]
	m.cacheMu.RUnlock()
	if ok {
		return v, true, nil
	}

	p, err := store.BuscarProjecao(ctx, m.db.Pool, conta)
	if err != nil {
		return 0, false, err
	}
	m.cacheMu.Lock()
	m.cacheSaldo[conta] = money.Cents(p.SaldoCentavos)
	m.cacheMu.Unlock()
	return money.Cents(p.SaldoCentavos), false, nil
}

func (m *Module) SaldoEventual(ctx context.Context, conta string) (*SaldoProjetado, error) {
	p, err := store.BuscarProjecao(ctx, m.db.Pool, conta)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ledger.ErrContaDesconhecida
		}
		return nil, err
	}
	return &SaldoProjetado{
		ContaCodigo:      conta,
		SaldoCentavos:    money.Cents(p.SaldoCentavos),
		Saldo:            money.Cents(p.SaldoCentavos).BRL(),
		UltimoLancamento: p.UltimoLancamento,
		AtualizadoEm:     p.AtualizadoEm,
		AtrasoMs:         float64(time.Since(p.AtualizadoEm).Microseconds()) / 1000,
	}, nil
}

func (m *Module) Extrato(ctx context.Context, conta string, limite int) ([]LinhaExtrato, error) {
	if limite <= 0 || limite > 200 {
		limite = 20
	}
	ls, err := store.Extrato(ctx, m.db.Pool, conta, limite)
	if err != nil {
		return nil, err
	}
	out := make([]LinhaExtrato, 0, len(ls))
	for _, l := range ls {
		out = append(out, LinhaExtrato{
			LancamentoID: l.LancamentoID, E2EID: l.E2EID, Tipo: l.Tipo, Descricao: l.Descricao,
			Direcao: l.Direcao, ValorCentavos: money.Cents(l.ValorCentavos),
			Valor: money.Cents(l.ValorCentavos).BRL(), SaldoApos: money.Cents(l.SaldoApos).BRL(),
			OcorridoEm: l.OcorridoEm, ProjetadoEm: l.ProjetadoEm,
		})
	}
	return out, nil
}

func (m *Module) Defasagem(ctx context.Context) (int64, error) {
	return store.Defasagem(ctx, m.db.Pool)
}

// Perdidos conta lançamentos que já deveriam ter sido projetados e não foram:
// a assinatura de um evento perdido por escrita dupla (§5.3).
func (m *Module) Perdidos(ctx context.Context) (int64, error) {
	return store.PerdidosAlem(ctx, m.db.Pool, 5*time.Second)
}

// ---------------------------------------------------------------------------
// HTTP
// ---------------------------------------------------------------------------

// handleSaldo agora devolve TRÊS leituras lado a lado: forte (o ledger),
// eventual (a "réplica Postgres") e cache (o "Redis"). Cada uma com custo e
// staleness próprios — o triângulo do quadro de caches da §7.
func (m *Module) handleSaldo(w http.ResponseWriter, r *http.Request) {
	codigo := r.PathValue("codigo")

	forte, err := m.ledger.SaldoForte(r.Context(), codigo)
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "CONTA_DESCONHECIDA", err.Error(), nil)
		return
	}

	eventual, err := m.SaldoEventual(r.Context(), codigo)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "ERRO_INTERNO", err.Error(), nil)
		return
	}

	iniCache := time.Now()
	cache, hit, err := m.SaldoCache(r.Context(), codigo)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "ERRO_INTERNO", err.Error(), nil)
		return
	}
	cacheUs := float64(time.Since(iniCache).Nanoseconds()) / 1000

	defasagem, _ := m.Defasagem(r.Context())

	httpx.JSON(w, http.StatusOK, map[string]any{
		"conta": codigo,
		"forte": map[string]any{
			"saldo_centavos": forte,
			"saldo":          forte.BRL(),
			"fonte":          "SUM sobre o log de lancamentos (SERIALIZABLE)",
			"uso":            "e este saldo, e apenas este, que autoriza um pagamento",
		},
		"eventual": map[string]any{
			"saldo_centavos":           eventual.SaldoCentavos,
			"saldo":                    eventual.Saldo,
			"fonte":                    "balances_projection — alimentada por evento via outbox/relay",
			"ms_desde_ultima_projecao": eventual.AtrasoMs,
			"uso":                      "extrato, consultas ricas com SQL",
		},
		"cache": map[string]any{
			"saldo_centavos": cache,
			"saldo":          cache.BRL(),
			"fonte":          "mapa em memoria (no lugar do Redis) — projecao por evento, reconstruivel",
			"hit":            hit,
			"latencia_us":    cacheUs,
			"uso":            "saldo exibido no app: leitura em microssegundos, staleness = lag do relay",
		},
		"divergencia_centavos":       forte - eventual.SaldoCentavos,
		"lancamentos_nao_projetados": defasagem,
		"nota": "ADR-003 (Outbox + CQRS): escrita forte e sincrona; leitura eventual, " +
			"100-300ms atras, escalando sozinha. A divergencia temporaria e a ESCOLHA, nao o defeito.",
	})
}

func (m *Module) handleExtrato(w http.ResponseWriter, r *http.Request) {
	limite, _ := strconv.Atoi(r.URL.Query().Get("limite"))
	ls, err := m.Extrato(r.Context(), r.PathValue("codigo"), limite)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "ERRO_INTERNO", err.Error(), nil)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"conta":        r.PathValue("codigo"),
		"linhas":       ls,
		"consistencia": "eventual (alimentado por evento, via outbox -> relay)",
	})
}

func (m *Module) handleProjecao(w http.ResponseWriter, r *http.Request) {
	defasagem, err := m.Defasagem(r.Context())
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "ERRO_INTERNO", err.Error(), nil)
		return
	}

	m.cacheMu.RLock()
	tamanhoCache := len(m.cacheSaldo)
	m.cacheMu.RUnlock()

	httpx.JSON(w, http.StatusOK, map[string]any{
		"lancamentos_nao_projetados": defasagem,
		"contas_no_cache":            tamanhoCache,
		"nota": "se estas tabelas (e o cache) forem apagadas, o sistema se reconstroi do log. " +
			"Se `entries` for apagada, acabou. Essa assimetria e o ponto do CQRS. " +
			"ATENCAO aula 2: no modo escrita_dupla, um evento perdido deixa esta defasagem presa > 0 para sempre — " +
			"e a fitness function acusa.",
	})
}
