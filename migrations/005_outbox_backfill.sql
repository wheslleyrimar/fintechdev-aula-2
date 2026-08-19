-- =============================================================================
-- Backfill do outbox: todo fato que já estava no log ganha seu evento.
--
-- Por que isto existe: os fatos-semente (capitalização, depósito da Ana)
-- entraram por SQL, antes de o outbox existir. Na Aula 1 o projetor fazia
-- polling do log e os enxergava; na Aula 2 os read models são alimentados POR
-- EVENTO — então um fato sem evento é um fato que o extrato nunca conheceria.
--
-- A correção é a propriedade mais bonita do desenho: como o log é a fonte da
-- verdade, dá para RECONSTRUIR os eventos a partir dele. É o mesmo gesto que
-- salvaria os read models depois de um desastre — aqui, aplicado no bootstrap.
-- =============================================================================

INSERT INTO outbox (event_type, e2e_id, payload, created_at)
SELECT 'TransacaoRegistrada',
       t.e2e_id,
       jsonb_build_object(
           'transacao_id', t.id,
           'e2e_id',       COALESCE(t.e2e_id, ''),
           'tipo',         t.kind,
           'descricao',    t.description,
           'ocorrido_em',  t.occurred_at,
           'lancamentos',  (
               SELECT jsonb_agg(jsonb_build_object(
                          'lancamento_id',  e.id,
                          'conta_id',       e.account_id,
                          'conta',          a.code,
                          'natureza',       a.kind,
                          'direcao',        e.direction,
                          'valor_centavos', e.amount_cents
                      ) ORDER BY e.id)
                 FROM entries e
                 JOIN accounts a ON a.id = e.account_id
                WHERE e.transaction_id = t.id
           )
       ),
       t.occurred_at
  FROM transactions t
 WHERE NOT EXISTS (
           SELECT 1 FROM outbox o
            WHERE o.event_type = 'TransacaoRegistrada'
              AND (o.payload ->> 'transacao_id')::uuid = t.id
       )
 -- A ordem dos eventos segue a ordem dos LANÇAMENTOS no log (não o relógio):
 -- é ela que os consumidores usam como guarda de idempotência.
 ORDER BY (SELECT min(e.id) FROM entries e WHERE e.transaction_id = t.id);
