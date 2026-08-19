package bacen

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/wheslleyrimar/techpix/internal/modules/bacen/internal/breaker"
	"github.com/wheslleyrimar/techpix/internal/modules/bacen/internal/bulkhead"
	"github.com/wheslleyrimar/techpix/internal/modules/bacen/internal/dict"
	"github.com/wheslleyrimar/techpix/internal/modules/bacen/internal/spi"
	"github.com/wheslleyrimar/techpix/internal/platform/httpx"
	"github.com/wheslleyrimar/techpix/internal/platform/obs"
	"github.com/wheslleyrimar/techpix/internal/platform/tune"
)

type Module struct {
	dict  *dict.Client
	spi   *spi.Client
	ispb  string
	knobs *tune.Estado
	// O compartimento estanque do DICT (Aula 2 · §4.2): a rota nova do
	// strangler passa por aqui; a rota antiga espera junto com todo mundo.
	bulk *bulkhead.Bulkhead
}

var (
	_ DICT    = (*Module)(nil)
	_ SPI     = (*Module)(nil)
	_ ContaPI = (*Module)(nil)
)

type Opcoes struct {
	BaseURL       string
	ISPB          string
	DictTimeout   time.Duration
	DictTTL       time.Duration
	DictTTLNeg    time.Duration
	BreakerFalhas int
	BreakerAberto time.Duration
	SPITimeout    time.Duration
	Knobs         *tune.Estado
}

func New(o Opcoes) *Module {
	knobs := o.Knobs
	if knobs == nil {
		knobs = tune.New()
	}
	return &Module{
		ispb:  o.ISPB,
		knobs: knobs,
		bulk:  bulkhead.New(),
		dict: dict.New(dict.Opcoes{
			BaseURL:       o.BaseURL,
			ISPB:          o.ISPB,
			Timeout:       o.DictTimeout,
			TTL:           o.DictTTL,
			TTLNegativo:   o.DictTTLNeg,
			BreakerFalhas: o.BreakerFalhas,
			BreakerAberto: o.BreakerAberto,
		}),
		spi: spi.New(o.BaseURL, o.SPITimeout),
	}
}

func (m *Module) Nome() string { return "bacen" }

func (m *Module) Rotas(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/bacen/dict/{chave}", m.handleConsultarChave)
	mux.HandleFunc("GET /v1/bacen/estado", m.handleEstado)
	mux.HandleFunc("GET /v1/bacen/spi/{e2e}", m.handleConsultarSPI)
}

// Consultar usa a rota nova — o destino da migração do strangler.
func (m *Module) Consultar(chave string) (*ChavePix, error) {
	return m.ConsultarRota(chave, RotaNova)
}

// ConsultarRota é onde o Strangler Fig (§5.1) e o bulkhead (§4.2) se encontram.
//
//	rota antiga -> o desenho do dia 5: a consulta espera o DICT junto com todo
//	               mundo, segurando um slot do pool compartilhado do monólito.
//	rota nova   -> componente isolado: no máximo N consultas simultâneas ao
//	               DICT. A (N+1)-ésima falha RÁPIDO, e o resto do sistema
//	               nem fica sabendo que o DICT está lento.
func (m *Module) ConsultarRota(chave, rota string) (*ChavePix, error) {
	return m.consultarRota(chave, rota, false)
}

func (m *Module) consultarRota(chave, rota string, ignorarCache bool) (*ChavePix, error) {
	inicio := time.Now()
	if rota == RotaNova {
		obs.Inc("dict.rota_nova")
		if ativo, capacidade := m.knobs.BulkheadAtivo(); ativo {
			if err := m.bulk.Adquirir(capacidade); err != nil {
				obs.Inc("dict.bulkhead_recusa")
				return nil, fmt.Errorf("%w: %v", ErrDictSobrecarga, err)
			}
			defer m.bulk.Liberar()
		}
		defer func() { obs.Observe("dict.consulta_rota_nova", time.Since(inicio)) }()
	} else {
		obs.Inc("dict.rota_antiga")
		defer func() { obs.Observe("dict.consulta_rota_antiga", time.Since(inicio)) }()
	}
	return m.consultar(chave, ignorarCache)
}

// consultar traduz os erros do cliente para o vocabulário do domínio.
// Camada anticorrupção: o resto do sistema nunca vê "HTTP 429".
func (m *Module) consultar(chave string, ignorarCache bool) (*ChavePix, error) {
	e, doCache, err := m.dict.Consultar(chave, ignorarCache)
	switch {
	case errors.Is(err, dict.ErrInvalida):
		return nil, fmt.Errorf("%w: %v", ErrChaveInvalida, err)
	case errors.Is(err, dict.ErrNaoEncontrada):
		return nil, ErrChaveNaoEncontrada
	case errors.Is(err, dict.ErrRateLimited):
		return nil, ErrDictRateLimited
	case errors.Is(err, dict.ErrTimeout):
		return nil, ErrDictTimeout
	case errors.Is(err, breaker.ErrCircuitoAberto):
		return nil, fmt.Errorf("%w: circuito aberto", ErrDictIndisponivel)
	case err != nil:
		return nil, fmt.Errorf("%w: %v", ErrDictIndisponivel, err)
	}

	return &ChavePix{
		Chave: e.Chave, TipoChave: e.TipoChave, ISPB: e.ISPB, Instituicao: e.Instituicao,
		Agencia: e.Agencia, Conta: e.Conta, TipoConta: e.TipoConta,
		Titular: e.Titular, CPFCNPJ: e.CPFCNPJ,
		ConsultadoEm: time.Now(), DoCache: doCache,
	}, nil
}

func (m *Module) Estado() map[string]any {
	ativo, capacidade := m.knobs.BulkheadAtivo()
	return map[string]any{
		"ispb_techpix": m.ispb,
		"dict":         m.dict.Estado(),
		"bulkhead": map[string]any{
			"ativo":      ativo,
			"capacidade": capacidade,
			"uso":        m.bulk.Snapshot(),
			"nota":       "compartimento estanque (§4.2): lentidao do DICT ocupa no maximo N slots",
		},
		"strangler_pct_rota_nova": m.knobs.StranglerAtual(),
	}
}

// ExtratoContaPI entrega o extrato do BACEN para a reconciliação (§5.5).
func (m *Module) ExtratoContaPI() ([]MovimentoContaPI, error) {
	movs, err := m.spi.ExtratoContaPI()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSPIIndisponivel, err)
	}
	out := make([]MovimentoContaPI, 0, len(movs))
	for _, mv := range movs {
		out = append(out, MovimentoContaPI{
			E2EID: mv.E2EID, ValorCentavos: mv.ValorCentavos,
			Status: mv.Status, LiquidadoEm: mv.LiquidadoEm,
		})
	}
	return out, nil
}

func (m *Module) Enviar(req Pacs008) (*Pacs002, error) {
	r, err := m.spi.Enviar(spi.Pacs008{
		E2EID: req.E2EID, ISPBPagador: req.ISPBPagador, ISPBRecebedor: req.ISPBRecebedor,
		ChaveRecebedor: req.ChaveRecebedor, ValorCentavos: req.ValorCentavos, Descricao: req.Descricao,
	})
	return traduzirSPI(r, err)
}

// ConsultarStatus tem nome diferente de Consultar (DICT) porque as duas
// interfaces convivem no mesmo módulo — DICT e SPI são trilhos distintos.
func (m *Module) ConsultarStatus(e2eID string) (*Pacs002, error) {
	r, err := m.spi.Consultar(e2eID)
	return traduzirSPI(r, err)
}

func traduzirSPI(r *spi.Pacs002, err error) (*Pacs002, error) {
	switch {
	case errors.Is(err, spi.ErrTimeout):
		return nil, ErrSPITimeout
	case errors.Is(err, spi.ErrNaoEncontrado):
		return nil, ErrSPINaoEncontrado
	case err != nil:
		return nil, fmt.Errorf("%w: %v", ErrSPIIndisponivel, err)
	}
	return &Pacs002{E2EID: r.E2EID, Status: r.Status, Motivo: r.Motivo, LiquidadoEm: r.LiquidadoEm}, nil
}

// ---------------------------------------------------------------------------
// HTTP — endpoints de inspeção, úteis ao vivo em aula
// ---------------------------------------------------------------------------

func (m *Module) handleConsultarChave(w http.ResponseWriter, r *http.Request) {
	// `?rota=antiga` percorre o caminho velho do strangler; `?fresco=1` ignora
	// o cache — é o que permite à demo da Fratura 2 realmente ESPERAR o DICT.
	rota := RotaNova
	if r.URL.Query().Get("rota") == RotaAntiga {
		rota = RotaAntiga
	}
	fresco := r.URL.Query().Get("fresco") != ""

	inicio := time.Now()
	e, err := m.consultarRota(r.PathValue("chave"), rota, fresco)
	ms := float64(time.Since(inicio).Microseconds()) / 1000

	switch {
	case errors.Is(err, ErrChaveInvalida):
		httpx.Fail(w, http.StatusBadRequest, "CHAVE_INVALIDA",
			err.Error()+" (bloqueada localmente: nenhum token do DICT foi gasto)", nil)
	case errors.Is(err, ErrChaveNaoEncontrada):
		httpx.Fail(w, http.StatusNotFound, "CHAVE_NAO_ENCONTRADA",
			"chave inexistente no DICT (custou 20 tokens do balde)", nil)
	case errors.Is(err, ErrDictRateLimited):
		httpx.Fail(w, http.StatusTooManyRequests, "DICT_RATE_LIMITED", err.Error(), nil)
	case errors.Is(err, ErrDictSobrecarga):
		httpx.Fail(w, http.StatusServiceUnavailable, "DICT_SOBRECARREGADO",
			err.Error()+" — falha rapida: o resto do sistema segue com seus recursos", nil)
	case err != nil:
		httpx.Fail(w, http.StatusServiceUnavailable, "DICT_INDISPONIVEL", err.Error(), nil)
	default:
		httpx.JSON(w, http.StatusOK, map[string]any{"chave": e, "latencia_ms": ms})
	}
}

func (m *Module) handleEstado(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, m.Estado())
}

func (m *Module) handleConsultarSPI(w http.ResponseWriter, r *http.Request) {
	res, err := m.ConsultarStatus(r.PathValue("e2e"))
	if errors.Is(err, ErrSPINaoEncontrado) {
		httpx.Fail(w, http.StatusNotFound, "E2E_DESCONHECIDO", "o SPI nao conhece este EndToEndId", nil)
		return
	}
	if err != nil {
		httpx.Fail(w, http.StatusServiceUnavailable, "SPI_INDISPONIVEL", err.Error(), nil)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}
