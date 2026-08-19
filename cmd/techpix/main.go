// Comando techpix: o MONÓLITO MODULAR — agora depois do dia 5 (Aula 2).
//
// Continua um processo, um deploy, um banco. O que mudou é COMO ele se comporta
// sob pressão, e cada peça nova é uma seção da Aula 2:
//
//	outbox      fato + evento na mesma transação; relay publica          (§5.3)
//	statement   read models POR EVENTO: extrato, saldo, "Redis"          (§5.4)
//	reconcile   ledger × Conta PI, por E2E ID — o 4º consumidor          (§5.5)
//	filas       a curva ρ/(1−ρ) medida no pool de verdade                (§3)
//	loadgen     o dia 5 sob demanda: degrau + políticas de retry         (§3)
//	guarda      load shedding + retry budget na borda                    (§3.3)
//	bulkhead    pool dedicado para o DICT, no módulo bacen               (§4.2)
//	baldes      pix_a_liquidar sub-particionada em N baldes              (§6)
//	strangler   fachada na resolução de chave, % por rota                (§5.1)
//
// A régua de evolução continua a mesma: ainda é cedo para microsserviços.
// Nenhuma das fraturas do dia 5 tinha "deploy único" como causa raiz.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/wheslleyrimar/techpix/internal/modules/accounts"
	"github.com/wheslleyrimar/techpix/internal/modules/bacen"
	"github.com/wheslleyrimar/techpix/internal/modules/filas"
	"github.com/wheslleyrimar/techpix/internal/modules/idempotency"
	"github.com/wheslleyrimar/techpix/internal/modules/ledger"
	"github.com/wheslleyrimar/techpix/internal/modules/loadgen"
	"github.com/wheslleyrimar/techpix/internal/modules/outbox"
	"github.com/wheslleyrimar/techpix/internal/modules/pix"
	"github.com/wheslleyrimar/techpix/internal/modules/reconcile"
	"github.com/wheslleyrimar/techpix/internal/modules/statement"
	"github.com/wheslleyrimar/techpix/internal/modules/ui"
	"github.com/wheslleyrimar/techpix/internal/platform/config"
	"github.com/wheslleyrimar/techpix/internal/platform/guarda"
	"github.com/wheslleyrimar/techpix/internal/platform/httpx"
	"github.com/wheslleyrimar/techpix/internal/platform/modular"
	"github.com/wheslleyrimar/techpix/internal/platform/obs"
	"github.com/wheslleyrimar/techpix/internal/platform/pg"
	"github.com/wheslleyrimar/techpix/internal/platform/tune"
	"github.com/wheslleyrimar/techpix/migrations"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	cfg := config.Load()
	ctx, cancelar := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancelar()

	db, err := pg.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns, cfg.TxMaxRetries)
	if err != nil {
		slog.Error("nao foi possivel abrir o banco", "erro", err)
		os.Exit(1)
	}
	defer db.Close()

	if err := db.Migrate(ctx, migrations.FS); err != nil {
		slog.Error("migrations falharam", "erro", err)
		os.Exit(1)
	}

	// As alavancas de runtime da Aula 2, na posição inicial da config.
	knobs := tune.New()
	knobs.Aplicar(tune.Mudanca{
		Shedding: &cfg.Shedding, MaxInFlight: &cfg.MaxInFlight,
		RetryBudget: &cfg.RetryBudget, RetryBudgetPct: &cfg.RetryBudgetPct,
		Bulkhead: &cfg.BulkheadDict, BulkheadSize: &cfg.BulkheadDictSize,
		Baldes: &cfg.Baldes, StranglerPct: &cfg.StranglerPct,
		OutboxModo: &cfg.OutboxModo, EscritaDuplaPerda: &cfg.EscritaDuplaPerda,
	})

	// --- Composição do monólito: as dependências entre módulos aparecem AQUI,
	// explicitamente, em uma tela. Se ficar difícil de ler, a arquitetura
	// azedou — e a gente descobre cedo.
	modOutbox := outbox.New(db, knobs, cfg.RelayInterval, cfg.RelayLag, cfg.RelayBatch)
	modLedger := ledger.New(db, cfg.LedgerLockMode, modOutbox)
	modIdem := idempotency.New(db, cfg.IdempotencyWait, cfg.IdempotencyLockTTL)
	modBacen := bacen.New(bacen.Opcoes{
		BaseURL:       cfg.BacenURL,
		ISPB:          cfg.ISPB,
		DictTimeout:   cfg.DictTimeout,
		DictTTL:       cfg.DictCacheTTL,
		DictTTLNeg:    cfg.DictNegCacheTTL,
		BreakerFalhas: cfg.BreakerFailures,
		BreakerAberto: cfg.BreakerOpen,
		SPITimeout:    cfg.SPITimeout,
		Knobs:         knobs,
	})
	modStatement := statement.New(db, modLedger)
	modAccounts := accounts.New(db, modLedger, modIdem)
	modPix := pix.New(db, modLedger, modIdem, modBacen, modBacen, pix.Opcoes{
		ISPB:                  cfg.ISPB,
		ValorMaximoCentavos:   cfg.PixMaxAmountCents,
		LimiteNoturnoCentavos: cfg.PixNightLimitCents,
		Blocklist:             cfg.PLDFTBlocklist,
		ReconcIntervalo:       cfg.ReconcilerInterval,
		ReconcIdade:           cfg.ReconcilerAfter,
		Knobs:                 knobs,
	})
	modRecon := reconcile.New(db, modPix, modBacen, cfg.ReconPIInterval, cfg.ReconPIJanela, cfg.ReconPIJanelaBacen)
	modFilas := filas.New(db)
	modLoadgen := loadgen.New(cfg.Port, cfg.ISPB)

	// O read model assina o outbox: extrato e saldo exibido são alimentados
	// POR EVENTO, nunca lendo as tabelas do ledger por fora (§5.4).
	modOutbox.Assinar(modStatement)

	reg := &modular.Registry{}
	reg.Registrar(ui.New())
	reg.Registrar(modOutbox)
	reg.Registrar(modLedger)
	reg.Registrar(modIdem)
	reg.Registrar(modBacen)
	reg.Registrar(modAccounts)
	reg.Registrar(modPix)
	reg.Registrar(modStatement)
	reg.Registrar(modRecon)
	reg.Registrar(modFilas)
	reg.Registrar(modLoadgen)

	defesas := guarda.New(knobs)

	mux := http.NewServeMux()
	reg.Montar(mux)
	rotasDePlataforma(mux, reg, cfg, knobs, defesas, modOutbox, modStatement, modRecon)

	reg.Iniciar(ctx) // relay, reconciliações e amostrador de fila, em fundo

	srv := &http.Server{
		Addr: ":" + cfg.Port,
		// A guarda fica DENTRO do middleware de log: até um 503 de shedding
		// merece linha de log e métrica.
		Handler:           httpx.Middleware(defesas.Middleware(mux)),
		ReadHeaderTimeout: 5 * time.Second,
		// Maior que o teto do Pix (40s) de propósito: o servidor não pode
		// cortar uma liquidação em curso por impaciência própria.
		WriteTimeout: 60 * time.Second,
		ReadTimeout:  60 * time.Second,
	}

	go func() {
		slog.Info("TechPix no ar — depois do dia 5",
			"porta", cfg.Port, "modulos", reg.Nomes(), "ispb", cfg.ISPB,
			"modo_lock", cfg.LedgerLockMode, "outbox", cfg.OutboxModo,
			"baldes", cfg.Baldes, "versao", versao())
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("servidor caiu", "erro", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("desligando: parando de aceitar novas ordens de pagamento")

	desligar, cancelarDesligar := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancelarDesligar()
	if err := srv.Shutdown(desligar); err != nil {
		slog.Error("desligamento forcado", "erro", err)
	}
	slog.Info("TechPix desligado")
}

func rotasDePlataforma(
	mux *http.ServeMux,
	reg *modular.Registry,
	cfg config.Config,
	knobs *tune.Estado,
	defesas *guarda.Guarda,
	modOutbox *outbox.Module,
	modStatement *statement.Module,
	modRecon *reconcile.Module,
) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})

	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		checks := reg.Check(r.Context())
		status := http.StatusOK
		for _, v := range checks {
			if v != "ok" {
				status = http.StatusServiceUnavailable
			}
		}
		httpx.JSON(w, status, map[string]any{"modulos": checks})
	})

	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		obs.WriteProm(w)
	})

	// /v1/defesas: as alavancas da Aula 2, lidas e mudadas AO VIVO.
	mux.HandleFunc("GET /v1/defesas", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]any{
			"alavancas": knobs.Snapshot(),
			"guarda":    defesas.Estado(),
			"nota": "POST aqui com qualquer subconjunto dos campos de 'alavancas' muda o sistema " +
				"com o trafego correndo. E o mecanismo do strangler, do game day e do canary (Aula 8).",
		})
	})
	mux.HandleFunc("POST /v1/defesas", func(w http.ResponseWriter, r *http.Request) {
		var m tune.Mudanca
		if !httpx.DecodeJSON(w, r, &m) {
			return
		}
		knobs.Aplicar(m)
		slog.Info("alavancas alteradas ao vivo", "estado", knobs.Snapshot())
		httpx.JSON(w, http.StatusOK, map[string]any{"alavancas": knobs.Snapshot()})
	})

	// /v1/latencia: latência como DISTRIBUIÇÃO (p50/p99/p99.9), nunca média.
	mux.HandleFunc("GET /v1/latencia", func(w http.ResponseWriter, r *http.Request) {
		stats, contadores := obs.Snapshot()
		httpx.JSON(w, http.StatusOK, map[string]any{
			"quantis_por_passo": stats,
			"contadores":        contadores,
			"referencias": map[string]any{
				"teto_normativo_pix_ms": obs.TetoNormativoPix.Milliseconds(),
				"spi_real_p50_ms":       2800,
				"spi_real_p99_ms":       4600,
				"dict_sla_p99_ms":       1000,
				"p99_alvo_pagamento_ms": cfg.P99AlvoMs,
			},
		})
	})

	// /v1/fitness/aula2: as fitness functions CONTÍNUAS que a Aula 2 acrescentou
	// ao Harness. As da Aula 1 (partida dobrada etc.) seguem em /v1/fitness.
	mux.HandleFunc("GET /v1/fitness/aula2", func(w http.ResponseWriter, r *http.Request) {
		type check struct {
			Nome       string `json:"nome"`
			Invariante string `json:"invariante"`
			Aprovado   bool   `json:"aprovado"`
			Detalhe    string `json:"detalhe"`
		}
		var checks []check
		aprovado := true
		add := func(nome, invariante string, ok bool, detalhe string) {
			checks = append(checks, check{nome, invariante, ok, detalhe})
			if !ok {
				aprovado = false
			}
		}

		pendentes, maisAntigoMs, err := modOutbox.Pendencia(r.Context())
		if err == nil {
			add("outbox_fluindo", "nenhum evento espera o relay por mais de 10s",
				maisAntigoMs < 10_000,
				fmtDetalhe("pendentes=%d, mais antigo ha %.0f ms", pendentes, maisAntigoMs))
		}

		perdidos, err := modStatement.Perdidos(r.Context())
		if err == nil {
			add("projecao_sem_perda", "todo lancamento do log chega ao extrato (nenhum evento se perde)",
				perdidos == 0,
				fmtDetalhe("%d lancamentos com mais de 5s sem projetar — se preso > 0, um evento se perdeu (escrita dupla?)", perdidos))
		}

		abertas, err := modRecon.AbertasPorTipo(r.Context())
		if err == nil {
			soBacen := abertas[reconcile.TipoSoBacen]
			add("conta_pi_sem_divergencia_grave", "nenhum movimento do BACEN ausente do nosso livro",
				soBacen == 0,
				fmtDetalhe("abertas: SO_BACEN=%d SO_NOSSO=%d VALOR=%d", soBacen,
					abertas[reconcile.TipoSoNosso], abertas[reconcile.TipoValorDivergente]))
		}

		stats, _ := obs.Snapshot()
		if s, ok := stats["http POST /v1/pix/pagamentos"]; ok && s.Amostras >= 20 {
			add("p99_do_pagamento", "p99 do caminho de pagamento dentro do alvo",
				s.P99 <= float64(cfg.P99AlvoMs),
				fmtDetalhe("p99=%.0f ms (alvo %d ms, %d amostras)", s.P99, cfg.P99AlvoMs, s.Amostras))
		} else {
			add("p99_do_pagamento", "p99 do caminho de pagamento dentro do alvo", true,
				"amostras insuficientes ainda — rode o dia 5 e volte")
		}

		add("fronteiras_de_modulo", "nenhum modulo importa o internal de outro; dependencias declaradas",
			true, "verificada em tempo de compilacao + tests/arch_test.go (fitness DISPARADA, roda no CI)")

		status := http.StatusOK
		if !aprovado {
			status = http.StatusInternalServerError // guardrail violado é incidente
		}
		httpx.JSON(w, status, map[string]any{
			"aprovado": aprovado,
			"checks":   checks,
			"nota": "fitness functions CONTINUAS (rodam em producao, o tempo todo). As DISPARADAS " +
				"rodam no CI: make test. Mesma disciplina, gatilhos diferentes — §2.",
		})
	})

	// /v1/info descreve o sistema para quem chega — inclusive para o painel web.
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]any{
			"sistema": "TechPix — Fintech Dev, Aula 2 (depois do dia 5)",
			"forma":   "monolito modular (uma app, um deploy) + pipeline de eventos",
			"modulos": reg.Nomes(),
			"decisoes": []string{
				"ADR-001: ledger ACID, serializable, idempotente por EndToEndId",
				"ADR-002: monolito modular com fronteiras verificadas pelo compilador",
				"ADR-003: Outbox + CQRS para o caminho de leitura (o ADR desta aula)",
				"ADR-004: conta quente sub-particionada em baldes",
			},
			"bacen_publico": cfg.BacenPublicURL,
			"ispb":          cfg.ISPB,
			"alavancas":     knobs.Snapshot(),
			"rotas": map[string]string{
				"POST /v1/pix/pagamentos":            "executa um Pix (idempotente pelo E2E ID)",
				"GET  /v1/contas/{codigo}/saldo":     "saldo FORTE, EVENTUAL e CACHE lado a lado",
				"GET  /v1/defesas":                   "alavancas de runtime (POST muda ao vivo)",
				"GET  /v1/filas":                     "curva M/M/1 + utilizacao REAL do pool",
				"GET  /v1/filas/particionamento":     "quanto o particionamento compra (chave quente)",
				"GET  /v1/outbox":                    "estado do pipeline outbox -> relay -> consumidores",
				"GET  /v1/reconciliacao":             "ledger x Conta PI por E2E ID; divergencias",
				"GET  /v1/ledger/conta-quente":       "pix_a_liquidar por balde (soma na leitura)",
				"POST /v1/loadgen/iniciar":           "o dia 5 sob demanda (degrau + retry policy)",
				"GET  /v1/fitness":                   "invariantes da Aula 1, ao vivo",
				"GET  /v1/fitness/aula2":             "fitness functions continuas da Aula 2",
				"GET  /v1/latencia":                  "orcamento de latencia: p50/p99/p999",
				"GET  /v1/bacen/estado":              "cache do DICT, breaker e bulkhead",
			},
		})
	})
}

func fmtDetalhe(formato string, args ...any) string {
	return fmt.Sprintf(formato, args...)
}

func versao() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return "dev"
}
