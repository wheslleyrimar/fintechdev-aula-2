SHELL := /bin/bash
API   ?= http://localhost:8080

.PHONY: help up painel down logs logs-bacen ps build test fitness fitness2 demo \
        demo-dia5 demo-baldes demo-bulkhead demo-outbox demo-reconcile-pi \
        demo-ana demo-dict demo-eventual demo-reconcile demo-contencao reset psql

help: ## Lista os alvos
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

up: ## Sobe postgres + bacen-sim + techpix
	docker compose up -d --build
	@echo "aguardando healthchecks..."
	@until curl -fsS $(API)/healthz >/dev/null 2>&1; do sleep 1; done
	@echo ""
	@echo "  TechPix (depois do dia 5) pronto."
	@echo "  Painel da aula:  $(API)"
	@echo "  Alavancas:       $(API)/v1/defesas"
	@echo "  BACEN simulado:  http://localhost:9090/admin/config"
	@echo ""

painel: ## Abre o painel da aula no navegador
	@open $(API) 2>/dev/null || xdg-open $(API) 2>/dev/null || echo "abra $(API)"

down: ## Derruba tudo (mantém o volume do banco)
	docker compose down

reset: ## Derruba tudo e APAGA o banco
	docker compose down -v

logs: ## Logs do monólito
	docker compose logs -f techpix

logs-bacen: ## Logs do simulador do BACEN
	docker compose logs -f bacen-sim

ps: ## Status dos containers
	docker compose ps

build: ## Compila local (sem docker)
	go build ./...

test: ## Fitness DISPARADAS (§2): arquitetura + domínio, contra o Postgres do compose
	docker compose --profile test run --rm tester

fitness: ## Invariantes da Aula 1, verificadas ao vivo
	@curl -fsS $(API)/v1/fitness | python3 -m json.tool

fitness2: ## Fitness CONTÍNUAS da Aula 2: outbox, projeção, Conta PI, p99
	@curl -fsS $(API)/v1/fitness/aula2 | python3 -m json.tool || curl -sS $(API)/v1/fitness/aula2 | python3 -m json.tool

demo: demo-dia5 ## Demo principal (o dia 5, com e sem defesas)

# ── As demos da Aula 2 ─────────────────────────────────────────────
demo-dia5: ## §3 — o degrau: retry storm sem defesas; shedding+budget+jitter com
	@./scripts/demo_dia5.sh

demo-baldes: ## §4.1/§6 — ponto quente: rajada com 1 balde vs 8 baldes
	@./scripts/demo_baldes.sh

demo-bulkhead: ## §4.2 — DICT lento sequestra o pool; bulkhead contém
	@./scripts/demo_bulkhead.sh

demo-outbox: ## §5.3 — outbox transacional vs escrita dupla (evento perdido ao vivo)
	@./scripts/demo_outbox.sh

demo-reconcile-pi: ## §5.5 — buraco negro no SPI; ledger × Conta PI por E2E ID
	@./scripts/demo_reconciliacao_pi.sh

# ── Heranças da Aula 1 (continuam funcionando neste sistema) ───────
demo-ana: ## Aula 1 §4 — os três toques da Ana
	@./scripts/demo_ana.sh

demo-dict: ## Aula 1 §6.4 — token bucket do DICT
	@./scripts/demo_dict.sh

demo-eventual: ## Aula 1 §5.5 — forte no núcleo, eventual na borda
	@./scripts/demo_eventual.sh

demo-reconcile: ## Aula 1 §4.5 — reconciliação de pendentes no SPI
	@./scripts/demo_reconciliacao.sh

demo-contencao: ## Aula 1 §3.7 — contenção de escrita na mesma conta
	@./scripts/demo_contencao.sh

psql: ## Abre psql no ledger
	docker compose exec postgres psql -U techpix -d techpix
