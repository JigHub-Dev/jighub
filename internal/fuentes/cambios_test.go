package fuentes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/blame"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

func TestQuienEscribioElTramo(t *testing.T) {
	lines := []uint64{1, 5, 1, 1, 9, 9}
	got := lineWriters(lines, 2, 5)
	want := []hit{{9, EscribioLineas, 5, 5}, {5, EscribioLineas, 2, 2}, {1, EscribioLineas, 3, 4}}
	if !slices.Equal(got, want) {
		t.Fatalf("tramo: %+v", got)
	}
	if got := lineWriters(lines, 0, 0); len(got) != 3 || got[0] != (hit{tx: 9, relation: EscribioLineas}) {
		t.Fatalf("archivo entero, sin tramo: %+v", got)
	}
}

func TestFuentesDeUnCambio(t *testing.T) {
	human := "Ana <ana@example.com>"
	show := jigd.Show{Record: jigd.Record{Tx: 7, Agent: "claude", Human: &human, Motive: "Título\n\nPorque bea@example.com lo pidió", TimeUnixMs: 1000}}
	notes := jigNotes([]json.RawMessage{json.RawMessage(`{"agent":"codex","text":"ojo"}`)})
	got := changeSources(hit{tx: 7, relation: EscribioLineas, from: 2, to: 3}, show, notes, changeURL("acme", "tienda", "", 7))
	if len(got) != 2 || got[0].Clase != Cambio || got[1].Clase != Nota || got[1].Texto != "codex: ojo" {
		t.Fatalf("cambio y nota: %+v", got)
	}
	f := got[0]
	if f.Ref != "@7" || f.Titulo != "Título" || f.Autor != "claude (Ana)" || f.URL != "/acme/tienda/cambio/7" || f.From != 2 || f.To != 3 {
		t.Fatalf("cambio: %+v", f)
	}
	if !strings.HasPrefix(f.Texto, "Porque ") || strings.Contains(f.Texto, "@example.com") {
		t.Fatalf("texto sin correos: %q", f.Texto)
	}
	if u := changeURL("acme", "tienda", "version/1", 7); !strings.HasPrefix(u, "/acme/tienda/comparar/") || !strings.HasSuffix(u, "@6..7") {
		t.Errorf("otro tronco: %s", u)
	}
}

// De lo subido desde git, la fuente es de quien escribió la confirmación, no de quien la subió.
func TestLaFuenteDeLoSubidoDesdeGitEsDelAutorDeGit(t *testing.T) {
	sha := "b435f64510a032528c42fc1cfc4eca15a4474a1b"
	show := jigd.Show{Record: jigd.Record{Tx: 3, Agent: "nora", Task: jigd.UploadTask, Kind: jigd.Kind{Type: "land"}, OriginCommit: &sha,
		Claimed: &jigd.Claimed{Author: "Ana Pérez <ana@example.com>"}, Motive: "Portada", TimeUnixMs: 1000}}
	got := changeSources(hit{tx: 3, relation: EscribioLineas}, show, nil, changeURL("acme", "tienda", "", 3))
	if len(got) != 1 || got[0].Autor != "Ana Pérez" {
		t.Fatalf("%+v", got)
	}
}

// copiasDeRevision contesta qué revisiones se copiaron a notas de jig.
type copiasDeRevision struct {
	store.Querier
	rows []store.ReviewCopiesRow
}

func (q copiasDeRevision) ReviewCopies(context.Context, store.ReviewCopiesParams) ([]store.ReviewCopiesRow, error) {
	return q.rows, nil
}

// La copia de una revisión no sale, se reconozca por el id de la nota o por el enlace; las demás notas sí.
func TestLasCopiasDeRevisionNoSalen(t *testing.T) {
	linked, byID := uuid.New(), "N1"
	show := jigd.Show{Record: jigd.Record{Tx: 7, Agent: "claude", Motive: "m"}, PostNotes: []json.RawMessage{
		json.RawMessage(`{"id":"N1","agent":"ana","text":"copia por id"}`),
		json.RawMessage(`{"id":"N2","agent":"ana","text":"Visto bueno: https://x/cambio/7/revision#rev-` + linked.String() + `"}`),
		json.RawMessage(`{"id":"N3","agent":"codex","text":"nota de verdad"}`),
	}}
	s := &Service{Q: copiasDeRevision{rows: []store.ReviewCopiesRow{
		{ID: uuid.New(), ReviewerName: "ana", State: "ok", JigNoteID: &byID},
		{ID: linked, ReviewerName: "ana", State: "ok"},
	}}}
	got, err := s.sourcesOf(context.Background(), Consulta{}, hit{tx: 7}, show)
	if err != nil || len(got) != 2 || got[1].Texto != "codex: nota de verdad" {
		t.Fatalf("notas: %v %+v", err, got)
	}
}

// Quien solo reformateó una línea de la lista no es quien la escribió.
func TestLaAutoriaSaltaLoDeSoloFormato(t *testing.T) {
	v1, v2 := "x = suma(a,b)\n", "x = suma(a, b)\n"
	list := map[string]string{"a.py": v2, blame.IgnoreFile: "@2\n"}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "p", Versions: []fakejigd.Version{{Files: map[string]string{"a.py": v1}}, {Files: list}},
		Answer: func(op string, args map[string]any) (any, *jigd.Error, bool) {
			switch op {
			case "blame": // jig da cada línea al @N que la dejó así
				tx := 2
				if n, ok := args["tx"].(float64); ok {
					tx = int(n)
				}
				return map[string]any{"tx": tx, "lines": 1, "ranges": []any{map[string]any{"from": 1, "to": 1, "tx": tx}}}, nil, true
			case "diff":
				return map[string]any{"files": []any{map[string]any{"path": "a.py", "op": "modify"}}}, nil, true
			}
			return nil, nil, false
		}})
	s := &Service{JD: fj.Client}
	c := Consulta{Project: store.Project{JigdProject: "p"}, Objetivo: Objetivo{Path: "a.py", From: 1, To: 1, Tx: 2}}
	got, cut, err := s.writers(context.Background(), c)
	if err != nil || cut || !slices.Equal(got, []hit{{1, EscribioLineas, 1, 1}}) {
		t.Fatalf("autoría: %v %v %+v", err, cut, got)
	}
}

// Contra el jigd de verdad (sin base): la función se convierte en líneas, salen quienes las escribieron antes y después de un
// renombre, y lo que no está se distingue.
func TestPorqueContraJigd(t *testing.T) {
	jd := jigdtest.Start(t)
	body := "package a\n\nfunc suma() int {\n\ttotal := 0\n\treturn total\n}\n\nvar fuera = 1\n"
	p := jd.NewProject(map[string]string{"a.go": body})
	body = strings.Replace(body, "total := 0", "total := 1", 1)
	inside := jd.Land(p, "", "empieza en uno", map[string]string{"a.go": body})
	body = strings.Replace(body, "fuera = 1", "fuera = 2", 1)
	outside := jd.Land(p, "", "cambia lo de fuera", map[string]string{"a.go": body})
	jd.Call("land", map[string]any{"project": p, "motive": "renombra", "task": "renombra", "agent": "jigdtest",
		"files": []map[string]any{{"path": "a.go", "delete": true}, {"path": "b.go", "content": body}}})

	s := &Service{JD: jigd.New(jd.Socket), Symbols: &symbols.Service{}}
	ask := Peticion{Project: store.Project{JigdProject: p}, Org: "acme", Slug: "uno", Path: "b.go", Symbol: "suma"}
	c, err := s.resolve(context.Background(), ask)
	if err != nil {
		t.Fatal(err)
	}
	if c.Objetivo.From != 3 || c.Objetivo.To != 6 || c.Objetivo.Tx <= outside || !slices.Contains(c.Former, "a.go") {
		t.Fatalf("resuelto: %+v %v", c.Objetivo, c.Former)
	}
	got, err := s.findChanges(context.Background(), c, nil)
	if err != nil && !errors.Is(err, ErrParcial) {
		t.Fatal(err)
	}
	wrote := map[string]bool{}
	for _, f := range got {
		wrote[f.Ref] = wrote[f.Ref] || f.Relacion == EscribioLineas
	}
	if !wrote[fmt.Sprintf("@%d", inside)] || wrote[fmt.Sprintf("@%d", outside)] {
		t.Fatalf("quién escribió la función: %+v", got)
	}
	ask.Symbol = "resta"
	if _, err := s.resolve(context.Background(), ask); !errors.Is(err, ErrSimbolo) {
		t.Errorf("símbolo que no está: %v", err)
	}
	ask.Symbol, ask.Path = "", "no.go"
	if _, err := s.resolve(context.Background(), ask); !jigd.IsNotFound(err) {
		t.Errorf("archivo que no está: %v", err)
	}
}

// Con base: en principal los últimos cambios salen del índice, también los del nombre de antes, y no pasan del @N que se mira.
func TestRecientesDelIndice(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	project, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "uno", Name: "uno", JigdProject: "uno", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	for tx, path := range map[int64]string{2: "a.go", 3: "b.go", 4: "otro.go", 5: "b.go"} {
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: project.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "x", Motive: "m",
			LandedAt: pgtype.Timestamptz{Valid: true}}); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO path_touch (project_id, path, tx, op, size) VALUES ($1, $2, $3, 'modify', 1)", project.ID, path, tx); err != nil {
			t.Fatal(err)
		}
	}
	s := &Service{Q: q, DB: pool}
	got, err := s.recent(rls.WithOrg(ctx, org.ID), Consulta{Project: project, Objetivo: Objetivo{Path: "b.go", Tx: 4}, Former: []string{"a.go"}})
	if err != nil || !slices.Equal(got, []uint64{3, 2}) {
		t.Fatalf("recientes: %v %v", got, err)
	}
}
