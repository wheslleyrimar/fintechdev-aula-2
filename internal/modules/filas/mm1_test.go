package filas

import (
	"math"
	"testing"
)

// A tabela da aula, verificada: se alguém "otimizar" a fórmula e errar, o
// build quebra — a matemática do dia 5 também é uma fitness function.
func TestFatorEsperaSegueACurvaDaAula(t *testing.T) {
	casos := []struct {
		rho  float64
		quer float64
	}{
		{0.50, 1.0},
		{0.70, 2.3},
		{0.80, 4.0},
		{0.90, 9.0},
		{0.95, 19.0},
		{0.99, 99.0},
	}
	for _, c := range casos {
		got := FatorEspera(c.rho)
		if math.Abs(got-c.quer) > 0.05*c.quer+0.05 {
			t.Errorf("FatorEspera(%.2f) = %.2f, aula diz %.1f", c.rho, got, c.quer)
		}
	}
	if !math.IsInf(FatorEspera(1.0), 1) {
		t.Error("em 100%% de utilizacao a espera deveria ser infinita")
	}
}

// O cenário exato da §6: 8 partições, marketplace com 15% do volume, sistema a
// 60% de utilização média. A partição quente tem de estar perto de 100%.
func TestParticionamentoComChaveQuenteReproduzAConta(t *testing.T) {
	sim := SimularParticionamento(8, 0.15, 0.60)

	quente := sim.PorParticao[0]
	if !quente.Quente {
		t.Fatal("a particao 0 deveria carregar a chave quente")
	}
	// fatia da quente = 15% + (85%/8) ≈ 25,6% -> ~2x a média -> ρ ≈ 1,23...
	// com utilizacao média 60%: ρ = 0.25625 * 8 * 0.60 = 1.23 — colapso.
	if quente.Utilizacao < 1.0 {
		t.Errorf("no cenario da aula a particao quente deveria estar em colapso; veio ρ=%.2f", quente.Utilizacao)
	}
	if sim.GargaloUtilizacao != quente.Utilizacao {
		t.Error("o gargalo do conjunto e a particao quente")
	}

	fria := sim.PorParticao[3]
	if fria.Utilizacao > 0.60 {
		t.Errorf("particoes frias deveriam estar abaixo da media; veio ρ=%.2f", fria.Utilizacao)
	}

	// Lei de Amdahl aplicada: com 25,6% numa particao, a capacidade efetiva
	// e ~3,9 particoes — nao 8.
	if sim.CapacidadeEfetiva > 4.1 || sim.CapacidadeEfetiva < 3.5 {
		t.Errorf("capacidade efetiva esperada ~3,9 particoes; veio %.2f", sim.CapacidadeEfetiva)
	}
}

func TestParticionamentoUniformeEntregaOPrometido(t *testing.T) {
	sim := SimularParticionamento(8, 0, 0.60)
	for _, p := range sim.PorParticao {
		if math.Abs(p.Utilizacao-0.60) > 0.01 {
			t.Errorf("sem chave quente, toda particao fica na media: particao %d com ρ=%.2f", p.Indice, p.Utilizacao)
		}
	}
	if sim.CapacidadeEfetiva != 8 {
		t.Errorf("sem chave quente, 8 particoes valem 8; veio %.2f", sim.CapacidadeEfetiva)
	}
}
