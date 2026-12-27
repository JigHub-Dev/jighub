package histlineas_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/histlineas"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
)

// falso es un jig con un solo archivo: un diff por @N, escrito a mano.
type falso struct{ diffs map[uint64]jigd.FileDiff }

func (f falso) LogQuery(_ context.Context, _ string, q jigd.LogQuery) (jigd.LogPage, error) {
	var out jigd.LogPage
	for tx := q.To; tx > 0; tx-- {
		if _, ok := f.diffs[tx]; !ok {
			continue
		}
		if len(out.Records) == q.Limit {
			out.More = true
			break
		}
		out.Records = append(out.Records, jigd.Record{Tx: tx, Agent: "ana", Motive: "cambio " + strconv.FormatUint(tx, 10)})
	}
	return out, nil
}

func (f falso) DiffPath(_ context.Context, _ string, tx any, _ string) (jigd.Diff, error) {
	return jigd.Diff{Files: []jigd.FileDiff{f.diffs[tx.(uint64)]}}, nil
}

// DiffStat no tiene nada que ofrecer: con un solo archivo no hay de dónde mover.
func (f falso) DiffStat(context.Context, string, uint64) (jigd.Diff, error) { return jigd.Diff{}, nil }

func mod(diff string) jigd.FileDiff {
	return jigd.FileDiff{Path: "a", Op: "modify", Added: 1, Diff: diff}
}

func born(n int) jigd.FileDiff {
	var b strings.Builder
	b.WriteString("--- /dev/null\n+++ b/a\n@@ -0,0 +1," + strconv.Itoa(n) + " @@\n")
	for i := 1; i <= n; i++ {
		b.WriteString("+l" + strconv.Itoa(i) + "\n")
	}
	return jigd.FileDiff{Path: "a", Op: "add", Added: n, Diff: b.String()}
}

func txs(r histlineas.Result) []uint64 {
	var out []uint64
	for _, s := range r.Steps {
		out = append(out, s.Record.Tx)
	}
	return out
}

func walk(t *testing.T, src histlineas.Source, tx uint64, from, to int) histlineas.Result {
	t.Helper()
	r, err := histlineas.Walk(context.Background(), src, "p", histlineas.Point{Tx: tx, Path: "a", From: from, To: to})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestLoBorradoDentroCuentaYEnElBordeNo(t *testing.T) {
	src := falso{map[uint64]jigd.FileDiff{
		1: born(6),
		// @2 quita l3: en @2 queda entre las líneas 2 y 3.
		2: mod("--- a/a\n+++ b/a\n@@ -1,6 +1,5 @@\n l1\n l2\n-l3\n l4\n l5\n l6\n"),
	}}
	r := walk(t, src, 2, 2, 3) // l2 y l4: algo se quitó de en medio
	if got := txs(r); !slices.Equal(got, []uint64{2, 1}) || r.Stop != histlineas.StopBorn || r.Steps[0].Removed != 1 || r.Steps[0].Added != 0 {
		t.Fatalf("en medio: %v %s %+v", got, r.Stop, r.Steps)
	}
	// Al deshacer el borrado el tramo vuelve a ser l2..l4.
	if s := r.Steps[1]; s.From != 2 || s.To != 4 || !s.Born {
		t.Errorf("tramo en @1: %+v", s)
	}
	for _, c := range [][2]int{{1, 2}, {3, 4}} { // justo antes y justo después del hueco
		if got := txs(walk(t, src, 2, c[0], c[1])); !slices.Equal(got, []uint64{1}) {
			t.Errorf("%v: el borrado del borde no es del tramo: %v", c, got)
		}
	}
	if s := walk(t, src, 2, 3, 4).Steps[0]; s.From != 4 || s.To != 5 {
		t.Errorf("las líneas de después del borrado bajan una: %+v", s)
	}
}

// «Ver antes»: cada paso dice en qué línea estaba el tramo justo antes, y el que creó el archivo, que no había antes.
func TestCadaPasoDiceDondeEstabaElTramoAntes(t *testing.T) {
	r := walk(t, falso{map[uint64]jigd.FileDiff{
		1: born(3),
		2: mod("--- a/a\n+++ b/a\n@@ -1,3 +1,3 @@\n l1\n-l2\n+dos\n l3\n"),
		3: mod("--- a/a\n+++ b/a\n@@ -1,3 +1,5 @@\n+x\n+y\n l1\n dos\n l3\n"), // corre el tramo sin tocarlo
	}}, 3, 4, 4)
	if got := txs(r); !slices.Equal(got, []uint64{2, 1}) {
		t.Fatalf("pasos: %v", got)
	}
	if s := r.Steps[0]; s.PriorPath != "a" || s.PriorFrom != 2 {
		t.Errorf("antes de @2 era la línea 2: %q %d", s.PriorPath, s.PriorFrom)
	}
	if s := r.Steps[1]; s.PriorPath != "" {
		t.Errorf("@1 creó el archivo: %q %d", s.PriorPath, s.PriorFrom)
	}
}

func TestSePaginaConCursor(t *testing.T) {
	diffs := map[uint64]jigd.FileDiff{1: born(1)}
	const n = histlineas.MaxSteps + 5
	for tx := uint64(2); tx <= n; tx++ {
		diffs[tx] = mod("@@ -1 +1 @@\n-v" + strconv.FormatUint(tx-1, 10) + "\n+v" + strconv.FormatUint(tx, 10) + "\n")
	}
	src := falso{diffs}
	r := walk(t, src, n, 1, 1)
	if len(r.Steps) != histlineas.MaxSteps || r.Stop != histlineas.StopMore || r.Next == nil || r.Next.Tx != 5 || r.Next.From != 1 {
		t.Fatalf("primera página: %d %s %+v", len(r.Steps), r.Stop, r.Next)
	}
	r = walk(t, src, r.Next.Tx, r.Next.From, r.Next.To)
	if got := txs(r); !slices.Equal(got, []uint64{5, 4, 3, 2, 1}) || r.Next != nil || r.Stop != histlineas.StopBorn {
		t.Errorf("segunda: %v %s %+v", got, r.Stop, r.Next)
	}
}

func TestBinarioCorta(t *testing.T) {
	src := falso{map[uint64]jigd.FileDiff{1: born(2), 2: {Path: "a", Op: "modify", Note: "x", NoteCode: jigd.NoteBinary}, 3: mod("@@ -1 +1 @@\n-a\n+b\n")}}
	r := walk(t, src, 3, 1, 1)
	if r.Stop != histlineas.StopUnreadable || r.StopTx != 2 || len(r.Steps) != 1 {
		t.Errorf("%s @%d %v", r.Stop, r.StopTx, txs(r))
	}
}

func TestSoloElPermisoSeSalta(t *testing.T) {
	src := falso{map[uint64]jigd.FileDiff{1: born(1), 2: {Path: "a", Op: "modify", Note: "x", NoteCode: jigd.NoteModeOnly}}}
	if r := walk(t, src, 2, 1, 1); !slices.Equal(txs(r), []uint64{1}) || r.Stop != histlineas.StopBorn {
		t.Errorf("%v %s", txs(r), r.Stop)
	}
}

func TestLasClavesSalenTapadas(t *testing.T) {
	token := "Q7f9Kp2LmZ4xRt8VbN3cHj6WsD1aYg5eU0"
	src := falso{map[uint64]jigd.FileDiff{
		1: born(1),
		2: mod("@@ -1 +1 @@\n-l1\n+t = \"jh_pat_" + token + "\"\n"),
		3: mod("@@ -1 +1 @@\n-t = \"jh_pat_" + token + "\"\n+t = env\n"),
	}}
	r := walk(t, src, 3, 1, 1)
	for _, s := range r.Steps {
		for _, row := range s.Rows {
			if strings.Contains(row.Text, token[:12]) {
				t.Errorf("@%d enseña la clave: %q", s.Record.Tx, row.Text)
			}
		}
	}
	if len(r.Steps) != 3 {
		t.Errorf("%v", txs(r))
	}
}

func TestParseSpan(t *testing.T) {
	for in, want := range map[string][2]int{"3": {3, 3}, "3-9": {3, 9}, "9-3": {3, 9}, "L3-L9": {3, 9}} {
		if a, b, err := histlineas.ParseSpan(in); err != nil || a != want[0] || b != want[1] {
			t.Errorf("%q: %d %d %v", in, a, b, err)
		}
	}
	for _, in := range []string{"", "0", "-3", "3-", "a", "1,2", "3-0"} {
		if _, _, err := histlineas.ParseSpan(in); err == nil {
			t.Errorf("%q debería fallar", in)
		}
	}
}

// Contra el jigd de verdad: el tramo se desplaza, lo de fuera no cuenta y un renombre no corta la historia.
func TestContraJigd(t *testing.T) {
	jd := jigdtest.Start(t)
	body := "uno\ndos\ntres\ncuatro\ncinco\nseis\nsiete\nocho\nnueve\ndiez\n"
	p := jd.NewProject(map[string]string{"a.txt": body})
	change := func(old, new string) uint64 {
		body = strings.Replace(body, old, new, 1)
		return jd.Land(p, "", "cambia "+strings.TrimSpace(old), map[string]string{"a.txt": body})
	}
	dentro := change("dos\n", "DOS\n")
	change("nueve\n", "NUEVE\n")   // fuera del tramo
	change("uno\n", "cero\nuno\n") // desplaza el tramo
	jd.Call("land", map[string]any{"project": p, "motive": "renombra", "task": "renombra", "agent": "jigdtest",
		"files": []map[string]any{{"path": "a.txt", "delete": true}, {"path": "b.txt", "content": body}}})
	body = strings.Replace(body, "tres\n", "TRES\n", 1)
	despues := jd.Land(p, "", "cambia tres", map[string]string{"b.txt": body})

	r, err := histlineas.Walk(context.Background(), jigd.New(jd.Socket), p, histlineas.Point{Tx: despues, Path: "b.txt", From: 3, To: 4}) // DOS y TRES
	if err != nil {
		t.Fatal(err)
	}
	if got := txs(r); !slices.Equal(got, []uint64{despues, dentro, 1}) || r.Stop != histlineas.StopBorn {
		t.Fatalf("%v %s (quería [%d %d 1])", got, r.Stop, despues, dentro)
	}
	if last := r.Steps[2]; last.Path != "a.txt" || last.From != 2 || last.To != 3 {
		t.Errorf("antes del renombre: %+v", last)
	}
}

// movido es un jig con una función que @2 sacó de `b` a un archivo nuevo `a` sin tocarla.
type movido struct{}

var funcion = []string{"func sumaDeImportes(lineas []Linea) int {", "\ttotal := 0", "\tfor _, linea := range lineas { total += linea.Importe }", "\treturn total", "}"}

func diffDe(cabecera string, signo string) string {
	d := cabecera
	for _, l := range funcion {
		d += signo + l + "\n"
	}
	return d
}

func (movido) LogQuery(_ context.Context, _ string, q jigd.LogQuery) (jigd.LogPage, error) {
	txs := map[string][]uint64{"a": {2}, "b": {2, 1}}[q.Path]
	var out jigd.LogPage
	for _, tx := range txs {
		if tx <= q.To {
			out.Records = append(out.Records, jigd.Record{Tx: tx, Agent: "ana"})
		}
	}
	return out, nil
}

func (movido) DiffStat(context.Context, string, uint64) (jigd.Diff, error) {
	return jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "add", Added: 5}, {Path: "b", Op: "modify", Removed: 5}}}, nil
}

func (movido) DiffPath(_ context.Context, _ string, tx any, path string) (jigd.Diff, error) {
	f := jigd.FileDiff{Path: path, Op: "modify"}
	switch {
	case path == "a":
		f.Op, f.Diff = "add", diffDe("--- /dev/null\n+++ b/a\n@@ -0,0 +1,5 @@\n", "+")
	case tx.(uint64) == 2:
		f.Diff = diffDe("--- a/b\n+++ b/b\n@@ -1,6 +1,1 @@\n package b\n", "-")
	default:
		f.Op, f.Diff = "add", diffDe("--- /dev/null\n+++ b/b\n@@ -0,0 +1,6 @@\n+package b\n", "+")
	}
	return jigd.Diff{Files: []jigd.FileDiff{f}}, nil
}

func TestElCodigoMovidoSeSigueHastaQuienLoEscribio(t *testing.T) {
	r := walk(t, movido{}, 2, 1, 5)
	if got := txs(r); !slices.Equal(got, []uint64{2, 1}) || r.Stop != histlineas.StopBorn {
		t.Fatalf("recorrido: %v %s", got, r.Stop)
	}
	m := r.Steps[0].Moved
	if m == nil || *m != (histlineas.Moved{Path: "b", From: 2, To: 6}) || r.Steps[0].Born {
		t.Fatalf("paso del movimiento: %+v %+v", m, r.Steps[0])
	}
	if s := r.Steps[1]; s.Path != "b" || s.From != 2 || s.To != 6 || !s.Born || s.Moved != nil {
		t.Errorf("donde se escribió: %+v", s)
	}
	// Dos líneas cortas coinciden por azar: no se buscan.
	if r := walk(t, movido{}, 2, 4, 5); len(r.Steps) != 1 || r.Steps[0].Moved != nil || !r.Steps[0].Born {
		t.Errorf("tramo corto: %+v", r.Steps)
	}
}
