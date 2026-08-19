// Package config concentra as alavancas da arquitetura em UM lugar.
// Quase toda variável aqui é um trade-off da Aula 1 exposto como parâmetro:
// mexer nelas ao vivo é metade da aula.
package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Port        string
	DatabaseURL string
	BacenURL    string
	// BacenPublicURL é como o NAVEGADOR enxerga o simulador. Dentro do compose
	// o serviço é "bacen-sim"; da máquina do professor é "localhost".
	BacenPublicURL string
	ISPB           string

	// Núcleo forte (ADR-001)
	DBMaxConns     int32
	TxMaxRetries   int
	LedgerLockMode string // "optimistic" (SSI) | "pessimistic" (SELECT ... FOR UPDATE)

	// DICT no caminho crítico (§6.4)
	DictTimeout     time.Duration
	DictCacheTTL    time.Duration
	DictNegCacheTTL time.Duration
	BreakerFailures int
	BreakerOpen     time.Duration

	// SPI (§6.3)
	SPITimeout time.Duration

	// Idempotência (§4.3)
	IdempotencyWait    time.Duration
	IdempotencyLockTTL time.Duration

	// Borda eventual — Aula 2: o relay do outbox assumiu o papel do projetor.
	RelayInterval time.Duration
	RelayLag      time.Duration // atraso PROPOSITAL, para a aula VER a janela eventual
	RelayBatch    int

	// Reconciliação de pendentes (Aula 1 · §4.5)
	ReconcilerInterval time.Duration
	ReconcilerAfter    time.Duration

	// Reconciliação ledger × Conta PI (Aula 2 · §5.5)
	ReconPIInterval    time.Duration
	ReconPIJanela      time.Duration // trânsito tolerado no sentido "só no nosso"
	ReconPIJanelaBacen time.Duration // folga mínima no sentido "só no BACEN"

	// Risco / PLD-FT (§6.5, passo 3 — falhar fechado)
	PixMaxAmountCents  int64
	PixNightLimitCents int64
	PLDFTBlocklist     []string

	// -------------------------------------------------------------------
	// Aula 2 — posições INICIAIS das alavancas de runtime (mudam ao vivo
	// em POST /v1/defesas; aqui é só onde elas acordam).
	// -------------------------------------------------------------------
	Shedding          bool
	MaxInFlight       int
	RetryBudget       bool
	RetryBudgetPct    float64
	BulkheadDict      bool
	BulkheadDictSize  int
	Baldes            int
	StranglerPct      int
	OutboxModo        string
	EscritaDuplaPerda float64

	// Fitness function contínua: alvo de p99 do caminho de pagamento.
	P99AlvoMs int
}

func Load() Config {
	return Config{
		Port:        env("PORT", "8080"),
		DatabaseURL: env("DATABASE_URL", "postgres://techpix:techpix@localhost:5432/techpix?sslmode=disable"),
		BacenURL:       env("BACEN_BASE_URL", "http://localhost:9090"),
		BacenPublicURL: env("BACEN_PUBLIC_URL", "http://localhost:9090"),
		ISPB:           env("TECHPIX_ISPB", "00000001"),

		DBMaxConns:     int32(envInt("DB_MAX_CONNS", 20)),
		TxMaxRetries:   envInt("TX_MAX_RETRIES", 5),
		LedgerLockMode: env("LEDGER_LOCK_MODE", "optimistic"),

		DictTimeout:     envMS("DICT_TIMEOUT_MS", 1000),
		DictCacheTTL:    time.Duration(envInt("DICT_CACHE_TTL_S", 300)) * time.Second,
		DictNegCacheTTL: time.Duration(envInt("DICT_NEG_CACHE_TTL_S", 30)) * time.Second,
		BreakerFailures: envInt("BREAKER_FAILURES", 5),
		BreakerOpen:     envMS("BREAKER_OPEN_MS", 10000),

		SPITimeout: envMS("SPI_TIMEOUT_MS", 8000),

		IdempotencyWait:    envMS("IDEMPOTENCY_WAIT_MS", 3000),
		IdempotencyLockTTL: time.Duration(envInt("IDEMPOTENCY_LOCK_TTL_S", 30)) * time.Second,

		RelayInterval: envMS("RELAY_INTERVAL_MS", 100),
		RelayLag:      envMS("RELAY_LAG_MS", 150),
		RelayBatch:    envInt("RELAY_BATCH", 200),

		ReconcilerInterval: time.Duration(envInt("RECONCILER_INTERVAL_S", 5)) * time.Second,
		ReconcilerAfter:    time.Duration(envInt("RECONCILER_AFTER_S", 10)) * time.Second,

		ReconPIInterval:    time.Duration(envInt("RECON_PI_INTERVAL_S", 5)) * time.Second,
		ReconPIJanela:      time.Duration(envInt("RECON_PI_JANELA_S", 15)) * time.Second,
		ReconPIJanelaBacen: time.Duration(envInt("RECON_PI_JANELA_BACEN_S", 8)) * time.Second,

		PixMaxAmountCents:  int64(envInt("PIX_MAX_AMOUNT_CENTS", 10_000_000)),
		PixNightLimitCents: int64(envInt("PIX_NIGHT_LIMIT_CENTS", 100_000)),
		PLDFTBlocklist:     envList("PLDFT_BLOCKLIST", "99999999999"),

		Shedding:          envBool("SHEDDING", false),
		MaxInFlight:       envInt("MAX_IN_FLIGHT", 24),
		RetryBudget:       envBool("RETRY_BUDGET", false),
		RetryBudgetPct:    float64(envInt("RETRY_BUDGET_PCT", 10)),
		BulkheadDict:      envBool("BULKHEAD_DICT", false),
		BulkheadDictSize:  envInt("BULKHEAD_DICT_SIZE", 10),
		Baldes:            envInt("HOT_BUCKETS", 1),
		StranglerPct:      envInt("STRANGLER_PCT", 0),
		OutboxModo:        env("OUTBOX_MODE", "transacional"),
		EscritaDuplaPerda: envPct("ESCRITA_DUPLA_PERDA", 0.3),

		P99AlvoMs: envInt("P99_ALVO_MS", 8000),
	}
}

func envBool(k string, def bool) bool {
	switch strings.ToLower(os.Getenv(k)) {
	case "true", "1", "on", "sim":
		return true
	case "false", "0", "off", "nao":
		return false
	}
	return def
}

func envPct(k string, def float64) float64 {
	if v := os.Getenv(k); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 && f <= 1 {
			return f
		}
	}
	return def
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envMS(k string, def int) time.Duration {
	return time.Duration(envInt(k, def)) * time.Millisecond
}

func envList(k, def string) []string {
	raw := env(k, def)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
