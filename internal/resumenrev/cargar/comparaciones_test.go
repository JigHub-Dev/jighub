package cargar

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/comparar"
	"jighub/internal/jigd"
	"jighub/internal/resumenrev"
	"jighub/internal/store"
)

// jigTroncos tiene los archivos de cada tronco ("" es principal).
type jigTroncos struct {
	jigFalso
	trunks map[string]map[string]string
	spec   *string
}

func (j jigTroncos) ReadFile(ctx context.Context, _ string, _ uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	s, ok := j.trunks[jigd.TrunkOf(ctx)][path]
	if !ok {
		return nil, jigd.CatInfo{}, &jigd.Error{Code: "NotFound"}
	}
	return []byte(s), jigd.CatInfo{Size: int64(len(s))}, nil
}

func (j jigTroncos) StatHead(_ context.Context, _ string, tx any, _ string, _ int) (jigd.Diff, error) {
	*j.spec, _ = tx.(string)
	return j.diff, nil
}

func (j jigTroncos) DiffAll(context.Context, string, any) (jigd.Diff, error) { return j.diff, nil }

// Entre troncos cada lado se lee del suyo, los responsables son los de from y las zonas solo se saben si to es de principal.
func TestEntreTroncos(t *testing.T) {
	spec := ""
	jd := jigTroncos{
		jigFalso: jigFalso{diff: jigd.Diff{Files: []jigd.FileDiff{{Path: "a.go", Op: "modify", Added: 1, Removed: 1}}}},
		trunks: map[string]map[string]string{
			"v1": {"a.go": "package a\n\nfunc F() {}\n", "CODEOWNERS": "* @ana\n"},
			"":   {"a.go": "package a\n\nfunc F() { _ = 1 }\n", "CODEOWNERS": "* @eva\n"},
		},
		spec: &spec,
	}
	got, err := Cross(context.Background(), jd, "p", Point{Trunk: "v1", Tx: 7}, Point{Tx: 3})
	if err != nil {
		t.Fatal(err)
	}
	if spec != "v1@7..principal@3" || got.From != 7 || got.To != 3 || got.FromTrunk != "v1" || got.ToTrunk != "principal" {
		t.Errorf("de qué es: %q %+v", spec, got)
	}
	f := got.Files[0]
	if len(f.Definitions) != 1 || f.Definitions[0].What != resumenrev.DefChanged || !slices.Equal(f.Owners, []string{"ana"}) {
		t.Errorf("archivo: %+v", f)
	}
	back, err := Cross(context.Background(), jd, "p", Point{Tx: 3}, Point{Trunk: "v1", Tx: 7})
	if err != nil || back.ZonesUnknown == "" {
		t.Errorf("hacia un tronco de versión no se saben las zonas: %+v %v", back, err)
	}
}

// jigProyectos tiene los archivos de cada proyecto.
type jigProyectos struct {
	jigFalso
	projects map[string]map[string]string
}

func (j jigProyectos) ReadFile(_ context.Context, project string, _ uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	s, ok := j.projects[project][path]
	if !ok {
		return nil, jigd.CatInfo{}, &jigd.Error{Code: "NotFound"}
	}
	return []byte(s), jigd.CatInfo{Size: int64(len(s))}, nil
}

func (j jigProyectos) Cat(_ context.Context, project string, _ uint64, path string) (jigd.CatInfo, error) {
	s, ok := j.projects[project][path]
	if !ok {
		return jigd.CatInfo{}, &jigd.Error{Code: "NotFound"}
	}
	return jigd.CatInfo{Path: path, Kind: "file", Size: int64(len(s)), Hash: s}, nil
}

func (j jigProyectos) Log(context.Context, string, uint64, uint64, int) (jigd.LogResult, error) {
	return jigd.LogResult{}, nil
}

func (j jigProyectos) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	return jigd.TrunksResult{}, nil
}

func (j jigProyectos) TreePage(context.Context, string, uint64, string, int, string) (jigd.Tree, error) {
	return jigd.Tree{}, nil
}

// Entre proyectos las líneas se cuentan al leer, los responsables son los del original y una prueba tocada cuenta como tal.
func TestEntreProyectos(t *testing.T) {
	jd := jigProyectos{projects: map[string]map[string]string{
		"base": {"a.go": "package a\n\nfunc F() {}\n", "a_test.go": "package a\n", "CODEOWNERS": "* @ana\n"},
		"head": {"a.go": "package a\n\nfunc F() { _ = 1 }\n", "a_test.go": "package a\n\nfunc TestF() {}\n", "CODEOWNERS": "* @eva\n"},
	}}
	side := func(name string) comparar.Side {
		return comparar.Side{Tx: 2, Target: comparar.Target{Org: store.Organization{Slug: "o"},
			Project: store.Project{ID: uuid.New(), Slug: name, JigdProject: name}}}
	}
	res := comparar.Result{Truncated: []string{"recorte del recorrido"}, Files: []comparar.Change{
		{Path: "a.go", Op: comparar.OpModify},
		{Path: "a_test.go", Op: comparar.OpModify},
		{Path: "b.go", OldPath: "c.go", Op: comparar.OpRename},
	}}
	got, err := Projects(context.Background(), jd, comparar.Pair{Base: side("base"), Head: side("head")}, res)
	if err != nil {
		t.Fatal(err)
	}
	if got.Project != "o/head" || got.With != "o/base" || got.From != 2 || got.To != 2 || got.Added == 0 {
		t.Errorf("de qué es: %+v", got)
	}
	if !slices.Equal(got.Truncated, []string{"recorte del recorrido"}) {
		t.Errorf("todo lo leído está contado: %q", got.Truncated)
	}
	f := got.Files[0]
	if len(f.Definitions) != 1 || f.Definitions[0].What != resumenrev.DefChanged || !slices.Equal(f.Owners, []string{"ana"}) {
		t.Errorf("archivo: %+v", f)
	}
	if slices.Contains(f.Risks, resumenrev.RiskNoTests) {
		t.Errorf("la prueba se tocó: %v", f.Risks)
	}
}

// Lo que no se llega a leer se dice, cuenta como cambiado y sus líneas no se dan por contadas.
func TestEntreProyectosSinPoderLeer(t *testing.T) {
	jd := jigProyectos{projects: map[string]map[string]string{"base": {}, "head": {}}}
	side := comparar.Side{Tx: 1, Target: comparar.Target{Project: store.Project{JigdProject: "base"}}}
	res := comparar.Result{Files: []comparar.Change{{Path: "a.go", Op: comparar.OpModify}}}
	got, err := Projects(context.Background(), jd, comparar.Pair{Base: side, Head: side}, res)
	if err != nil {
		t.Fatal(err)
	}
	f := got.Files[0]
	if !slices.Contains(f.Risks, resumenrev.RiskUnread) || !slices.Contains(f.Risks, resumenrev.RiskNoTests) {
		t.Errorf("señales: %v", f.Risks)
	}
	if len(got.Truncated) != 1 || !strings.Contains(got.Truncated[0], "1 archivo(s)") {
		t.Errorf("lo que falta: %q", got.Truncated)
	}
}
