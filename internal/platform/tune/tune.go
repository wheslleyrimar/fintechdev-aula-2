// Package tune concentra as ALAVANCAS DE RUNTIME da Aula 2.
//
// A Aula 1 expunha os trade-offs como variáveis de ambiente (reiniciar para
// mudar). A Aula 2 é sobre o sistema REAGINDO sob pressão — então as defesas
// precisam ligar e desligar AO VIVO, com o tráfego correndo: load shedding,
// retry budget, bulkhead, baldes da conta quente, strangler fig, modo do outbox.
//
// Cada campo daqui é uma decisão da aula com um número em cima. O painel (e o
// professor, via curl) mexe em POST /v1/defesas e a turma vê o efeito no gráfico.
package tune

import (
	"strings"
	"sync"
)

const (
	OutboxTransacional = "transacional"  // fato + evento na MESMA transacao (§5.3)
	OutboxEscritaDupla = "escrita_dupla" // publica DEPOIS do commit: janela de perda (dual write)
)

// Estado é lido no caminho quente das requisições; o mutex é barato perto de
// qualquer I/O e mantém o pacote trivial de raciocinar.
type Estado struct {
	mu sync.RWMutex

	// §3.3 — Load shedding: recusar rápido para proteger quem já entrou.
	// Desligado, o excesso ESPERA na fila (o "andar na areia" do dia 5).
	Shedding    bool
	MaxInFlight int // o "pool de threads" da aula: capacidade simultânea do monólito

	// §3.3 — Retry budget: retentativas acima deste % do tráfego são recusadas.
	RetryBudget    bool
	RetryBudgetPct float64

	// §4.2 — Bulkhead: pool dedicado para o DICT. Lentidão externa fica contida.
	Bulkhead     bool
	BulkheadSize int

	// §6 — Sub-particionamento da conta quente: 1 = fila única (dia 5); até 8 baldes.
	Baldes int

	// §5.1 — Strangler Fig: % das resoluções de chave desviadas para a rota nova.
	StranglerPct int

	// §5.3 — Outbox: transacional (correto) ou escrita_dupla (a demo do bug).
	OutboxModo        string
	EscritaDuplaPerda float64 // probabilidade de o "publish depois do commit" se perder
}

func New() *Estado {
	return &Estado{
		Shedding:       false,
		MaxInFlight:    24,
		RetryBudget:    false,
		RetryBudgetPct: 10,
		Bulkhead:       false,
		BulkheadSize:   10,
		Baldes:         1,
		StranglerPct:   0,
		OutboxModo:     OutboxTransacional,
	}
}

type Snapshot struct {
	Shedding          bool    `json:"shedding"`
	MaxInFlight       int     `json:"max_in_flight"`
	RetryBudget       bool    `json:"retry_budget"`
	RetryBudgetPct    float64 `json:"retry_budget_pct"`
	Bulkhead          bool    `json:"bulkhead"`
	BulkheadSize      int     `json:"bulkhead_size"`
	Baldes            int     `json:"baldes_conta_quente"`
	StranglerPct      int     `json:"strangler_pct"`
	OutboxModo        string  `json:"outbox_modo"`
	EscritaDuplaPerda float64 `json:"escrita_dupla_perda"`
}

func (e *Estado) Snapshot() Snapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return Snapshot{
		Shedding: e.Shedding, MaxInFlight: e.MaxInFlight,
		RetryBudget: e.RetryBudget, RetryBudgetPct: e.RetryBudgetPct,
		Bulkhead: e.Bulkhead, BulkheadSize: e.BulkheadSize,
		Baldes: e.Baldes, StranglerPct: e.StranglerPct,
		OutboxModo: e.OutboxModo, EscritaDuplaPerda: e.EscritaDuplaPerda,
	}
}

// Mudanca usa ponteiros para distinguir "não mexer" de "zerar".
type Mudanca struct {
	Shedding          *bool    `json:"shedding"`
	MaxInFlight       *int     `json:"max_in_flight"`
	RetryBudget       *bool    `json:"retry_budget"`
	RetryBudgetPct    *float64 `json:"retry_budget_pct"`
	Bulkhead          *bool    `json:"bulkhead"`
	BulkheadSize      *int     `json:"bulkhead_size"`
	Baldes            *int     `json:"baldes_conta_quente"`
	StranglerPct      *int     `json:"strangler_pct"`
	OutboxModo        *string  `json:"outbox_modo"`
	EscritaDuplaPerda *float64 `json:"escrita_dupla_perda"`
}

func (e *Estado) Aplicar(m Mudanca) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if m.Shedding != nil {
		e.Shedding = *m.Shedding
	}
	if m.MaxInFlight != nil && *m.MaxInFlight > 0 {
		e.MaxInFlight = *m.MaxInFlight
	}
	if m.RetryBudget != nil {
		e.RetryBudget = *m.RetryBudget
	}
	if m.RetryBudgetPct != nil && *m.RetryBudgetPct > 0 {
		e.RetryBudgetPct = *m.RetryBudgetPct
	}
	if m.Bulkhead != nil {
		e.Bulkhead = *m.Bulkhead
	}
	if m.BulkheadSize != nil && *m.BulkheadSize > 0 {
		e.BulkheadSize = *m.BulkheadSize
	}
	if m.Baldes != nil && *m.Baldes >= 1 && *m.Baldes <= 8 {
		e.Baldes = *m.Baldes
	}
	if m.StranglerPct != nil && *m.StranglerPct >= 0 && *m.StranglerPct <= 100 {
		e.StranglerPct = *m.StranglerPct
	}
	if m.OutboxModo != nil {
		v := strings.ToLower(strings.TrimSpace(*m.OutboxModo))
		if v == OutboxTransacional || v == OutboxEscritaDupla {
			e.OutboxModo = v
		}
	}
	if m.EscritaDuplaPerda != nil && *m.EscritaDuplaPerda >= 0 && *m.EscritaDuplaPerda <= 1 {
		e.EscritaDuplaPerda = *m.EscritaDuplaPerda
	}
}

// Leituras pontuais para o caminho quente.

func (e *Estado) SheddingAtivo() (bool, int) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.Shedding, e.MaxInFlight
}

func (e *Estado) RetryBudgetAtivo() (bool, float64) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.RetryBudget, e.RetryBudgetPct
}

func (e *Estado) BulkheadAtivo() (bool, int) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.Bulkhead, e.BulkheadSize
}

func (e *Estado) BaldesAtivos() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.Baldes
}

func (e *Estado) StranglerAtual() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.StranglerPct
}

func (e *Estado) OutboxAtual() (string, float64) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.OutboxModo, e.EscritaDuplaPerda
}
