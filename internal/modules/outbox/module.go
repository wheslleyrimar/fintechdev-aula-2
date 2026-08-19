package outbox

import (
	"context"
	"encoding/json"
	"log/slog"
	"math/rand"
	"net/http"
	"time"

	"github.com/wheslleyrimar/techpix/internal/modules/outbox/internal/store"
	"github.com/wheslleyrimar/techpix/internal/platform/httpx"
	"github.com/wheslleyrimar/techpix/internal/platform/obs"
	"github.com/wheslleyrimar/techpix/internal/platform/pg"
	"github.com/wheslleyrimar/techpix/internal/platform/tune"
)

type Module struct {
	db      *pg.DB
	knobs   *tune.Estado
	consumi []Consumidor

	intervalo time.Duration
	lote      int
	// atraso proposital do relay: torna a janela eventual VISÍVEL em aula,
	// como o PROJECTOR_LAG_MS fazia na Aula 1. Em produção seria ~0.
	atraso time.Duration
}

var _ Service = (*Module)(nil)

func New(db *pg.DB, knobs *tune.Estado, intervalo, atraso time.Duration, lote int) *Module {
	if lote <= 0 {
		lote = 200
	}
	return &Module{db: db, knobs: knobs, intervalo: intervalo, atraso: atraso, lote: lote}
}

func (m *Module) Nome() string { return "outbox" }

func (m *Module) Rotas(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/outbox", m.handleEstado)
	mux.HandleFunc("GET /v1/outbox/eventos", m.handleEventos)
}

func (m *Module) Assinar(c Consumidor) {
	m.consumi = append(m.consumi, c)
	slog.Info("consumidor assinado no outbox", "consumidor", c.NomeConsumidor())
}

// ---------------------------------------------------------------------------
// Escrita — chamada por quem grava fatos (o ledger), DENTRO da transação dele
// ---------------------------------------------------------------------------

func (m *Module) GravarTx(ctx context.Context, tx pg.Tx, tipo, e2eID string, payload any) error {
	corpo, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	modo, perda := m.knobs.OutboxAtual()
	if modo == tune.OutboxEscritaDupla {
		// ===== A DEMO DO BUG (§5.3) =====
		// Nada entra na transação. "Publicamos na fila" depois do commit, como
		// dois passos separados — exatamente o dual write que o padrão evita.
		// Duas falhas moram aqui:
		//   1. o processo pode cair (aqui, `perda`) entre o commit e o publish
		//      -> fato sem evento: o extrato NUNCA fica sabendo;
		//   2. se a transação der rollback DEPOIS de agendarmos, publicamos um
		//      evento de um fato que não existe -> evento fantasma.
		// O modo transacional elimina as duas por construção.
		go func() {
			time.Sleep(20 * time.Millisecond) // "depois do commit", otimisticamente
			if rand.Float64() < perda {
				obs.Inc("outbox.escrita_dupla_evento_perdido")
				slog.Warn("escrita dupla: evento PERDIDO entre o commit e o publish",
					"tipo", tipo, "e2e_id", e2eID)
				return
			}
			m.entregar(context.Background(), Evento{
				ID: -1, Tipo: tipo, E2EID: e2eID, Payload: corpo, CriadoEm: time.Now(),
			})
			obs.Inc("outbox.escrita_dupla_publicado")
		}()
		return nil
	}

	// ===== O PADRÃO (§5.3) =====
	// Evento e fato na MESMA transação: ou os dois, ou nenhum.
	if err := store.Inserir(ctx, tx, tipo, e2eID, corpo); err != nil {
		return err
	}
	obs.Inc("outbox.gravado")
	return nil
}

// ---------------------------------------------------------------------------
// Relay — o poller que publica. Caminho de maturidade: poller -> Debezium (CDC).
// ---------------------------------------------------------------------------

func (m *Module) Iniciar(ctx context.Context) {
	go func() {
		t := time.NewTicker(m.intervalo)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := m.publicar(ctx); err != nil && ctx.Err() == nil {
					slog.Error("relay do outbox falhou", "erro", err)
				}
			}
		}
	}()
}

func (m *Module) publicar(ctx context.Context) error {
	eventos, err := store.NaoPublicados(ctx, m.db.Pool, m.lote)
	if err != nil || len(eventos) == 0 {
		return err
	}

	if m.atraso > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.atraso):
		}
	}

	for _, ev := range eventos {
		e := Evento{ID: ev.ID, Tipo: ev.Tipo, E2EID: ev.E2EID, Payload: ev.Payload, CriadoEm: ev.CriadoEm}
		if err := m.entregar(ctx, e); err != nil {
			// Não marca publicado: o evento volta no próximo tique. Entrega
			// "pelo menos uma vez" — e é por isso que consumidor é idempotente.
			slog.Warn("relay: consumidor falhou; evento sera reentregue", "evento", ev.ID, "erro", err)
			return nil
		}
		if err := store.MarcarPublicado(ctx, m.db.Pool, ev.ID); err != nil {
			return err
		}
		obs.Inc("outbox.publicado")
		obs.Observe("outbox.latencia_publicacao", time.Since(ev.CriadoEm))
	}
	return nil
}

func (m *Module) entregar(ctx context.Context, e Evento) error {
	for _, c := range m.consumi {
		if err := c.Processar(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

// Pendencia alimenta a fitness function contínua: quantos eventos esperam o
// relay e há quanto tempo o mais antigo espera.
func (m *Module) Pendencia(ctx context.Context) (pendentes int64, maisAntigoMs float64, err error) {
	e, err := store.EstadoAtual(ctx, m.db.Pool)
	if err != nil {
		return 0, 0, err
	}
	return e.Pendentes, e.MaisAntigoMs, nil
}

// ---------------------------------------------------------------------------
// HTTP — inspeção do pipeline, para o painel e para a aula
// ---------------------------------------------------------------------------

func (m *Module) handleEstado(w http.ResponseWriter, r *http.Request) {
	e, err := store.EstadoAtual(r.Context(), m.db.Pool)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "ERRO_INTERNO", err.Error(), nil)
		return
	}
	modo, perda := m.knobs.OutboxAtual()
	consumidores := make([]string, 0, len(m.consumi))
	for _, c := range m.consumi {
		consumidores = append(consumidores, c.NomeConsumidor())
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"modo":                 modo,
		"escrita_dupla_perda":  perda,
		"pendentes":            e.Pendentes,
		"publicados":           e.Publicados,
		"mais_antigo_ms":       e.MaisAntigoMs,
		"relay_intervalo_ms":   m.intervalo.Milliseconds(),
		"relay_atraso_prop_ms": m.atraso.Milliseconds(),
		"consumidores":         consumidores,
		"nota": "no lugar do Kafka: barramento em memoria com os mesmos papeis. " +
			"No lugar do Debezium: um poller — comece assim, migre para CDC quando a latencia virar problema MEDIDO.",
	})
}

func (m *Module) handleEventos(w http.ResponseWriter, r *http.Request) {
	eventos, err := store.Recentes(r.Context(), m.db.Pool, 30)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "ERRO_INTERNO", err.Error(), nil)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"eventos": eventos})
}
