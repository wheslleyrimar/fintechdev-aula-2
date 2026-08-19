-- =============================================================================
-- Aula 2 · §5.3 — Outbox Pattern: a resposta ao dual write problem.
--
-- O fato (lançamentos no ledger) e o evento ("isso aconteceu") nascem na
-- MESMA transação ACID. Ou os dois existem, ou nenhum existe. Nunca o estado
-- intermediário perigoso: "o lançamento existe, mas ninguém nunca soube".
--
-- Repare: esta tabela é, estruturalmente, a MESMA ideia do ledger da Aula 1 —
-- um log append-only que registra fatos, um por um, sem sobrescrever.
-- =============================================================================

CREATE TABLE IF NOT EXISTS outbox (
    id           bigserial   PRIMARY KEY,
    event_type   text        NOT NULL,
    e2e_id       text,
    payload      jsonb       NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    -- O relay marca aqui quando publica. É o ÚNICO campo mutável da linha.
    published_at timestamptz
);

-- Índice parcial: o relay só enxerga o que ainda não foi publicado.
CREATE INDEX IF NOT EXISTS outbox_unpublished_idx ON outbox (id) WHERE published_at IS NULL;

-- Append-only com uma exceção cirúrgica: o relay pode preencher published_at
-- (uma vez), e nada mais. Apagar ou reescrever um evento é proibido — mesmo
-- princípio de imutabilidade do ledger (ADR-001).
CREATE OR REPLACE FUNCTION outbox_guard() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'outbox e append-only: DELETE nao e permitido'
            USING ERRCODE = 'check_violation';
    END IF;
    IF NEW.event_type <> OLD.event_type
       OR NEW.payload <> OLD.payload
       OR COALESCE(NEW.e2e_id,'') <> COALESCE(OLD.e2e_id,'')
       OR NEW.created_at <> OLD.created_at
       OR OLD.published_at IS NOT NULL THEN
        RAISE EXCEPTION 'outbox: apenas published_at pode ser preenchido, uma unica vez'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS outbox_append_only ON outbox;
CREATE TRIGGER outbox_append_only
    BEFORE UPDATE OR DELETE ON outbox
    FOR EACH ROW EXECUTE FUNCTION outbox_guard();

-- =============================================================================
-- Aula 2 · §5.5 — Reconciliação: ledger × Conta PI, por E2E ID.
--
-- Divergência abre INVESTIGAÇÃO, nunca correção automática. Um robô que
-- "conserta" o ledger para bater com o extrato transforma um bug detectável
-- num rombo silencioso. A correção, quando vier, entra como lançamento NOVO.
-- =============================================================================

CREATE TABLE IF NOT EXISTS recon_divergences (
    id           bigserial   PRIMARY KEY,
    e2e_id       text        NOT NULL,
    -- SO_NOSSO: nosso ledger diz liquidado, extrato do BACEN nao tem (apos a janela).
    -- SO_BACEN: o BACEN liquidou e nosso livro nao sabe. E o grave: alarme AGORA.
    -- VALOR_DIVERGENTE: os dois tem o movimento, com valores diferentes.
    tipo         text        NOT NULL CHECK (tipo IN ('SO_NOSSO', 'SO_BACEN', 'VALOR_DIVERGENTE')),
    detalhe      text        NOT NULL DEFAULT '',
    valor_nosso  bigint,
    valor_bacen  bigint,
    status       text        NOT NULL DEFAULT 'ABERTA' CHECK (status IN ('ABERTA', 'RESOLVIDA')),
    aberta_em    timestamptz NOT NULL DEFAULT now(),
    resolvida_em timestamptz,
    resolucao    text,
    UNIQUE (e2e_id, tipo)
);

CREATE INDEX IF NOT EXISTS recon_divergences_abertas_idx
    ON recon_divergences (status, tipo) WHERE status = 'ABERTA';

-- =============================================================================
-- Aula 2 · §6 — Sub-particionamento da conta quente.
--
-- `pix_a_liquidar` era UMA linha de contenção: todo Pix em trânsito disputava
-- o mesmo lock (a Fratura 1 do dia 5). A resposta: N baldes. A escrita escolhe
-- um balde aleatorio; o saldo real e a SOMA dos baldes. Escrita rapida,
-- leitura mais cara — a troca classica, agora explicita no plano de contas.
-- =============================================================================

INSERT INTO accounts (id, code, name, kind, allow_negative, owner_name, owner_tax_id)
SELECT ('00000000-0000-4000-8000-0000000001' || lpad(n::text, 2, '0'))::uuid,
       'pix_a_liquidar:b' || n,
       'Pix a liquidar — balde ' || n,
       'PASSIVO', false, NULL, NULL
  FROM generate_series(0, 7) AS n
ON CONFLICT (code) DO NOTHING;

-- Cada pagamento lembra em qual balde a reserva entrou: a liquidacao (ou o
-- estorno) debita o MESMO balde, e nenhum balde jamais fica negativo.
ALTER TABLE pix_payments ADD COLUMN IF NOT EXISTS transit_code text NOT NULL DEFAULT 'pix_a_liquidar';
