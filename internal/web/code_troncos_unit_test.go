package web

import (
	"context"
	"testing"

	"jighub/internal/blame"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func TestParseCodeRef(t *testing.T) {
	cases := []struct {
		in   string
		want codeRef
		ok   bool
	}{
		{"src/a.go", codeRef{Rest: "src/a.go"}, true},
		{"@35/src/a.go", codeRef{Tx: 35, HasRef: true, Rest: "src/a.go"}, true},
		{"/@7", codeRef{Tx: 7, HasRef: true}, true},
		{"v1@12/src/a.go", codeRef{Trunk: "v1", Tx: 12, HasRef: true, Rest: "src/a.go"}, true},
		{"v1@tip", codeRef{Trunk: "v1"}, true},
		{"v1@tip/docs/x.md", codeRef{Trunk: "v1", Rest: "docs/x.md"}, true},
		{"propuesta~12@5/x", codeRef{Trunk: "propuesta/12", Tx: 5, HasRef: true, Rest: "x"}, true},
		{"v1.4@2", codeRef{Trunk: "v1.4", Tx: 2, HasRef: true}, true},
		{"principal@3/x", codeRef{}, false},
		{"principal@tip", codeRef{}, false},
		{"v1@0/x", codeRef{}, false},
		{"@0/x", codeRef{}, false},
		{"@abc/x", codeRef{}, false},
		{"V1@3/x", codeRef{Rest: "V1@3/x"}, true}, // las mayúsculas no son un tronco: es una carpeta
		{"", codeRef{}, true},
	}
	for _, c := range cases {
		got, ok := parseCodeRef(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("parseCodeRef(%q) = %+v,%v; quería %+v,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestParseTxRef(t *testing.T) {
	cases := []struct {
		in, def string
		trunk   string
		tx      uint64
		tip, ok bool
	}{
		{"", "", "", 0, true, true},
		{"punta", "v1", "v1", 0, true, true},
		{"TIP", "", "", 0, true, true},
		{"@12", "", "", 12, false, true},
		{"12", "v1", "v1", 12, false, true},
		{" @12 ", "v1", "v1", 12, false, true},
		{"v1@12", "", "v1", 12, false, true},
		{"v1@tip", "", "v1", 0, true, true},
		{"principal@5", "v1", "", 5, false, true},
		{"propuesta~12@5", "", "propuesta/12", 5, false, true},
		{"propuesta/12@5", "", "propuesta/12", 5, false, true},
		{"@0", "", "", 0, false, false},
		{"abc", "", "", 0, false, false},
		{"v1@x", "", "", 0, false, false},
		{"V1@3", "", "", 0, false, false},
	}
	for _, c := range cases {
		trunk, tx, tip, ok := parseTxRef(c.in, c.def)
		if ok != c.ok || (ok && (trunk != c.trunk || tx != c.tx || tip != c.tip)) {
			t.Errorf("parseTxRef(%q, %q) = %q,%d,%v,%v; quería %q,%d,%v,%v", c.in, c.def, trunk, tx, tip, ok, c.trunk, c.tx, c.tip, c.ok)
		}
	}
}

func TestParseRangeTronco(t *testing.T) {
	cases := []struct {
		in     string
		trunk  string
		a, b   uint64
		wantOK bool
	}{
		{"@35..@42", "", 35, 42, true},
		{"0..7", "", 0, 7, true},
		{"@3..9", "", 3, 9, true},
		{"v1@10..12", "v1", 10, 12, true},
		{"v1@10..@12", "v1", 10, 12, true},
		{"propuesta~12@3..5", "propuesta/12", 3, 5, true},
		{"principal@1..2", "", 1, 2, true},
		{"@1..x", "", 0, 0, false},
		{"V1@1..2", "", 0, 0, false},
		{"v1@..2", "", 0, 0, false},
	}
	for _, c := range cases {
		trunk, a, b, ok := parseRangeT(c.in)
		if ok != c.wantOK || (ok && (trunk != c.trunk || a != c.a || b != c.b)) {
			t.Errorf("parseRangeT(%q) = %q,%d,%d,%v", c.in, trunk, a, b, ok)
		}
	}
}

func TestTrunkSlug(t *testing.T) {
	if got := vbase.TrunkSlug("propuesta/12"); got != "propuesta~12" {
		t.Errorf("trunkSlug = %q", got)
	}
	if got := trunkFromSlug(vbase.TrunkSlug("a/b/c")); got != "a/b/c" {
		t.Errorf("ida y vuelta = %q", got)
	}
	if got, want := vbase.RefSeg("", 5), "@5"; got != want {
		t.Errorf("refSeg principal = %q", got)
	}
	if got, want := vbase.RefSeg("propuesta/12", 5), "propuesta~12@5"; got != want {
		t.Errorf("refSeg = %q", got)
	}
	if got, want := vbase.RangeSeg("", 1, 3), "@1..@3"; got != want {
		t.Errorf("rangeSeg principal = %q", got)
	}
	if got, want := vbase.RangeSeg("v1", 1, 3), "v1@1..3"; got != want {
		t.Errorf("rangeSeg = %q", got)
	}
	// lo que se escribe se vuelve a leer igual
	if trunk, a, b, ok := parseRangeT(vbase.RangeSeg("propuesta/12", 4, 9)); !ok || trunk != "propuesta/12" || a != 4 || b != 9 {
		t.Errorf("rango de ida y vuelta = %q %d %d %v", trunk, a, b, ok)
	}
	if cr, ok := parseCodeRef(vbase.RefSeg("propuesta/12", 8) + "/x.go"); !ok || cr.Trunk != "propuesta/12" || cr.Tx != 8 || cr.Rest != "x.go" {
		t.Errorf("ref de ida y vuelta = %+v %v", cr, ok)
	}
}

func TestCodeLinksTronco(t *testing.T) {
	old := vbase.CodeLinks{Base: "/e/p", Trunk: "v1", Tx: 12}
	tip := vbase.CodeLinks{Base: "/e/p", Trunk: "v1", Tx: 12, AtTip: true}
	if got := old.Tree(""); got != "/e/p/arbol/v1@12" {
		t.Errorf("raíz = %q", got)
	}
	if got := tip.Tree(""); got != "/e/p/arbol/v1@tip" {
		t.Errorf("raíz en la punta = %q", got)
	}
	if got := old.Tree("src/x"); got != "/e/p/arbol/v1@12/src/x" {
		t.Errorf("carpeta = %q", got)
	}
	if got := old.File("a b/c.go"); got != "/e/p/archivo/v1@12/a%20b/c.go" {
		t.Errorf("archivo = %q", got)
	}
	if got := tip.File("a.go"); got != "/e/p/archivo/v1@tip/a.go" {
		t.Errorf("archivo en la punta = %q", got)
	}
	if got := tip.PermaFile("a.go"); got != "/e/p/archivo/v1@12/a.go" {
		t.Errorf("el enlace permanente siempre lleva @N: %q", got)
	}
	if got := tip.PermaTree("src"); got != "/e/p/arbol/v1@12/src" {
		t.Errorf("carpeta permanente = %q", got)
	}
	if got := tip.Raw("a.go"); got != "/e/p/crudo/v1@12/a.go" {
		t.Errorf("crudo = %q", got)
	}
	if got := old.History("a.go"); got != "/e/p/historia/a.go?hasta=v1@12" {
		t.Errorf("historia = %q", got)
	}
	if got := tip.History("a.go"); got != "/e/p/historia/a.go?hasta=v1@tip" {
		t.Errorf("historia en la punta = %q", got)
	}
	if got := old.ArbolURL("src"); got != "/e/p/arbol-lateral/v1@12/src" {
		t.Errorf("árbol lateral = %q", got)
	}
	if got := old.FileBase(5); got != "/e/p/archivo/v1@5" {
		t.Errorf("base de archivos del markdown = %q", got)
	}
	if got := old.RawBase(5); got != "/e/p/crudo/v1@5" {
		t.Errorf("base de crudos del markdown = %q", got)
	}
	if got := old.CodeAt(7).File("a.go"); got != "/e/p/archivo/v1@7/a.go" {
		t.Errorf("codeAt conserva el tronco: %q", got)
	}
	// un nombre con barra es un solo segmento
	slash := vbase.CodeLinks{Base: "/e/p", Trunk: "propuesta/12", Tx: 3}
	if got := slash.File("a.go"); got != "/e/p/archivo/propuesta~12@3/a.go" {
		t.Errorf("tronco con barra = %q", got)
	}
	// principal no cambia
	if got := (vbase.CodeLinks{Base: "/e/p", Tx: 9}).File("a.go"); got != "/e/p/archivo/@9/a.go" {
		t.Errorf("principal = %q", got)
	}
	if got := (vbase.CodeLinks{Base: "/e/p", AtTip: true}).Tree(""); got != "/e/p/arbol/" {
		t.Errorf("principal en la punta = %q", got)
	}
}

func TestProjectRefTronco(t *testing.T) {
	ref := vbase.ProjectRef{Org: store.Organization{Slug: "e"}, Project: store.Project{Slug: "p"}}
	if got := ref.TxHref(12); got != "/e/p/cambio/12" {
		t.Errorf("cambio de principal = %q", got)
	}
	if got := ref.TroncoHref(0); got != "/e/p/tronco" {
		t.Errorf("tronco de principal = %q", got)
	}
	if got := ref.TroncoHref(40); got != "/e/p/tronco?hasta=40" {
		t.Errorf("tronco de principal hasta 40 = %q", got)
	}
	ref.Trunk = "v1"
	if got := ref.TxHref(12); got != "/e/p/comparar/v1@11..12" {
		t.Errorf("cambio de v1 = %q", got)
	}
	if got := ref.TxHref(1); got != "/e/p/comparar/v1@0..1" {
		t.Errorf("origen de v1 = %q", got)
	}
	if got := ref.TroncoHref(0); got != "/e/p/tronco?tronco=v1" {
		t.Errorf("tronco de v1 = %q", got)
	}
	ref.Trunk = "propuesta/12"
	if got := ref.TroncoHref(40); got != "/e/p/tronco?tronco=propuesta%2F12&hasta=40" {
		t.Errorf("tronco con barra = %q", got)
	}
	if got := ref.TxHref(3); got != "/e/p/comparar/propuesta~12@2..3" {
		t.Errorf("cambio de un tronco con barra = %q", got)
	}
}

func TestScopeKeyDistingueTroncos(t *testing.T) {
	p := store.Project{JigdProject: "jig"}
	key := jigKey(p)
	ctx := context.Background()
	if got := scopeKey(ctx, p); got != key {
		t.Errorf("principal = %q", got)
	}
	if got := scopeKey(jigd.WithTrunk(ctx, "principal"), p); got != key {
		t.Errorf("principal explícito = %q", got)
	}
	a, b := scopeKey(jigd.WithTrunk(ctx, "v1"), p), scopeKey(jigd.WithTrunk(ctx, "v2"), p)
	if a == b || a == key || b == key {
		t.Errorf("las claves de dos troncos y de principal deben ser distintas: %q %q", a, b)
	}
	if got := scopeOf(jigd.WithTrunk(ctx, "v1"), "otro"); got == "otro" {
		t.Errorf("scopeOf debe añadir el tronco: %q", got)
	}
}

func TestSetBlameConservaElTroncoEnLaAutoriaAnterior(t *testing.T) {
	vm := vbase.FileVM{
		L:    vbase.CodeLinks{Base: "/e/p", Trunk: "v1", Tx: 3},
		Path: "a.go",
		Hist: []vbase.PriorTouch{{Tx: 3}, {Tx: 1}},
	}
	lines := []vbase.BlameLine{{Tx: 1}, {Tx: 1}, {Tx: 3}, {Tx: 2}}
	vm.SetBlame(lines, blame.Result{Tx: 3})
	if vm.BState != vbase.BlameReady {
		t.Fatalf("estado = %q", vm.BState)
	}
	heads, counts := []bool{true, false, true, true}, []int{2, 0, 1, 1}
	for i, bl := range vm.Blame {
		if bl.Head != heads[i] || bl.Count != counts[i] {
			t.Errorf("línea %d: Head=%v Count=%d, quería %v %d", i+1, bl.Head, bl.Count, heads[i], counts[i])
		}
	}
	// el bloque de @3 (línea 3) pregunta por lo de antes de @3 en el mismo tronco
	if got := vm.Blame[2].Prior; got != "/e/p/historia-lineas/v1@3/a.go?l=3&antes=3" {
		t.Errorf("autoría anterior = %q", got)
	}
	// @1 creó el archivo: no hay anterior que ver
	if vm.Blame[0].Prior != "" || vm.Blame[0].NoPrior == "" {
		t.Errorf("el primer cambio no tiene anterior: %q %q", vm.Blame[0].Prior, vm.Blame[0].NoPrior)
	}
}

func TestRowsOfRecordsUsaElVerdeDelTronco(t *testing.T) {
	st := vbase.Status{Tip: 3, Green: 2}
	of := uint64(1)
	rows := rowsOfRecords(st, []jigd.Record{
		{Tx: 3, Agent: "maria", Motive: "c", Files: 2},
		{Tx: 2, Agent: "maria", Motive: "b"},
		{Tx: 4, Agent: "ana", Kind: jigd.Kind{Type: "revert", Of: &of}},
	})
	if len(rows) != 3 || !rows[0].IsTip || rows[0].IsGreen || !rows[1].IsGreen || rows[1].IsTip {
		t.Fatalf("filas = %+v", rows)
	}
	if rows[0].State.Kind != "sin-probar" || rows[1].State.Kind != "probado" {
		t.Errorf("estados = %q %q", rows[0].State.Kind, rows[1].State.Kind)
	}
	if rows[2].RevertOf != 1 || rows[2].State.Kind != "reversion" {
		t.Errorf("reversión = %+v", rows[2])
	}
	if rows[0].Files != 2 {
		t.Errorf("archivos = %d", rows[0].Files)
	}
}

func TestSelHrefLlevaALaMismaRutaEnOtroTronco(t *testing.T) {
	if got := vcodigo.SelHref("/e/p", "codigo", "", "src/a.go"); got != "/e/p/ir?ref=punta&ruta=src%2Fa.go" {
		t.Errorf("a principal = %q", got)
	}
	if got := vcodigo.SelHref("/e/p", "codigo", "v1", "src/a.go"); got != "/e/p/ir?ref=v1@tip&ruta=src%2Fa.go" {
		t.Errorf("a v1 = %q", got)
	}
	if got := vcodigo.SelHref("/e/p", "codigo", "propuesta/12", ""); got != "/e/p/ir?ref=propuesta~12@tip&ruta=" {
		t.Errorf("a un tronco con barra = %q", got)
	}
	if got := vcodigo.SelHref("/e/p", "tronco", "", ""); got != "/e/p/tronco" {
		t.Errorf("Tronco de principal = %q", got)
	}
	if got := vcodigo.SelHref("/e/p", "tronco", "v1", ""); got != "/e/p/tronco?tronco=v1" {
		t.Errorf("Tronco de v1 = %q", got)
	}
}
