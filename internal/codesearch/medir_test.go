package codesearch_test

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/dbtest"
)

// syntheticTree arma ~n archivos de código plausible en carpetas anidadas (≈ 3 KB cada uno).
func syntheticTree(n int, seed int64) map[string]string {
	r := rand.New(rand.NewSource(seed))
	words := strings.Fields("servidor cliente petición respuesta contexto error nil string int bool handler manejador usuario proyecto cambio tronco agente archivo lectura escritura índice búsqueda trigrama expresión resultado línea coincidencia")
	files := make(map[string]string, n)
	for i := 0; i < n; i++ {
		dir := fmt.Sprintf("internal/pkg%02d/sub%02d", i%40, (i/40)%10)
		var b strings.Builder
		fmt.Fprintf(&b, "package pkg%02d\n\nimport (\n\t\"context\"\n\t\"fmt\"\n)\n\n", i%40)
		for f := 0; f < 25; f++ {
			name := words[r.Intn(len(words))] + words[r.Intn(len(words))]
			fmt.Fprintf(&b, "// %s hace %s con %s.\nfunc %s%d(ctx context.Context, x %s) (%s, error) {\n\tif x == nil {\n\t\treturn nil, fmt.Errorf(\"%s: %%w\", ErrVacio)\n\t}\n\treturn %s(x), nil\n}\n\n",
				name, words[r.Intn(len(words))], words[r.Intn(len(words))], name, f, words[r.Intn(len(words))], words[r.Intn(len(words))], name, words[r.Intn(len(words))])
		}
		if i%500 == 0 {
			b.WriteString("// TODO(luis): revisar la agujaRara aquí\n")
		}
		files[fmt.Sprintf("%s/f%04d.go", dir, i)] = b.String()
	}
	return files
}

// Medición con un árbol sintético: JIGHUB_MEDIR=2000 go test -run TestMedirArbolSintetico -v ./internal/codesearch/
func TestMedirArbolSintetico(t *testing.T) {
	spec := os.Getenv("JIGHUB_MEDIR")
	if spec == "" {
		t.Skip("sin JIGHUB_MEDIR")
	}
	var n int
	fmt.Sscan(spec, &n)
	pool := dbtest.Pool(t)
	v1 := syntheticTree(n, 1)
	v2 := map[string]string{}
	changed := 0
	for k, v := range v1 {
		v2[k] = v
		if changed < 20 {
			v2[k] = v + "// cambio\n"
			changed++
		}
	}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Files: v1}, {Agent: "ana", Files: v2}}})
	pid := newProject(t, pool)
	ix := &codesearch.Indexer{DB: pool, Jigd: fj.Client}
	ctx := context.Background()
	bytes := 0
	for _, v := range v1 {
		bytes += len(v)
	}
	t.Logf("árbol: %d archivos, %.1f MB", len(v1), float64(bytes)/(1<<20))

	t0 := time.Now()
	s1, err := codesearch.Walk(ctx, fj.Client, "jig", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("recorrer el árbol (tree por carpeta, 8 en paralelo): %v (%d llamadas a tree)", time.Since(t0).Round(time.Millisecond), fj.Calls("tree"))
	t0 = time.Now()
	pr, err := ix.Ensure(ctx, pid, "jig", s1)
	if err != nil || !pr.Done() {
		t.Fatalf("%+v %v", pr, err)
	}
	t.Logf("indexar @1 completo (cat inline por archivo): %v", time.Since(t0).Round(time.Millisecond))
	t0 = time.Now()
	s2, _ := codesearch.Walk(ctx, fj.Client, "jig", 2, nil)
	w2 := time.Since(t0)
	t0 = time.Now()
	pr, err = ix.Ensure(ctx, pid, "jig", s2)
	if err != nil || !pr.Done() {
		t.Fatalf("%+v %v", pr, err)
	}
	t.Logf("pasar a @2 (20 archivos cambiados): recorrer %v + indexar %v", w2.Round(time.Millisecond), time.Since(t0).Round(time.Millisecond))
	t0 = time.Now()
	pr, _ = ix.Ensure(ctx, pid, "jig", s2)
	t.Logf("comprobar un @N ya indexado: %v", time.Since(t0).Round(time.Millisecond))
	if _, err := pool.Exec(ctx, `ANALYZE code_file`); err != nil {
		t.Fatal(err)
	}

	if os.Getenv("JIGHUB_EXPLAIN") != "" {
		hs := s2.Hashes()
		for _, q := range []string{
			`EXPLAIN (ANALYZE, BUFFERS) SELECT hash FROM code_file WHERE project_id = $1 AND hash = ANY($2::text[]) AND content IS NOT NULL AND content LIKE '%agujaRara%'`,
			`EXPLAIN (ANALYZE, BUFFERS) SELECT hash FROM code_file WHERE project_id = $1 AND content LIKE '%agujaRara%'`,
			`EXPLAIN (ANALYZE, BUFFERS) SELECT hash FROM code_file WHERE project_id = $1 AND content ILIKE '%agujarara%'`,
		} {
			var rows []string
			var args []any = []any{pid}
			if strings.Contains(q, "$2") {
				args = append(args, hs)
			}
			r, err := pool.Query(ctx, q, args...)
			if err != nil {
				t.Fatal(err)
			}
			for r.Next() {
				var l string
				r.Scan(&l)
				rows = append(rows, l)
			}
			r.Close()
			t.Logf("%s\n%s", q, strings.Join(rows, "\n"))
		}
	}
	run := func(label string, o codesearch.Options) {
		m, err := codesearch.Compile(o)
		if err != nil {
			t.Fatal(err)
		}
		lit := "sin condición"
		if m.Need != nil {
			lit = fmt.Sprint(m.Need.Literals())
		}
		best := time.Hour
		var res codesearch.Result
		for i := 0; i < 3; i++ {
			t0 := time.Now()
			res, err = codesearch.Search(ctx, pool, codesearch.Request{Project: pid, Files: s2.Files, Matcher: m, Context: 2})
			if err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(t0))
		}
		t.Logf("%-46s preselección %-26s → %4d candidatos, %5d líneas en %4d archivos%s: %v", label, lit, res.Candidates, res.Lines, len(res.Files), map[bool]string{true: " (cortado)", false: ""}[res.Cut], best.Round(100*time.Microsecond))
	}
	run("literal raro «agujaRara»", codesearch.Options{Pattern: "agujaRara", CaseSensitive: true})
	run("literal raro sin mayúsculas", codesearch.Options{Pattern: "agujarara"})
	run("literal muy común «func»", codesearch.Options{Pattern: "func", CaseSensitive: true})
	run("regex con literal `ErrVacio\\)`", codesearch.Options{Pattern: `ErrVacio\)`, Regex: true, CaseSensitive: true})
	run("regex `func \\w+Handler\\(` (pocos)", codesearch.Options{Pattern: `func \w+manejador\d+\(`, Regex: true, CaseSensitive: true})
	run("regex sin literales `\\b\\d{9}\\b` (nadie)", codesearch.Options{Pattern: `\b\d{9}\b`, Regex: true})
	run("regex alternancia `agujaRara|cambio$`", codesearch.Options{Pattern: `agujaRara|// cambio`, Regex: true, CaseSensitive: true})
	run("palabra completa «nil»", codesearch.Options{Pattern: "nil", CaseSensitive: true, Word: true})
}
