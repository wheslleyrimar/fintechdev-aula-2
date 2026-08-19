// A fitness function DISPARADA da Aula 2 · §2 — o nosso "ArchUnit".
//
// A regra de ouro do monólito modular ("nenhum módulo lê a tabela de outro;
// toda comunicação passa por interface explícita") vira aqui uma checagem que
// QUEBRA O BUILD. Deixa de ser acordo de cavalheiros — que todo mundo esquece
// sob pressão de prazo — e vira teste que ninguém burla sem perceber.
//
// Duas regras:
//
//  1. nenhum pacote importa o `internal/` de OUTRO módulo (o compilador de Go
//     já impede; o teste torna a regra legível e à prova de refatoração);
//  2. módulo só depende de módulo DECLARADO no mapa abaixo — o mesmo desenho
//     da composição no main.go. Dependência nova exige mudança consciente
//     aqui, no código de arquitetura, não um import distraído.
//
// Este teste não abre banco nenhum: roda em milissegundos, a cada PR.
package tests

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const raizModulos = "github.com/wheslleyrimar/techpix/internal/modules/"

// dependenciasPermitidas espelha a composição do main.go. Se você precisa
// mudar isto, você está mudando a ARQUITETURA — faça de propósito.
var dependenciasPermitidas = map[string][]string{
	"accounts":  {"ledger", "idempotency"},
	"bacen":     {},
	"filas":     {},
	"idempotency": {},
	"ledger":    {"outbox"},
	"loadgen":   {},
	"outbox":    {},
	"pix":       {"ledger", "idempotency", "bacen"},
	"reconcile": {"pix", "bacen"},
	"statement": {"ledger", "outbox"},
	"ui":        {},
}

func TestFronteirasDeModulo(t *testing.T) {
	raiz := "../internal/modules"

	err := filepath.WalkDir(raiz, func(caminho string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(caminho, ".go") {
			return err
		}

		rel, _ := filepath.Rel(raiz, caminho)
		partes := strings.Split(filepath.ToSlash(rel), "/")
		moduloDono := partes[0]

		fset := token.NewFileSet()
		arquivo, err := parser.ParseFile(fset, caminho, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}

		for _, imp := range arquivo.Imports {
			alvo := strings.Trim(imp.Path.Value, `"`)
			if !strings.HasPrefix(alvo, raizModulos) {
				continue // stdlib, platform, dependências externas: fora do escopo
			}
			resto := strings.TrimPrefix(alvo, raizModulos)
			moduloAlvo := strings.Split(resto, "/")[0]

			if moduloAlvo == moduloDono {
				continue // o módulo pode importar o próprio internal, claro
			}

			// Regra 1: internal alheio é INVIOLÁVEL.
			if strings.Contains(resto, "/internal") {
				t.Errorf("%s: modulo %q importa o internal de %q (%s) — a regra de ouro do monolito modular foi violada",
					rel, moduloDono, moduloAlvo, alvo)
				continue
			}

			// Regra 2: dependência entre módulos precisa estar declarada.
			if !permitido(moduloDono, moduloAlvo) {
				t.Errorf("%s: modulo %q depende de %q sem declaracao em dependenciasPermitidas — "+
					"se a dependencia e intencional, declare-a (mudanca de arquitetura e mudanca consciente)",
					rel, moduloDono, moduloAlvo)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func permitido(dono, alvo string) bool {
	for _, p := range dependenciasPermitidas[dono] {
		if p == alvo {
			return true
		}
	}
	return false
}

// TestTodoModuloEstaDeclarado garante que módulo novo não nasce fora do mapa:
// criar `internal/modules/<novo>` sem registrar aqui quebra o build.
func TestTodoModuloEstaDeclarado(t *testing.T) {
	entradas, err := os.ReadDir("../internal/modules")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entradas {
		if !e.IsDir() {
			continue
		}
		if _, ok := dependenciasPermitidas[e.Name()]; !ok {
			t.Errorf("modulo %q existe em internal/modules mas nao esta em dependenciasPermitidas — declare as dependencias dele", e.Name())
		}
	}
}
