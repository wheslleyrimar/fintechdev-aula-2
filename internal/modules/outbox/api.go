// Package outbox implementa o Transactional Outbox (Aula 2 · §5.3).
//
// O problema que ele mata chama-se DUAL WRITE: gravar no banco e publicar numa
// fila como duas operações separadas deixa uma janela de falha real — o sistema
// grava, cai antes de publicar, e o fato existe sem que ninguém nunca saiba.
//
// A solução: o evento é gravado NA MESMA transação ACID do fato. Um processo
// separado (o relay) lê a tabela e publica depois, de forma assíncrona. No
// lugar do Kafka desta aula, um barramento em memória com os mesmos papéis;
// no lugar do Debezium, um poller — o caminho de maturidade é poller → CDC,
// e a recomendação honesta da aula é começar pelo poller.
package outbox

import (
	"context"
	"encoding/json"
	"time"

	"github.com/wheslleyrimar/techpix/internal/platform/pg"
)

// Evento é um fato de domínio já acontecido, pronto para ser propagado.
type Evento struct {
	ID       int64           `json:"id"`
	Tipo     string          `json:"tipo"`
	E2EID    string          `json:"e2e_id,omitempty"`
	Payload  json.RawMessage `json:"payload"`
	CriadoEm time.Time       `json:"criado_em"`
}

// Consumidor é quem recebe eventos do relay: read models, reconciliação, feed.
// Processar PRECISA ser idempotente: o relay entrega "pelo menos uma vez" —
// se o processo cair entre entregar e marcar publicado, o evento volta.
type Consumidor interface {
	NomeConsumidor() string
	Processar(ctx context.Context, e Evento) error
}

// Service é o contrato público do módulo.
type Service interface {
	// GravarTx grava o evento DENTRO da transação do chamador — o coração do
	// padrão. No modo escrita_dupla (demo do bug), ignora a transação e publica
	// depois do commit, com probabilidade de perda configurável.
	GravarTx(ctx context.Context, tx pg.Tx, tipo, e2eID string, payload any) error

	// Assinar registra um consumidor. Composição acontece no main.go, como toda
	// dependência entre módulos deste monólito.
	Assinar(c Consumidor)
}
