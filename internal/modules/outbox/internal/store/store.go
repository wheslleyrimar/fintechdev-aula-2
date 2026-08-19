// Package store guarda o SQL do outbox. Sob `outbox/internal/` de propósito:
// nenhum outro módulo lê a tabela de eventos por fora — nem para "dar uma
// olhadinha". Quem quer eventos, assina o relay.
package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type Evento struct {
	ID       int64
	Tipo     string
	E2EID    string
	Payload  json.RawMessage
	CriadoEm time.Time
}

func Inserir(ctx context.Context, q Querier, tipo, e2eID string, payload []byte) error {
	var e2e *string
	if e2eID != "" {
		e2e = &e2eID
	}
	_, err := q.Exec(ctx,
		`INSERT INTO outbox (event_type, e2e_id, payload) VALUES ($1, $2, $3)`,
		tipo, e2e, payload)
	return err
}

// NaoPublicados devolve o lote mais antigo ainda não publicado, em ordem.
// A ordem importa: os read models aplicam os fatos na sequência em que
// aconteceram, como uma réplica aplicaria o WAL.
func NaoPublicados(ctx context.Context, q Querier, limite int) ([]Evento, error) {
	rows, err := q.Query(ctx, `
		SELECT id, event_type, COALESCE(e2e_id,''), payload, created_at
		  FROM outbox
		 WHERE published_at IS NULL
		 ORDER BY id
		 LIMIT $1`, limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Evento
	for rows.Next() {
		var e Evento
		if err := rows.Scan(&e.ID, &e.Tipo, &e.E2EID, &e.Payload, &e.CriadoEm); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func MarcarPublicado(ctx context.Context, q Querier, id int64) error {
	_, err := q.Exec(ctx, `UPDATE outbox SET published_at = now() WHERE id = $1`, id)
	return err
}

type Estado struct {
	Pendentes        int64
	Publicados       int64
	MaisAntigoMs     float64
	UltimoPublicado  int64
}

// EstadoAtual mede a saúde do pipeline: quantos eventos esperam o relay e há
// quanto tempo o mais antigo espera. Este número É a "consistência eventual"
// da borda, em milissegundos.
func EstadoAtual(ctx context.Context, q Querier) (*Estado, error) {
	var e Estado
	err := q.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE published_at IS NULL),
		       COUNT(*) FILTER (WHERE published_at IS NOT NULL),
		       COALESCE(EXTRACT(EPOCH FROM (now() - MIN(created_at) FILTER (WHERE published_at IS NULL))) * 1000, 0),
		       COALESCE(MAX(id) FILTER (WHERE published_at IS NOT NULL), 0)
		  FROM outbox`).
		Scan(&e.Pendentes, &e.Publicados, &e.MaisAntigoMs, &e.UltimoPublicado)
	return &e, err
}

// Recentes lista os últimos eventos para o painel mostrar o log fluindo.
func Recentes(ctx context.Context, q Querier, limite int) ([]map[string]any, error) {
	rows, err := q.Query(ctx, `
		SELECT id, event_type, COALESCE(e2e_id,''), payload, created_at, published_at
		  FROM outbox ORDER BY id DESC LIMIT $1`, limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []map[string]any
	for rows.Next() {
		var (
			id          int64
			tipo, e2e   string
			payload     json.RawMessage
			criadoEm    time.Time
			publicadoEm *time.Time
		)
		if err := rows.Scan(&id, &tipo, &e2e, &payload, &criadoEm, &publicadoEm); err != nil {
			return nil, err
		}
		item := map[string]any{
			"id": id, "tipo": tipo, "e2e_id": e2e,
			"payload": payload, "criado_em": criadoEm,
		}
		if publicadoEm != nil {
			item["publicado_em"] = *publicadoEm
			item["latencia_publicacao_ms"] = float64(publicadoEm.Sub(criadoEm).Microseconds()) / 1000
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
