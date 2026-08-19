// Package store guarda o SQL das divergências de reconciliação.
package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type Divergencia struct {
	ID          int64      `json:"id"`
	E2EID       string     `json:"e2e_id"`
	Tipo        string     `json:"tipo"`
	Detalhe     string     `json:"detalhe"`
	ValorNosso  *int64     `json:"valor_nosso,omitempty"`
	ValorBacen  *int64     `json:"valor_bacen,omitempty"`
	Status      string     `json:"status"`
	AbertaEm    time.Time  `json:"aberta_em"`
	ResolvidaEm *time.Time `json:"resolvida_em,omitempty"`
	Resolucao   string     `json:"resolucao,omitempty"`
}

// Abrir registra a divergência UMA vez (e2e_id + tipo são únicos): a
// reconciliação roda em ciclo e não pode abrir a mesma investigação N vezes.
func Abrir(ctx context.Context, q Querier, e2e, tipo, detalhe string, valorNosso, valorBacen *int64) (bool, error) {
	tag, err := q.Exec(ctx, `
		INSERT INTO recon_divergences (e2e_id, tipo, detalhe, valor_nosso, valor_bacen)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (e2e_id, tipo) DO NOTHING`,
		e2e, tipo, detalhe, valorNosso, valorBacen)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ResolverConvergencia fecha divergências de um E2E ID cuja investigação o
// próprio ciclo concluiu: os dois livros passaram a bater (ex.: era atraso de
// propagação, ou a reconciliação de pendentes da Aula 1 completou o registro).
func ResolverConvergencia(ctx context.Context, q Querier, e2e, resolucao string) error {
	_, err := q.Exec(ctx, `
		UPDATE recon_divergences
		   SET status = 'RESOLVIDA', resolvida_em = now(), resolucao = $2
		 WHERE e2e_id = $1 AND status = 'ABERTA'`, e2e, resolucao)
	return err
}

func ResolverPorID(ctx context.Context, q Querier, id int64, resolucao string) (bool, error) {
	tag, err := q.Exec(ctx, `
		UPDATE recon_divergences
		   SET status = 'RESOLVIDA', resolvida_em = now(), resolucao = $2
		 WHERE id = $1 AND status = 'ABERTA'`, id, resolucao)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func Abertas(ctx context.Context, q Querier) ([]Divergencia, error) {
	return listar(ctx, q, `WHERE status = 'ABERTA' ORDER BY aberta_em`)
}

func Recentes(ctx context.Context, q Querier, limite int) ([]Divergencia, error) {
	rows, err := q.Query(ctx, `
		SELECT id, e2e_id, tipo, detalhe, valor_nosso, valor_bacen, status, aberta_em, resolvida_em, COALESCE(resolucao,'')
		  FROM recon_divergences ORDER BY aberta_em DESC LIMIT $1`, limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scan(rows)
}

func listar(ctx context.Context, q Querier, sufixo string) ([]Divergencia, error) {
	rows, err := q.Query(ctx, `
		SELECT id, e2e_id, tipo, detalhe, valor_nosso, valor_bacen, status, aberta_em, resolvida_em, COALESCE(resolucao,'')
		  FROM recon_divergences `+sufixo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scan(rows)
}

func scan(rows pgx.Rows) ([]Divergencia, error) {
	var out []Divergencia
	for rows.Next() {
		var d Divergencia
		if err := rows.Scan(&d.ID, &d.E2EID, &d.Tipo, &d.Detalhe, &d.ValorNosso, &d.ValorBacen,
			&d.Status, &d.AbertaEm, &d.ResolvidaEm, &d.Resolucao); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// AbertasPorTipo alimenta a fitness function: SO_BACEN aberta = alarme.
func AbertasPorTipo(ctx context.Context, q Querier) (map[string]int64, error) {
	rows, err := q.Query(ctx, `
		SELECT tipo, count(*) FROM recon_divergences WHERE status = 'ABERTA' GROUP BY tipo`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]int64{}
	for rows.Next() {
		var tipo string
		var n int64
		if err := rows.Scan(&tipo, &n); err != nil {
			return nil, err
		}
		out[tipo] = n
	}
	return out, rows.Err()
}
