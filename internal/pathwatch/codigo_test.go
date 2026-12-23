package pathwatch

import (
	"context"
	"strconv"
	"testing"

	"jighub/internal/jigd"
)

// fakeJig es un jig con contenidos, diffs y estadísticas escritos a mano, por «@N ruta».
type fakeJig struct {
	files map[string]string
	diffs map[string]string
	stats map[uint64][]jigd.FileDiff
}

func key(tx uint64, path string) string { return "@" + strconv.FormatUint(tx, 10) + " " + path }

func (f fakeJig) ReadFile(_ context.Context, _ string, tx uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	data, ok := f.files[key(tx, path)]
	if !ok {
		return nil, jigd.CatInfo{}, &jigd.Error{Code: "NotFound"}
	}
	return []byte(data), jigd.CatInfo{}, nil
}

func (f fakeJig) DiffPath(_ context.Context, _ string, tx any, path string) (jigd.Diff, error) {
	return jigd.Diff{Files: []jigd.FileDiff{{Path: path, Op: "modify", Diff: f.diffs[key(tx.(uint64), path)]}}}, nil
}

func (f fakeJig) DiffStat(_ context.Context, _ string, tx uint64) (jigd.Diff, error) {
	return jigd.Diff{Files: f.stats[tx]}, nil
}

const suma = "func Suma(importes []int) (total int) {\n\tfor _, i := range importes {\n\t\ttotal += i\n\t}\n\treturn total\n}\n"

func TestLaFuncionSeSigue(t *testing.T) {
	ctx := context.Background()
	before := "package a\n\n" + suma
	at, err := locate([]byte(before), CodeSpec{Path: "a.go", Symbol: "Suma"})
	if err != nil || at.From != 3 || at.To != 8 {
		t.Fatalf("localizar: %+v %v", at, err)
	}
	src := fakeJig{files: map[string]string{
		key(1, "a.go"): before,
		key(2, "a.go"): "package a\n\n// nuevo\n" + suma,
		key(3, "a.go"): "package a\n\n// nuevo\nfunc Suma(importes []int) int { return 0 }\n",
		key(4, "a.go"): "package a\n",
		key(4, "b.go"): "package a\n\nfunc Suma(importes []int) int { return 0 }\n",
		key(5, "b.go"): "package a\n",
	}, stats: map[uint64][]jigd.FileDiff{4: {{Path: "b.go", Op: "add", Added: 3}}}}
	for _, c := range []struct {
		tx   uint64
		want fate
		path string
		from int
	}{{2, fateSame, "a.go", 4}, {3, fateChanged, "a.go", 4}, {4, fateMoved, "b.go", 3}, {5, fateLost, "b.go", 3}} {
		next, got, err := step(ctx, src, "p", c.tx, at)
		if err != nil || got != c.want || next.Path != c.path || next.From != c.from {
			t.Fatalf("@%d: %+v destino %d %v", c.tx, next, got, err)
		}
		at = next
	}
	if !at.Lost {
		t.Fatal("al perderse pasa a seguir el archivo")
	}
}

func TestLasLineasSeSiguen(t *testing.T) {
	ctx := context.Background()
	src := fakeJig{files: map[string]string{
		key(1, "a.txt"): "uno\ndos la frase que se sigue\ntres\n",
		key(2, "a.txt"): "cero\nuno\ndos la frase que se sigue\ntres\n",
		key(3, "a.txt"): "cero\nuno\ndos otra frase distinta\ntres\n",
		key(4, "a.txt"): "cero\nuno\ntres\n",
	}, diffs: map[string]string{
		key(2, "a.txt"): "@@ -0,0 +1 @@\n+cero\n",
		key(3, "a.txt"): "@@ -3 +3 @@\n-dos la frase que se sigue\n+dos otra frase distinta\n",
		key(4, "a.txt"): "@@ -3 +2,0 @@\n-dos otra frase distinta\n",
	}}
	at := mark{Path: "a.txt", From: 2, To: 2}
	for _, c := range []struct {
		tx   uint64
		want fate
		from int
	}{{2, fateSame, 3}, {3, fateChanged, 3}, {4, fateLost, 3}} {
		next, got, err := step(ctx, src, "p", c.tx, at)
		if err != nil || got != c.want || next.From != c.from {
			t.Fatalf("@%d: %+v destino %d %v", c.tx, next, got, err)
		}
		at = next
	}
}

func TestLoPedidoSeValida(t *testing.T) {
	data := []byte("package a\n\n" + suma)
	for name, c := range map[string]struct {
		in   CodeSpec
		want error
	}{
		"sin nada":        {CodeSpec{Path: "a.go"}, ErrSpec},
		"fuera":           {CodeSpec{Path: "a.go", From: 3, To: 90}, ErrNotThere},
		"al revés":        {CodeSpec{Path: "a.go", From: 4, To: 3}, ErrSpec},
		"no está":         {CodeSpec{Path: "a.go", Symbol: "Resta"}, ErrNotThere},
		"sin analizador":  {CodeSpec{Path: "a.txt", Symbol: "Suma"}, ErrAnalyze},
		"una sola línea":  {CodeSpec{Path: "a.go", From: 3}, nil},
		"nombre correcto": {CodeSpec{Path: "a.go", Symbol: "Suma"}, nil},
	} {
		if _, err := locate(data, c.in); err != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
}
