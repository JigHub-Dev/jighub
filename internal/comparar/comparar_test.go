package comparar_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/comparar"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

type file struct {
	text   string
	lastTx uint64
}

// repos es un jig de memoria: proyecto → ruta → archivo, sin historia (cada @N ve lo mismo).
type repos struct {
	files  map[string]map[string]file
	listed []string // «proyecto:carpeta» de cada `tree`
	read   int
}

func (r *repos) Log(context.Context, string, uint64, uint64, int) (jigd.LogResult, error) {
	return jigd.LogResult{Tip: 9}, nil
}

func (r *repos) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	return jigd.TrunksResult{Trunks: []jigd.TrunkInfo{{Name: jigd.Principal, Tip: 9}, {Name: "v1", Tip: 4}}}, nil
}

func (r *repos) TreePage(_ context.Context, project string, _ uint64, dir string, _ int, _ string) (jigd.Tree, error) {
	r.listed = append(r.listed, project+":"+dir)
	byName := map[string]jigd.TreeEntry{}
	for p, f := range r.files[project] {
		rest := p
		if dir != "" {
			var ok bool
			if rest, ok = strings.CutPrefix(p, dir+"/"); !ok {
				continue
			}
		}
		name, _, sub := strings.Cut(rest, "/")
		e := byName[name]
		e.Name = name
		if sub {
			e.Kind, e.Files, e.Size, e.LastTx = "dir", e.Files+1, e.Size+int64(len(f.text)), max(e.LastTx, f.lastTx)
		} else {
			hash := f.text
			e.Kind, e.Size, e.Hash, e.LastTx, e.Mode = "file", int64(len(f.text)), &hash, f.lastTx, "100644"
		}
		byName[name] = e
	}
	var out jigd.Tree
	for _, e := range byName {
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}

func (r *repos) Cat(_ context.Context, project string, _ uint64, path string) (jigd.CatInfo, error) {
	f, ok := r.files[project][path]
	if !ok {
		return jigd.CatInfo{}, &jigd.Error{Code: "NotFound"}
	}
	return jigd.CatInfo{Path: path, Kind: "file", Size: int64(len(f.text)), Hash: f.text}, nil
}

func (r *repos) ReadFile(_ context.Context, project string, _ uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	r.read++
	return []byte(r.files[project][path].text), jigd.CatInfo{}, nil
}

func target(name string) comparar.Target {
	return comparar.Target{Org: store.Organization{Slug: "o"}, Project: store.Project{ID: uuid.New(), Slug: name, JigdProject: name}}
}

func pair(base, head comparar.Target) comparar.Pair {
	return comparar.Pair{Base: comparar.Side{Target: base, Tx: 9}, Head: comparar.Side{Target: head, Tx: 9}}
}

func names(files []comparar.Change) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Op+" "+f.Path)
	}
	return out
}

func TestCompararAnadidosQuitadosCambiados(t *testing.T) {
	r := &repos{files: map[string]map[string]file{
		"base": {"igual": {"a", 1}, "cambia": {"b", 1}, "solo-base": {"c", 1}, "d/viejo": {"d", 1}},
		"head": {"igual": {"a", 1}, "cambia": {"B", 2}, "solo-head": {"e", 2}, "n/nuevo": {"f", 2}},
	}}
	res, err := comparar.Walk(context.Background(), r, pair(target("base"), target("head")))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"modify cambia", "delete d/viejo", "add n/nuevo", "delete solo-base", "add solo-head"}
	if got := names(res.Files); !slices.Equal(got, want) {
		t.Fatalf("archivos %q, quiero %q", got, want)
	}
	if res.Added != 2 || res.Removed != 2 || res.Modified != 1 || len(res.Truncated) != 0 {
		t.Fatalf("cifras: %+v", res)
	}
	if r.read != 0 {
		t.Fatal("la lista no lee contenidos")
	}
}

func TestCompararDerivadoNoAbreLoQueNadieToco(t *testing.T) {
	files := func(extra file) map[string]file { return map[string]file{"lib/a": {"a", 3}, "app/b": extra} }
	r := &repos{files: map[string]map[string]file{"base": files(file{"b", 3}), "head": files(file{"B", 7})}}
	base, head := target("base"), target("head")
	cut := int64(5)
	head.Project.OriginProjectID, head.Project.OriginTx = &base.Project.ID, &cut
	res, err := comparar.Walk(context.Background(), r, pair(base, head))
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Files); !slices.Equal(got, []string{"modify app/b"}) {
		t.Fatalf("archivos %q", got)
	}
	if slices.Contains(r.listed, "base:lib") || slices.Contains(r.listed, "head:lib") {
		t.Fatalf("lib no cambió desde antes del corte: %q", r.listed)
	}
}

func TestCompararTopeDeArchivosSeDice(t *testing.T) {
	head := map[string]file{}
	for i := range comparar.MaxFiles + 5 {
		head[uuid.NewSHA1(uuid.Nil, []byte{byte(i), byte(i >> 8)}).String()] = file{"x", 1}
	}
	r := &repos{files: map[string]map[string]file{"base": {}, "head": head}}
	res, err := comparar.Walk(context.Background(), r, pair(target("base"), target("head")))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != comparar.MaxFiles || len(res.Truncated) == 0 {
		t.Fatalf("%d archivos, recorte %q", len(res.Files), res.Truncated)
	}
}

func TestCompararArchivoTapaClaves(t *testing.T) {
	// Se arma en partes para que el propio archivo no lleve nada con forma de clave.
	key := "ghp_" + strings.Repeat("a1B2c3", 6)
	r := &repos{files: map[string]map[string]file{
		"base": {"c.env": {"x=1\n", 1}, "bin": {"a\x00", 1}},
		"head": {"c.env": {"x=1\nTOKEN=" + key + "\n", 2}, "bin": {"b\x00", 2}},
	}}
	p := pair(target("base"), target("head"))
	d, _, err := comparar.DiffFile(context.Background(), r, p, "c.env")
	if err != nil {
		t.Fatal(err)
	}
	if d.Op != comparar.OpModify || strings.Contains(d.Diff, key) || !strings.Contains(d.Diff, "TOKEN") {
		t.Fatalf("la clave tiene que ir tapada: %+v", d.Op)
	}
	if d, _, err = comparar.DiffFile(context.Background(), r, p, "bin"); err != nil || !d.Binary || d.Diff != "" {
		t.Fatalf("binario: %v %+v", err, d)
	}
	if _, _, err = comparar.DiffFile(context.Background(), r, p, "no-esta"); !errors.Is(err, comparar.ErrNoFile) {
		t.Fatalf("ruta que no está: %v", err)
	}
}

func TestCompararArchivoMovido(t *testing.T) {
	r := &repos{files: map[string]map[string]file{
		"base": {"viejo/a": {"uno", 1}, "x1": {"rep", 1}, "x2": {"rep", 1}},
		"head": {"nuevo/a": {"uno", 2}, "y1": {"rep", 2}},
	}}
	p := pair(target("base"), target("head"))
	res, err := comparar.Walk(context.Background(), r, p)
	if err != nil {
		t.Fatal(err)
	}
	// «rep» estaba en dos rutas: no se adivina de cuál vino.
	want := []string{"rename nuevo/a", "delete x1", "delete x2", "add y1"}
	if got := names(res.Files); !slices.Equal(got, want) {
		t.Fatalf("archivos %q, quiero %q", got, want)
	}
	if res.Files[0].OldPath != "viejo/a" || res.Renamed != 1 || res.Added != 1 || res.Removed != 2 {
		t.Fatalf("movido: %+v", res)
	}
	diffs, err := comparar.Diffs(context.Background(), r, p, res.Files[:1])
	if err != nil || diffs[0].OldPath != "viejo/a" || diffs[0].Diff != "" || r.read != 0 {
		t.Fatalf("un movido no se lee: %v %+v", err, diffs)
	}
}
