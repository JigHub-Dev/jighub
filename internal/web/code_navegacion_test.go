package web

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"jighub/internal/blame"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// arbolDePrueba arma un lector de carpetas sobre un mapa ruta de carpeta -> entradas.
func tArbol(m map[string][]vcodigo.Entry) func(dir vcodigo.Entry) ([]vcodigo.Entry, error) {
	return func(dir vcodigo.Entry) ([]vcodigo.Entry, error) {
		es, ok := m[dir.Path]
		if !ok {
			return nil, os.ErrNotExist
		}
		return es, nil
	}
}

func tCarpeta(path string) vcodigo.Entry {
	return vcodigo.Entry{Name: path[strings.LastIndex(path, "/")+1:], Path: path, Dir: true, Files: 1}
}

func tArchivo(path string) vcodigo.Entry {
	return vcodigo.Entry{Name: path[strings.LastIndex(path, "/")+1:], Path: path}
}

func tRutas(es []vcodigo.Entry) string {
	var out []string
	for _, e := range es {
		out = append(out, e.Path)
	}
	return strings.Join(out, " > ")
}

func TestCompactChainSigueCarpetasDeUnSoloHijo(t *testing.T) {
	list := tArbol(map[string][]vcodigo.Entry{
		"a":     {tCarpeta("a/b")},
		"a/b":   {tCarpeta("a/b/c")},
		"a/b/c": {tArchivo("a/b/c/x.go"), tArchivo("a/b/c/y.go")},
	})
	if got := tRutas(compactChain(tCarpeta("a"), list, maxCadena)); got != "a > a/b > a/b/c" {
		t.Errorf("cadena: %q", got)
	}
}

func TestCompactChainSeParaDondeDebe(t *testing.T) {
	casos := []struct {
		nombre string
		arbol  map[string][]vcodigo.Entry
		quiere string
	}{
		{"un solo archivo", map[string][]vcodigo.Entry{"a": {tArchivo("a/x.go")}}, "a"},
		{"una carpeta y un archivo", map[string][]vcodigo.Entry{"a": {tCarpeta("a/b"), tArchivo("a/x.go")}}, "a"},
		{"dos carpetas", map[string][]vcodigo.Entry{"a": {tCarpeta("a/b"), tCarpeta("a/c")}}, "a"},
		{"un enlace simbólico", map[string][]vcodigo.Entry{"a": {{Name: "l", Path: "a/l", Symlink: true}}}, "a"},
		{"carpeta vacía", map[string][]vcodigo.Entry{"a": {}}, "a"},
		{"el hijo no se puede leer", map[string][]vcodigo.Entry{"a": {tCarpeta("a/b")}}, "a > a/b"},
	}
	for _, c := range casos {
		if got := tRutas(compactChain(tCarpeta("a"), tArbol(c.arbol), maxCadena)); got != c.quiere {
			t.Errorf("%s: %q, quería %q", c.nombre, got, c.quiere)
		}
	}
}

func TestCompactChainTieneTope(t *testing.T) {
	m := map[string][]vcodigo.Entry{}
	ruta := "p0"
	for i := 1; i <= 10; i++ {
		hijo := ruta + "/p" + string(rune('0'+i%10))
		m[ruta] = []vcodigo.Entry{tCarpeta(hijo)}
		ruta = hijo
	}
	m[ruta] = []vcodigo.Entry{tArchivo(ruta + "/f.txt")}
	ch := compactChain(tCarpeta("p0"), tArbol(m), maxCadena)
	if len(ch) != maxCadena {
		t.Fatalf("la cadena debe cortarse en %d tramos, tiene %d: %s", maxCadena, len(ch), tRutas(ch))
	}
	if ch[0].Path != "p0" || ch[maxCadena-1].Path != "p0/p1/p2/p3/p4/p5" {
		t.Errorf("tramos: %s", tRutas(ch))
	}
}

func TestCompactChainConErrorDeLista(t *testing.T) {
	list := func(vcodigo.Entry) ([]vcodigo.Entry, error) { return nil, errors.New("jigd no responde") }
	if ch := compactChain(tCarpeta("a"), list, maxCadena); len(ch) != 1 {
		t.Errorf("con error la fila queda como estaba: %s", tRutas(ch))
	}
}

// Una carpeta que no ha cambiado se lee en el @N de su último cambio: tras otro land ya está en memoria.
func TestUnchangedSince(t *testing.T) {
	ctx := context.Background()
	dir := tCarpeta("a")
	for _, c := range []struct{ ultimo, tx, quiere uint64 }{{3, 9, 3}, {9, 9, 9}, {0, 9, 9}, {12, 9, 9}} {
		dir.LastTx = c.ultimo
		if got := unchangedSince(ctx, c.tx, dir); got != c.quiere {
			t.Errorf("último @%d en @%d: @%d, quería @%d", c.ultimo, c.tx, got, c.quiere)
		}
	}
	dir.LastTx = 3
	if got := unchangedSince(jigd.WithTrunk(ctx, "v1"), 9, dir); got != 9 {
		t.Errorf("en un tronco de versión: @%d", got)
	}
}

func TestExistedBefore(t *testing.T) {
	hist := []vbase.PriorTouch{{Tx: 7, Op: "modify"}, {Tx: 5, Op: "add"}, {Tx: 4, Op: "delete"}, {Tx: 1, Op: "add"}}
	casos := []struct {
		tx        uint64
		truncated bool
		quiere    bool
	}{
		{7, false, true},  // lo anterior es el add de @5
		{5, false, false}, // lo anterior es un borrado
		{4, false, true},  // lo anterior es el add de @1
		{1, false, false}, // nada antes: el cambio creó el archivo
		{1, true, true},   // la historia leída pudo recortarse: no se afirma que lo creó
		{9, false, true},
	}
	for _, c := range casos {
		if got := vbase.ExistedBefore(hist, c.tx, c.truncated); got != c.quiere {
			t.Errorf("existedBefore(@%d, truncada=%v) = %v", c.tx, c.truncated, got)
		}
	}
	if vbase.ExistedBefore(nil, 3, false) {
		t.Error("sin toques anteriores no existía")
	}
}

func TestFillPriorEnlazaCadaBloqueAlAnterior(t *testing.T) {
	vm := vbase.FileVM{Path: "src/a.go", L: vbase.CodeLinks{Base: "/equipo/jig", Tx: 3},
		Hist:  []vbase.PriorTouch{{Tx: 2, Op: "modify"}, {Tx: 1, Op: "add"}},
		Blame: []vbase.BlameLine{{Tx: 1}, {Tx: 1}, {Tx: 2}, {Tx: 2}, {Tx: 1}}}
	vm.FillPrior(blame.Result{})
	// el bloque de @1 (dos líneas) creó el archivo; el de @2 (líneas 3 y 4) pregunta por lo de antes desde su primera línea
	for _, i := range []int{0, 1} {
		if vm.Blame[i].Prior != "" || !strings.Contains(vm.Blame[i].NoPrior, "creó el archivo") {
			t.Errorf("línea %d: %+v", i+1, vm.Blame[i])
		}
	}
	for _, i := range []int{2, 3} {
		if vm.Blame[i].Prior != "/equipo/jig/historia-lineas/@3/src/a.go?l=3&antes=2" || vm.Blame[i].NoPrior != "" {
			t.Errorf("línea %d: %+v", i+1, vm.Blame[i])
		}
	}
	// el último bloque vuelve a ser de @1: su ancla es su propia primera línea (la 5)
	if vm.Blame[4].NoPrior == "" || vm.Blame[4].Prior != "" {
		t.Errorf("línea 5: %+v", vm.Blame[4])
	}
}

// Con renombres no se sabe aquí cómo se llamaba antes de cada cambio: todos preguntan a la historia de líneas, también el que
// escribió con el nombre de antes, que antes quedaba sin salida.
func TestFillPriorNoSeRindeSiElArchivoSeRenombro(t *testing.T) {
	vm := vbase.FileVM{Path: "src/b.go", L: vbase.CodeLinks{Base: "/equipo/jig", Tx: 3}, Hist: []vbase.PriorTouch{{Tx: 2, Op: "add"}}, Blame: []vbase.BlameLine{{Tx: 1}, {Tx: 2}}}
	vm.FillPrior(blame.Result{RenamedFrom: []string{"viejo.go"}})
	if vm.Blame[1].Prior != "/equipo/jig/historia-lineas/@3/src/b.go?l=2&antes=2" || vm.Blame[1].NoPrior != "" {
		t.Errorf("antes de @2 el archivo tenía otro nombre: %+v", vm.Blame[1])
	}
	if vm.Blame[0].Prior != "" || vm.Blame[0].NoPrior == "" { // @1 es el primero del proyecto
		t.Errorf("antes de @1 no hay nada: %+v", vm.Blame[0])
	}
}

func TestFillPriorTrasUnBorrado(t *testing.T) {
	vm := vbase.FileVM{Path: "x.go", L: vbase.CodeLinks{Base: "/e/p", Tx: 9}, Hist: []vbase.PriorTouch{{Tx: 5, Op: "add"}, {Tx: 4, Op: "delete"}, {Tx: 1, Op: "add"}}, Blame: []vbase.BlameLine{{Tx: 5}}}
	vm.FillPrior(blame.Result{})
	if vm.Blame[0].Prior != "" || vm.Blame[0].NoPrior == "" {
		t.Errorf("en @4 el archivo ya no existía: %+v", vm.Blame[0])
	}
}

func TestZoneNoteTitleDiceZonaPatronesYQuienDecide(t *testing.T) {
	n := vbase.ZoneNote{Zones: []string{"pagos"}, Rules: []string{"pagos/**"}}
	t1 := n.Title(false)
	for _, quiere := range []string{"Zona protegida «pagos»", "patrones: pagos/**", "esta ruta", "persona con permiso para aprobar", "política de zonas vigente"} {
		if !strings.Contains(t1, quiere) {
			t.Errorf("falta %q en %q", quiere, t1)
		}
	}
	if t2 := n.Title(true); !strings.Contains(t2, "algo dentro de esta carpeta") {
		t.Errorf("una carpeta se describe como carpeta: %q", t2)
	}
	if t3 := (vbase.ZoneNote{Zones: []string{"a", "b"}}).Title(false); !strings.Contains(t3, "Zonas protegidas «a, b»") || strings.Contains(t3, "patrones") {
		t.Errorf("varias zonas, sin patrones: %q", t3)
	}
}

func TestChainCrumbsLlevanElEnlaceDeCadaTramo(t *testing.T) {
	l := vbase.CodeLinks{Base: "/equipo/jig", Tx: 4}
	got := chainCrumbs(l, []vcodigo.Entry{tCarpeta("a"), tCarpeta("a/b")})
	if len(got) != 2 || got[0].Label != "a" || got[0].Href != "/equipo/jig/arbol/@4/a" || got[1].Href != "/equipo/jig/arbol/@4/a/b" {
		t.Errorf("tramos: %+v", got)
	}
	row := vcodigo.EntryRow{Entry: tCarpeta("a"), Chain: got}
	if row.ChainPath() != "a/b" {
		t.Errorf("ruta de la cadena: %q", row.ChainPath())
	}
}

// En pantalla estrecha el árbol no se arma: un Server sin motor ni memoria se rompería al leer cualquier carpeta.
func TestArbolEnPantallaEstrechaNoLeeCarpetas(t *testing.T) {
	l := vbase.CodeLinks{Base: "/equipo/jig", Tx: 7, AtTip: true}
	vm := (&Server{}).arbolFor(context.Background(), store.Project{}, l, "a b/c.go", true, true)
	if vm == nil || len(vm.Root.Nodes) != 0 {
		t.Fatalf("panel: %+v", vm)
	}
	if vm.Pide != "/equipo/jig/arbol-lateral/@7/?actual=a+b%2Fc.go&punta=1" || vm.Carpeta != "/equipo/jig/arbol/a%20b" || vm.Src != "/equipo/jig||punta" {
		t.Errorf("Pide %q, Carpeta %q, Src %q", vm.Pide, vm.Carpeta, vm.Src)
	}
}

// Lo subido desde git es del autor de la confirmación también línea a línea, no de quien lo subió.
func TestLaAutoriaDeLoSubidoDesdeGitEsDelAutorDeGit(t *testing.T) {
	vm := vbase.FileVM{Path: "x.go", L: vbase.CodeLinks{Base: "/e/p", Tx: 9}}
	vm.SetBlame([]vbase.BlameLine{{Tx: 1, Agent: "quien-subio", GitAuthor: "Ana Pérez"}, {Tx: 1, Agent: "quien-subio", GitAuthor: "Ana Pérez"}, {Tx: 2, Agent: "bot"}}, blame.Result{Tx: 9})
	if len(vm.Shares) != 2 || vm.Shares[0].Agent != "Ana Pérez" || vm.Shares[0].Lines != 2 || vm.Shares[1].Agent != "bot" {
		t.Errorf("reparto: %+v", vm.Shares)
	}
}
