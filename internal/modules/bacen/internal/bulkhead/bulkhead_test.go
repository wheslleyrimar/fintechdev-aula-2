package bulkhead

import (
	"errors"
	"testing"
)

// O compartimento estanque: N cabem, o (N+1)-ésimo falha RÁPIDO — nunca espera.
func TestBulkheadFalhaRapidoQuandoCheio(t *testing.T) {
	b := New()

	for i := 0; i < 3; i++ {
		if err := b.Adquirir(3); err != nil {
			t.Fatalf("slot %d deveria caber: %v", i, err)
		}
	}
	if err := b.Adquirir(3); !errors.Is(err, ErrCheio) {
		t.Fatalf("o 4o deveria ser recusado com ErrCheio, veio %v", err)
	}

	b.Liberar()
	if err := b.Adquirir(3); err != nil {
		t.Fatalf("apos liberar, deveria caber de novo: %v", err)
	}
}

// A capacidade é lida NA HORA: a aula aperta e afrouxa o bulkhead ao vivo.
func TestBulkheadRespeitaCapacidadeDinamica(t *testing.T) {
	b := New()
	if err := b.Adquirir(1); err != nil {
		t.Fatal(err)
	}
	if err := b.Adquirir(1); !errors.Is(err, ErrCheio) {
		t.Fatal("capacidade 1: o segundo nao cabe")
	}
	// a mesma instância, com capacidade maior, aceita o segundo
	if err := b.Adquirir(5); err != nil {
		t.Fatalf("capacidade 5: deveria caber: %v", err)
	}
}
