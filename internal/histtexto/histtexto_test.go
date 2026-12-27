package histtexto

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/claves"
	"jighub/internal/jigd"
)

type fake struct {
	txs   []uint64 // del más nuevo al más viejo
	paths map[uint64][]string
	diffs map[uint64][]jigd.FileDiff
	files map[string]string // «@N ruta», para lo que lee el archivo entero
}

func (f fake) ReadFile(_ context.Context, _ string, tx uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	return []byte(f.files[fmt.Sprintf("%d %s", tx, path)]), jigd.CatInfo{}, nil
}

func (f fake) LogQuery(_ context.Context, _ string, q jigd.LogQuery) (jigd.LogPage, error) {
	var out jigd.LogPage
	for _, tx := range f.txs {
		if tx > q.To {
			continue
		}
		if q.Path != "" {
			found := false
			for _, p := range f.paths[tx] {
				found = found || p == q.Path
			}
			if !found {
				continue
			}
		}
		out.Records = append(out.Records, jigd.Record{Tx: tx})
	}
	return out, nil
}

func (f fake) DiffPage(_ context.Context, _ string, tx uint64, path string, _ int) (jigd.Diff, error) {
	var d jigd.Diff
	for _, file := range f.diffs[tx] {
		if path == "" || file.Path == path || strings.HasPrefix(file.Path, path+"/") {
			d.Files = append(d.Files, file)
		}
	}
	return d, nil
}

func diff(path, op, body string) jigd.FileDiff { return jigd.FileDiff{Path: path, Op: op, Diff: body} }

func TestWalkFindsWhoAddedAndRemoved(t *testing.T) {
	f := fake{txs: []uint64{4, 3, 2, 1}, diffs: map[uint64][]jigd.FileDiff{
		4: {diff("a.go", "modify", "@@ -1 +1 @@\n-x := comprobar(u)\n+x := 1\n")},
		// Editar la línea sin tocar el texto no cuenta.
		3: {diff("a.go", "modify", "@@ -1 +1 @@\n-y := comprobar(u)\n+x := comprobar(u)\n")},
		2: {diff("a.go", "modify", "@@ -1 +0,0 @@\n-comprobar(u)\n"), diff("b/c.go", "add", "@@ -0,0 +1 @@\n+comprobar(u)\n")},
		1: {diff("a.go", "add", "@@ -0,0 +1 @@\n+comprobar(u)\n")},
	}}
	res, err := Walk(context.Background(), f, "p", Query{Text: "comprobar", Tx: 4})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range res.Hits {
		got = append(got, string(h.Kind()))
	}
	if strings.Join(got, " ") != "removed moved added" || res.Looked != 4 || res.Stop != StopStart {
		t.Fatalf("%v %d %s", got, res.Looked, res.Stop)
	}
	if l := res.Hits[0].Files[0].Lines[0]; l.Before() != "x := " || l.Match() != "comprobar" || l.After() != "(u)" {
		t.Errorf("%+v", l)
	}
	// En una carpeta solo cuenta lo suyo: lo que entró desde fuera es un añadido.
	res, _ = Walk(context.Background(), f, "p", Query{Text: "comprobar", Path: "b", Tx: 4})
	if len(res.Hits) != 1 || res.Hits[0].Kind() != Added || res.Hits[0].Record.Tx != 2 {
		t.Errorf("carpeta: %+v", res.Hits)
	}
}

func TestWalkFollowsAFileThroughRenames(t *testing.T) {
	ren := diff("nuevo.go", "rename", "@@ -1 +1 @@\n-uno\n+dos\n")
	ren.OldPath = "viejo.go"
	f := fake{txs: []uint64{2, 1}, paths: map[uint64][]string{2: {"nuevo.go"}, 1: {"viejo.go"}}, diffs: map[uint64][]jigd.FileDiff{
		2: {ren},
		1: {diff("viejo.go", "add", "@@ -0,0 +1 @@\n+uno\n")},
	}}
	res, err := Walk(context.Background(), f, "p", Query{Text: "uno", Path: "nuevo.go", File: true, Tx: 2})
	if err != nil || len(res.Hits) != 2 || res.Hits[0].Kind() != Removed || res.Hits[1].Kind() != Added {
		t.Fatalf("%v %+v", err, res.Hits)
	}
}

// Buscar una clave reconocida no dice si está: se cuenta sobre lo tapado.
func TestWalkDoesNotConfirmSecrets(t *testing.T) {
	key := "ghp_" + strings.Repeat("a1B2c3D4", 5)[:36]
	if out, _ := claves.RedactFile(key); out == key {
		t.Fatal("las reglas ya no reconocen la clave de la prueba")
	}
	f := fake{txs: []uint64{1}, diffs: map[uint64][]jigd.FileDiff{1: {diff("a.env", "add", "@@ -0,0 +1 @@\n+TOKEN="+key+"\n")}}}
	for _, q := range []string{key, key[:20], key[10:30]} {
		res, err := Walk(context.Background(), f, "p", Query{Text: q, Tx: 1})
		if err != nil || len(res.Hits) != 0 {
			t.Errorf("%d letras de la clave: %v %d", len(q), err, len(res.Hits))
		}
	}
	res, _ := Walk(context.Background(), f, "p", Query{Text: "TOKEN=", Tx: 1})
	if len(res.Hits) != 1 || strings.Contains(res.Hits[0].Files[0].Lines[0].Text, key) {
		t.Errorf("la línea sale tapada: %+v", res.Hits)
	}
}

func TestWalkStopsAndSaysWhatItDidNotRead(t *testing.T) {
	f := fake{diffs: map[uint64][]jigd.FileDiff{}}
	for tx := uint64(MaxLooked + 5); tx > 0; tx-- {
		f.txs = append(f.txs, tx)
	}
	f.diffs[MaxLooked+5] = []jigd.FileDiff{{Path: "g.sql", Op: "modify", Added: 9000, Note: "x", NoteCode: jigd.NoteTooLarge}}
	res, err := Walk(context.Background(), f, "p", Query{Text: "algo", Tx: MaxLooked + 5})
	if err != nil || res.Stop != StopMore || res.Looked != MaxLooked || res.NextTx != 5 || len(res.Unread) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	for _, bad := range []string{"", "ab", "  a  ", "a\nb", strings.Repeat("x", MaxBytes+1)} {
		if Check(bad) == nil {
			t.Errorf("%q no se busca", bad)
		}
	}
}

// paginas es el fake con las páginas de historia escritas: las de cursores van vacías y anuncian más; después, el historial.
type paginas struct {
	fake
	cursores []uint64
	calls    *int
}

func (p paginas) LogQuery(ctx context.Context, project string, q jigd.LogQuery) (jigd.LogPage, error) {
	if *p.calls++; *p.calls <= len(p.cursores) {
		next := p.cursores[*p.calls-1]
		return jigd.LogPage{More: true, NextBefore: &next}, nil
	}
	return p.fake.LogQuery(ctx, project, q)
}

// Una página vacía que anuncia más no es el final: se sigue por su cursor, con tope, y si no avanza se dice.
func TestWalkPaginaVacia(t *testing.T) {
	base := fake{txs: []uint64{4}, diffs: map[uint64][]jigd.FileDiff{4: {diff("a.go", "modify", "@@ -1 +1 @@\n-x := 1\n+x := comprobar(u)\n")}}}
	walk := func(cursores ...uint64) (Result, int, error) {
		calls := 0
		res, err := Walk(context.Background(), paginas{base, cursores, &calls}, "p", Query{Text: "comprobar", Tx: 100})
		return res, calls, err
	}
	res, _, err := walk(50)
	if err != nil || len(res.Hits) != 1 || res.Stop != StopStart {
		t.Errorf("tras la vacía: %d aciertos, %q, %v", len(res.Hits), res.Stop, err)
	}
	var muchas []uint64
	for tx := uint64(99); tx > 50; tx-- {
		muchas = append(muchas, tx)
	}
	res, calls, err := walk(muchas...)
	if err != nil || res.Stop != StopMore || calls != 10 || res.NextTx != 89 {
		t.Errorf("tope: %q desde @%d, %d llamadas, %v", res.Stop, res.NextTx, calls, err)
	}
	if _, calls, err := walk(50, 50, 50); err == nil || !strings.Contains(err.Error(), "no avanza") || calls != 2 {
		t.Errorf("atascado: %d llamadas, %v", calls, err)
	}
}
