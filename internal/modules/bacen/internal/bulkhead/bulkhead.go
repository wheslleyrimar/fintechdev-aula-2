// Package bulkhead implementa o compartimento estanque da Aula 2 · §4.2.
//
// A imagem vem do navio: se um compartimento alaga, os outros continuam secos.
// Aqui, o "compartimento" é a capacidade de chamadas simultâneas a UMA
// dependência externa (o DICT). Quando o DICT fica lento, quem espera por ele
// ocupa NO MÁXIMO N slots deste bulkhead — e o resto do sistema (consulta de
// saldo, extrato, tudo) continua com os recursos que sempre teve.
//
// Sem isso, uma dependência lenta esgota o pool compartilhado e o sistema
// inteiro "anda na areia": é a falha em cascata do dia 5.
package bulkhead

import (
	"errors"
	"sync"
)

// ErrCheio: o compartimento está lotado. Falhar RÁPIDO aqui é a decisão certa —
// esperar por um slot de uma dependência lenta é entrar na fila que derruba tudo.
var ErrCheio = errors.New("bulkhead cheio: dependencia lenta ja ocupa toda a capacidade dedicada")

type Bulkhead struct {
	mu      sync.Mutex
	emUso   int
	pico    int
	recusas int64
}

func New() *Bulkhead { return &Bulkhead{} }

// Adquirir tenta ocupar um slot, contra a capacidade informada NA HORA —
// a aula muda o tamanho do bulkhead ao vivo, sem reiniciar nada.
func (b *Bulkhead) Adquirir(capacidade int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.emUso >= capacidade {
		b.recusas++
		return ErrCheio
	}
	b.emUso++
	if b.emUso > b.pico {
		b.pico = b.emUso
	}
	return nil
}

func (b *Bulkhead) Liberar() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.emUso > 0 {
		b.emUso--
	}
}

func (b *Bulkhead) Snapshot() map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	return map[string]any{
		"em_uso":  b.emUso,
		"pico":    b.pico,
		"recusas": b.recusas,
	}
}
