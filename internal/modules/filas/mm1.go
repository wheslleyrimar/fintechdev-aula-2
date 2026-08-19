// A matemática do dia 5 (Aula 2 · §3), em código puro e testável.
package filas

import "math"

// FatorEspera é a curva que todo arquiteto precisa ter na cabeça:
//
//	tempo de espera ∝ ρ / (1 − ρ)
//
// Quase plana até 70%, vertical depois de 80%. Perto de 100%, infinito.
// É por isso que a intuição linear ("3x tráfego = 3x mais lento") falha:
// de 30% para 90% de utilização, a espera piora 22x, não 3x.
func FatorEspera(rho float64) float64 {
	if rho < 0 {
		return 0
	}
	if rho >= 1 {
		return math.Inf(1)
	}
	return rho / (1 - rho)
}

type PontoCurva struct {
	Utilizacao  float64 `json:"utilizacao"`
	FatorEspera float64 `json:"fator_espera"`
	Leitura     string  `json:"leitura"`
}

// CurvaCanonica é a tabela da aula, com a leitura humana de cada faixa.
func CurvaCanonica() []PontoCurva {
	linhas := []struct {
		rho     float64
		leitura string
	}{
		{0.50, "espera ≈ tempo de servico. Tranquilo."},
		{0.70, "comecou a doer, mas ainda operavel — a regra dos 70% mora aqui"},
		{0.80, "o DOBRO da espera de 70%"},
		{0.90, "4x a espera de 80%"},
		{0.95, "o sistema 'parece travado'"},
		{0.99, "colapso"},
	}
	out := make([]PontoCurva, 0, len(linhas))
	for _, l := range linhas {
		out = append(out, PontoCurva{
			Utilizacao:  l.rho,
			FatorEspera: arredondar(FatorEspera(l.rho), 1),
			Leitura:     l.leitura,
		})
	}
	return out
}

// ---------------------------------------------------------------------------
// §6 — quanto o particionamento realmente compra (a conta que ninguém faz)
// ---------------------------------------------------------------------------

type Particao struct {
	Indice      int     `json:"particao"`
	FatiaPct    float64 `json:"fatia_do_trafego_pct"`
	Utilizacao  float64 `json:"utilizacao"`
	FatorEspera float64 `json:"fator_espera"`
	Quente      bool    `json:"quente"`
}

type SimulacaoParticionamento struct {
	Particoes         int        `json:"particoes"`
	PctChaveQuente    float64    `json:"pct_chave_quente"`
	UtilizacaoMedia   float64    `json:"utilizacao_media"`
	PorParticao       []Particao `json:"por_particao"`
	GargaloUtilizacao float64    `json:"gargalo_utilizacao"`
	// CapacidadeEfetiva: quantas "partições equivalentes" o conjunto entrega
	// antes de a partição quente bater em 100%. Lei de Amdahl aplicada a dados:
	// o ganho é limitado pela fração que NÃO se paraleliza — a chave quente.
	CapacidadeEfetiva float64 `json:"capacidade_efetiva_em_particoes"`
	Conclusao         string  `json:"conclusao"`
}

// SimularParticionamento distribui o tráfego em N partições por hash, com uma
// chave quente concentrando `pctQuente` do volume total numa única partição.
// `utilizacaoMedia` é a utilização média do conjunto (0–1).
func SimularParticionamento(particoes int, pctQuente, utilizacaoMedia float64) SimulacaoParticionamento {
	if particoes < 1 {
		particoes = 1
	}
	if pctQuente < 0 {
		pctQuente = 0
	}
	if pctQuente > 1 {
		pctQuente = 1
	}

	// O restante (1 - pctQuente) se espalha uniforme; a chave quente cai
	// inteira na partição 0, SOMADA à fatia uniforme dela.
	uniforme := (1 - pctQuente) / float64(particoes)

	out := SimulacaoParticionamento{
		Particoes:       particoes,
		PctChaveQuente:  arredondar(pctQuente*100, 1),
		UtilizacaoMedia: utilizacaoMedia,
	}

	for i := 0; i < particoes; i++ {
		fatia := uniforme
		if i == 0 {
			fatia += pctQuente
		}
		// utilização da partição = fatia relativa × utilização média × N
		// (se todas tivessem 1/N do tráfego, cada uma ficaria na média).
		rho := fatia * float64(particoes) * utilizacaoMedia
		out.PorParticao = append(out.PorParticao, Particao{
			Indice:      i,
			FatiaPct:    arredondar(fatia*100, 1),
			Utilizacao:  arredondar(rho, 3),
			FatorEspera: arredondar(FatorEspera(rho), 1),
			Quente:      i == 0 && pctQuente > 0,
		})
		if rho > out.GargaloUtilizacao {
			out.GargaloUtilizacao = arredondar(rho, 3)
		}
	}

	// Capacidade efetiva: o tráfego total que cabe antes de a partição mais
	// quente saturar, medido em "partições equivalentes".
	fatiaQuente := uniforme + pctQuente
	if fatiaQuente <= 0 {
		out.CapacidadeEfetiva = float64(particoes)
	} else {
		out.CapacidadeEfetiva = arredondar(1/fatiaQuente, 2)
	}

	switch {
	case out.GargaloUtilizacao >= 1:
		out.Conclusao = "a particao quente ja esta em colapso: o sistema tem N particoes, mas o gargalo e 1"
	case out.GargaloUtilizacao > 0.8:
		out.Conclusao = "a particao quente passou do cotovelo: a media engana, o gargalo manda"
	case pctQuente > 0:
		out.Conclusao = "distribuicao desigual: antes de particionar, MECAM a distribuicao real das chaves"
	default:
		out.Conclusao = "distribuicao uniforme: o caso raro em que particionar compra o que promete"
	}
	return out
}

func arredondar(v float64, casas int) float64 {
	p := math.Pow10(casas)
	return math.Round(v*p) / p
}
