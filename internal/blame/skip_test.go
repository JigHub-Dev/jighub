package blame

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

func TestParseIgnore(t *testing.T) {
	got := ParseIgnore([]byte("# formato\n@12\n  34   # prettier\n\nnada\n@0\n@-1\n"))
	if !reflect.DeepEqual(got, map[uint64]bool{12: true, 34: true}) {
		t.Errorf("%v", got)
	}
	var long strings.Builder
	for i := 1; i <= MaxIgnored+2; i++ {
		long.WriteString("@" + strconv.Itoa(i) + "\n")
	}
	if got = ParseIgnore([]byte(long.String())); len(got) != MaxIgnored || got[1] || !got[MaxIgnored+2] {
		t.Errorf("con la lista pasada valen los últimos: %d", len(got))
	}
}

func TestFormatOrigins(t *testing.T) {
	for _, c := range []struct {
		name, old, cur string
		want           []int
	}{
		{"sangría", "a := 1\nb := 2", "\ta := 1\n\tb  :=  2", []int{0, 1}},
		{"partir una línea", "f(a, b)", "f(\n\ta,\n\tb,\n)", []int{0, 0, 0, 0}},
		{"juntar líneas", "x = [\n  one,\n  two,\n]", "x = [one, two]", []int{0}},
		{"comillas y punto y coma", "const a = 'x'", `const a = "x";`, []int{0}},
		{"lo nuevo sigue siendo nuevo", "a = foo(x)\nb = 2", "a = bar(x)\n  b = 2", []int{-1, 1}},
		{"pegar dos palabras no es formato", "return x", "returnx", []int{-1}},
		{"reordenar imports", "import \"a/uno\"\nimport \"b/dos\"", "import \"b/dos\"\nimport \"a/uno\"", []int{1, 0}},
		{"una línea en blanco no es de nadie", "a", "a\n", []int{0, -1}},
	} {
		got, err := formatOrigins(context.Background(), strings.Split(c.old, "\n"), strings.Split(c.cur, "\n"))
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v %v, quería %v", c.name, got, err, c.want)
		}
	}
}

// fakeSkip son las versiones de un archivo por @N, quién escribió cada línea y cómo se llamaba.
type fakeSkip struct {
	text  map[uint64]string
	names map[uint64]string
	blame map[uint64][]uint64
}

func (f fakeSkip) ReadFile(_ context.Context, _ string, tx uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	if f.names[tx] != path {
		return nil, jigd.CatInfo{}, &jigd.Error{Code: "NotFound"}
	}
	return []byte(f.text[tx]), jigd.CatInfo{}, nil
}

func (f fakeSkip) Blame(_ context.Context, _, _ string, tx uint64) (jigd.BlameResult, error) {
	out := jigd.BlameResult{Lines: len(f.blame[tx])}
	for i, t := range f.blame[tx] {
		out.Ranges = append(out.Ranges, jigd.BlameRange{From: i + 1, To: i + 1, Tx: &t, Agent: "agente-" + strconv.FormatUint(t, 10)})
	}
	return out, nil
}

func (f fakeSkip) DiffPath(_ context.Context, _ string, tx any, path string) (jigd.Diff, error) {
	n := tx.(uint64)
	if f.names[n] != path {
		return jigd.Diff{}, nil
	}
	fd := jigd.FileDiff{Path: path, Op: "modify"}
	switch before := f.names[n-1]; {
	case before == "":
		fd.Op = "add"
	case before != path:
		fd.Op, fd.OldPath = "rename", before
	}
	return jigd.Diff{Files: []jigd.FileDiff{fd}}, nil
}

// @1 lo crea, @2 lo formatea y lo renombra, @3 vuelve a formatear y además añade una línea. Las dos están en la lista.
func TestSkipEncadenaCambiosYSigueElRenombre(t *testing.T) {
	src := fakeSkip{
		names: map[uint64]string{1: "viejo.go", 2: "a.go", 3: "a.go"},
		text: map[uint64]string{
			1: "x := f(a, b)\ny := 2\n",
			2: "x := f(a,\n\tb)\ny := 2\n",
			3: "x := f(\n\ta,\n\tb,\n)\ny := 2\nz := 3\n",
		},
		blame: map[uint64][]uint64{1: {1, 1}, 2: {2, 2, 1}},
	}
	in := SkipInput{Path: "a.go", Renamed: []string{"viejo.go"}, Data: []byte(src.text[3]),
		LineTx: []uint64{3, 3, 3, 3, 1, 3}, Ignored: map[uint64]bool{2: true, 3: true}, View: true}
	got, err := Skip(context.Background(), src, "p", in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.LineTx, []uint64{1, 1, 1, 1, 1, 3}) || !reflect.DeepEqual(got.Skipped, []uint64{3, 3, 3, 3, 0, 0}) {
		t.Errorf("líneas %v, saltados %v", got.LineTx, got.Skipped)
	}
	if !reflect.DeepEqual(got.Txs, []uint64{3, 2}) || !reflect.DeepEqual(got.Kept, []uint64{3}) || got.Info[1].Agent != "agente-1" {
		t.Errorf("txs %v, quedan %v, info %+v", got.Txs, got.Kept, got.Info)
	}
}

// Un cambio listado que creó el archivo, o que reescribió lo que decía, no pasa a nadie más.
func TestSkipNoInventaAutor(t *testing.T) {
	src := fakeSkip{
		names: map[uint64]string{1: "a.go", 2: "a.go"},
		text:  map[uint64]string{1: "pagar(cuenta)\n", 2: "borrar(todo)\n"},
		blame: map[uint64][]uint64{1: {1}},
	}
	for _, c := range []struct {
		data string
		tx   uint64
	}{{"borrar(todo)\n", 2}, {"pagar(cuenta)\n", 1}} {
		got, err := Skip(context.Background(), src, "p", SkipInput{Path: "a.go", Data: []byte(c.data), LineTx: []uint64{c.tx}, Ignored: map[uint64]bool{c.tx: true}})
		if err != nil || got.LineTx[0] != c.tx || got.Skipped[0] != 0 || len(got.Txs) != 0 || len(got.Kept) != 1 {
			t.Errorf("@%d: %+v %v", c.tx, got, err)
		}
	}
}
