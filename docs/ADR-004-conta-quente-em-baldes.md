# ADR-004 · Conta quente sub-particionada em baldes

**Status:** Aceito · **Data:** 2026-08-19

> Este ADR responde ao convite do fim da Aula 2: *"como vocês reparticionariam
> a escrita do ledger, sem abrir mão da invariante Σ débitos = Σ créditos?"*

## Contexto

A Fratura 1 do dia 5: toda reserva de Pix credita a conta transitória
`pix_a_liquidar`. Uma conta, uma linha de contenção — sob SERIALIZABLE, cada
transação concorrente que a toca disputa a mesma dependência, e o SSI aborta e
retenta (`ledger.serialization_retry`). Com o tráfego 3×, a fila desse ponto
quente comeu o orçamento de latência por dentro.

A Lei de Amdahl aplicada a dados (§6): não importa quantas partições existam,
uma chave quente continua sendo uma chave, num lugar, com um lock. Medimos a
distribuição: `pix_a_liquidar` participa de ~100% das escritas de Pix. É a
chave mais quente possível.

## Decisão

Sub-particionar **apenas a conta quente**, em N baldes (`pix_a_liquidar:b0..b7`),
mantendo o restante do plano de contas intacto:

- a **reserva** sorteia um balde e credita nele (a escolha fica registrada em
  `pix_payments.transit_code`);
- a **liquidação** (ou o estorno) debita **o mesmo balde** — assim nenhum balde
  fica negativo e a invariante continua verificável conta a conta;
- o **saldo agregado** é a soma dos baldes (`GET /v1/ledger/conta-quente`).

O número de baldes é alavanca de runtime (`baldes_conta_quente`, 1–8) para a
aula comparar os dois mundos ao vivo. Em produção seria fixo, dimensionado pela
contenção medida.

## Consequências

**(+)** A contenção da escrita se divide por N: a rajada que colidia dezenas de
vezes atravessa com colisões próximas de zero (demo `make demo-baldes`).

**(+)** Σ débitos = Σ créditos segue intacta — os baldes são contas normais do
ledger, dentro das mesmas constraints e da mesma fitness function.

**(−)** Ler o saldo do trânsito ficou mais caro: uma soma de N linhas, não uma.
Escrita rápida, leitura mais cara — a troca clássica, agora explícita.

**(−)** A invariante "trânsito zerado ao fim do dia" agora se verifica sobre o
agregado, e o balde da reserva precisa viajar com o pagamento (uma coluna a
mais de estado).

## Alternativas rejeitadas

**Agregar antes de escrever** (acumular créditos numa janela e lançar o
agregado). REJEITADO por ora: exige um acumulador durável (outbox de novo) e
muda a granularidade do saldo; é o próximo candidato se N baldes não bastarem.

**Isolar a conta quente em recursos dedicados.** REJEITADO: não elimina a
contenção interna dela — só impede que contamine as outras. É complementar,
não substituto.

**Enfraquecer a consistência do ledger.** REJEITADO sem discussão: o ADR-001
não está em revisão. O problema era a implementação, não a decisão.

## Revisão

Se `ledger.serialization_retry` voltar a subir com 8 baldes, medir de novo a
distribuição das chaves antes de aumentar N — a próxima conta quente pode não
ser o trânsito (candidata: a conta de um marketplace grande, o cenário da §6).
