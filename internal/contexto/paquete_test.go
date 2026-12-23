package contexto

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestTerminosDeUnEncargo(t *testing.T) {
	words, paths := Terms("Arreglar que CobrarPedido falla en internal/pago/cobro.go:12 cuando el importe es 0; mira README.md y max_total.")
	if !slices.Equal(paths, []string{"internal/pago/cobro.go", "README.md"}) {
		t.Errorf("rutas: %v", paths)
	}
	if len(words) < 2 || words[0] != "CobrarPedido" || words[1] != "max_total" || !slices.Contains(words, "importe") {
		t.Errorf("palabras: %v", words)
	}
	if slices.Contains(words, "que") || slices.Contains(words, "falla") {
		t.Errorf("sobran las vacías: %v", words)
	}
}

func TestOrdenDeArchivos(t *testing.T) {
	var r Ranking
	NameMatches(&r, []File{{Path: "pago/cobro.go"}, {Path: "pago/cobro_test.go"}, {Path: "vendor/x/cobro.go"}}, []string{"cobro"})
	r.Add("api/uso.go", 8, "usa Cobrar")
	r.Add("api/uso.go", 8, "usa Cobrar")
	got := r.Top(3, nil)
	if got[0] != "pago/cobro.go" || slices.Contains(got, "vendor/x/cobro.go") {
		t.Errorf("orden: %v", got)
	}
}

func TestRecorteAlTamanoPedido(t *testing.T) {
	p := &Pack{Tx: 3, Terms: []string{"cobro"}, UntrustedText: "datos"}
	for i := range MaxFiles {
		f := PackFile{Path: "pago/archivo" + strconv.Itoa(i) + ".go", Why: []string{"pedido"}, LastChange: &Change{Tx: 1, Agent: "a", Motive: "crea"}}
		for j := range 14 {
			f.Definitions = append(f.Definitions, Def{Name: "F" + strconv.Itoa(j), Kind: "func", Line: j + 1, Sig: "func F() <int>", Match: j == 13})
		}
		f.Snippets = []Snippet{{Name: "F13", From: 1, To: 30, Text: strings.Repeat("x = 1\n", 100)}}
		p.Files = append(p.Files, f)
	}
	for _, max := range []int{MaxPackBytes, DefaultBytes, MinBytes} {
		Fit(p, max)
		if Size(p) > max {
			t.Fatalf("no cabe en %d: %d", max, Size(p))
		}
	}
	if !p.Truncated || len(p.Files) == 0 || len(p.Files)+len(p.Omitted) == 0 {
		t.Errorf("%+v", p)
	}
	Fit(p, 1) // termina aunque no se pueda
}
