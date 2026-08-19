// As fitness functions DISPARADAS da Aula 2 (§2): rodam a cada mudança, no CI,
// e quebram o build se uma característica arquitetural for violada.
//
//	o evento nasce na MESMA transação do fato (Outbox, §5.3)
//	rollback do fato = rollback do evento (sem evento fantasma)
//	no modo escrita_dupla, NADA entra na outbox (é o bug, demonstrável)
//	o consumidor de projeção é idempotente (entrega "pelo menos uma vez")
package tests

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wheslleyrimar/techpix/internal/modules/ledger"
	"github.com/wheslleyrimar/techpix/internal/modules/outbox"
	"github.com/wheslleyrimar/techpix/internal/modules/statement"
	"github.com/wheslleyrimar/techpix/internal/platform/ids"
	"github.com/wheslleyrimar/techpix/internal/platform/money"
	"github.com/wheslleyrimar/techpix/internal/platform/tune"
)

// outboxTransacional monta um módulo de outbox no modo correto, sem relay
// rodando: os testes inspecionam a tabela diretamente.
func outboxTransacional() *outbox.Module {
	return outbox.New(db, tune.New(), time.Hour, 0, 100)
}

func contarEventos(t *testing.T, e2e string) int64 {
	t.Helper()
	var n int64
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM outbox WHERE e2e_id = $1`, e2e).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ---------------------------------------------------------------------------
// FITNESS Aula 2 · #1 — fato e evento são atômicos
// ---------------------------------------------------------------------------

func TestOutboxEventoNasceNaMesmaTransacaoDoFato(t *testing.T) {
	c := novoCenario(t, 10_000)
	e2e := ids.NewE2EID("00000001", time.Now())

	if _, err := c.ledger.Registrar(context.Background(), ledger.PedidoTransacao{
		E2EID: e2e,
		Tipo:  "pix_reserva",
		Lancamentos: []ledger.Lancamento{
			{Conta: c.Carteira, Direcao: ledger.Debito, Valor: 1_000},
			{Conta: c.Destino, Direcao: ledger.Credito, Valor: 1_000},
		},
	}); err != nil {
		t.Fatalf("reserva deveria passar: %v", err)
	}

	if n := contarEventos(t, e2e); n != 1 {
		t.Fatalf("o fato existe mas deveria existir exatamente 1 evento na outbox; ha %d", n)
	}
}

func TestOutboxRollbackDoFatoDescartaOEvento(t *testing.T) {
	c := novoCenario(t, 1_000) // R$ 10,00
	e2e := ids.NewE2EID("00000001", time.Now())

	// Débito maior que o saldo: a transação INTEIRA volta — lançamentos E evento.
	_, err := c.ledger.Registrar(context.Background(), ledger.PedidoTransacao{
		E2EID: e2e,
		Tipo:  "pix_reserva",
		Lancamentos: []ledger.Lancamento{
			{Conta: c.Carteira, Direcao: ledger.Debito, Valor: 99_000},
			{Conta: c.Destino, Direcao: ledger.Credito, Valor: 99_000},
		},
	})
	if !errors.Is(err, ledger.ErrSaldoInsuficiente) {
		t.Fatalf("esperava recusa por saldo, veio %v", err)
	}

	if n := contarEventos(t, e2e); n != 0 {
		t.Fatalf("EVENTO FANTASMA: o fato nao existe mas ha %d eventos na outbox", n)
	}
}

// ---------------------------------------------------------------------------
// FITNESS Aula 2 · #2 — escrita dupla é exatamente o que o padrão elimina
// ---------------------------------------------------------------------------

func TestEscritaDuplaNaoPassaPelaTransacao(t *testing.T) {
	knobs := tune.New()
	modo := tune.OutboxEscritaDupla
	perda := 1.0 // "publica depois do commit" e SEMPRE se perde — o pior caso
	knobs.Aplicar(tune.Mudanca{OutboxModo: &modo, EscritaDuplaPerda: &perda})

	led := ledger.New(db, "optimistic", outbox.New(db, knobs, time.Hour, 0, 100))
	c := novoCenario(t, 10_000)
	e2e := ids.NewE2EID("00000001", time.Now())

	if _, err := led.Registrar(context.Background(), ledger.PedidoTransacao{
		E2EID: e2e,
		Tipo:  "pix_reserva",
		Lancamentos: []ledger.Lancamento{
			{Conta: c.Carteira, Direcao: ledger.Debito, Valor: 500},
			{Conta: c.Destino, Direcao: ledger.Credito, Valor: 500},
		},
	}); err != nil {
		t.Fatalf("reserva deveria passar: %v", err)
	}

	// O fato existe; o evento não está na outbox (foi "publicado por fora" e
	// se perdeu). É o estado inconsistente silencioso que a §5.3 descreve —
	// e que o modo transacional torna impossível por construção.
	if n := contarEventos(t, e2e); n != 0 {
		t.Fatalf("no modo escrita_dupla nada deveria entrar na outbox; ha %d", n)
	}
}

// ---------------------------------------------------------------------------
// FITNESS Aula 2 · #3 — o consumidor de projeção é idempotente
// ---------------------------------------------------------------------------

func TestProjecaoPorEventoEhIdempotente(t *testing.T) {
	c := novoCenario(t, 10_000)
	ctx := context.Background()

	// Um fato real, para termos IDs de conta e lançamento verdadeiros.
	e2e := ids.NewE2EID("00000001", time.Now())
	tr, err := c.ledger.Registrar(ctx, ledger.PedidoTransacao{
		E2EID: e2e,
		Tipo:  "pix_reserva",
		Lancamentos: []ledger.Lancamento{
			{Conta: c.Carteira, Direcao: ledger.Debito, Valor: 2_500},
			{Conta: c.Destino, Direcao: ledger.Credito, Valor: 2_500},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var contaID string
	if err := db.Pool.QueryRow(ctx, `SELECT id::text FROM accounts WHERE code = $1`, c.Destino).Scan(&contaID); err != nil {
		t.Fatal(err)
	}
	var lancID int64
	for _, l := range tr.Lancamentos {
		if l.Conta == c.Destino {
			lancID = l.ID
		}
	}

	evento := ledger.EventoTransacao{
		TransacaoID: tr.ID, E2EID: e2e, Tipo: "pix_reserva",
		Descricao: "teste idempotencia", OcorridoEm: tr.OcorridoEm,
		Lancamentos: []ledger.EventoLancamento{{
			LancamentoID: lancID, ContaID: contaID, Conta: c.Destino,
			Natureza: "PASSIVO", Direcao: ledger.Credito, Valor: 2_500,
		}},
	}
	payload, _ := json.Marshal(evento)
	entrega := outbox.Evento{ID: 1, Tipo: ledger.EventoTransacaoRegistrada, E2EID: e2e, Payload: payload, CriadoEm: time.Now()}

	st := statement.New(db, c.ledger)

	// O relay entrega "pelo menos uma vez": processar DUAS vezes não pode
	// somar duas vezes.
	if err := st.Processar(ctx, entrega); err != nil {
		t.Fatal(err)
	}
	if err := st.Processar(ctx, entrega); err != nil {
		t.Fatal(err)
	}

	eventual, err := st.SaldoEventual(ctx, c.Destino)
	if err != nil {
		t.Fatal(err)
	}
	if eventual.SaldoCentavos != money.Cents(2_500) {
		t.Fatalf("replay somou de novo: saldo eventual %s (esperado R$ 25,00)", eventual.Saldo)
	}
}

// ---------------------------------------------------------------------------
// Compilação de sanidade: o Publicador do ledger é satisfeito pelo outbox real.
// ---------------------------------------------------------------------------

var _ ledger.Publicador = (*outbox.Module)(nil)
var _ outbox.Consumidor = (*statement.Module)(nil)
