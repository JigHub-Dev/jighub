package claves_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/claves"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

const body36 = "a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8"

// Inventado y armado a trozos.
var fake = "gh" + "p_" + body36

type published struct{ events []notify.Event }

func (p *published) Publish(_ context.Context, ev notify.Event) (bool, error) {
	p.events = append(p.events, ev)
	return true, nil
}

type keepers struct{ ids []uuid.UUID }

func (k keepers) Members(context.Context, store.Project) ([]uuid.UUID, error)   { return k.ids, nil }
func (k keepers) Approvers(context.Context, store.Project) ([]uuid.UUID, error) { return k.ids, nil }
func (k keepers) Responsible(context.Context, store.Project, string, string) ([]uuid.UUID, error) {
	return nil, nil
}

// member crea una persona con ese papel en la organización del proyecto.
func member(t *testing.T, s *claves.Service, org uuid.UUID, handle, role string) store.User {
	t.Helper()
	ctx := context.Background()
	u, err := s.Q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	if role != "" {
		if err := s.Q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	return u
}

func setup(t *testing.T, versions ...map[string]string) (*claves.Service, store.Project, *published) {
	t.Helper()
	return setupAnswer(t, nil, versions...)
}

// setupAnswer es setup con un jig que puede contestar otra cosa (fakejigd.Repo.Answer). La revisión, que viene apagada, va
// encendida.
func setupAnswer(t *testing.T, answer func(string, map[string]any) (any, *jigd.Error, bool),
	versions ...map[string]string) (*claves.Service, store.Project, *published) {
	t.Helper()
	s, p, hub := setupOff(t, answer, versions...)
	if err := s.SetSettings(context.Background(), p.ID, true, false); err != nil {
		t.Fatal(err)
	}
	return s, p, hub
}

// setupOff es setupAnswer con el proyecto como nace: sin ajustes guardados.
func setupOff(t *testing.T, answer func(string, map[string]any) (any, *jigd.Error, bool),
	versions ...map[string]string) (*claves.Service, store.Project, *published) {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	var vs []fakejigd.Version
	for _, files := range versions {
		vs = append(vs, fakejigd.Version{Agent: "ana", Motive: "cambio", Files: files})
	}
	jd := fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: vs, Answer: answer})
	hub := &published{}
	s := &claves.Service{Q: q, JD: jd.Client, Key: claves.Key([]byte("maestra de prueba")), Hub: hub}
	// Mantiene el proyecto y es quien recibe los avisos.
	s.Dir = keepers{[]uuid.UUID{member(t, s, org.ID, "jefa", "owner").ID}}
	return s, p, hub
}

func findings(t *testing.T, s *claves.Service, p store.Project) []store.ListLeakedSecretsRow {
	t.Helper()
	rows, err := s.Q.ListLeakedSecrets(context.Background(), store.ListLeakedSecretsParams{ProjectID: p.ID, MaxRows: 50})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func scanAll(t *testing.T, s *claves.Service, p store.Project) {
	t.Helper()
	for range 10 {
		more, err := s.Step(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			return
		}
	}
	t.Fatal("la revisión no termina")
}

// Una clave que ya se borró sigue en la historia: se anota con el @N que la metió, una sola vez.
func TestLaHistoriaSeRevisaYNoSeRepite(t *testing.T) {
	with := "package x\n\nvar t = \"" + fake + "\"\n"
	s, p, hub := setup(t,
		map[string]string{"a.go": "package x\n", "logo.png": "\x00binario"},
		map[string]string{"a.go": with, "logo.png": "\x00binario", "node_modules/m/x.js": fake},
		map[string]string{"a.go": with + "// otra cosa\n", "logo.png": "\x00binario"},
		map[string]string{"a.go": "package x\n", "logo.png": "\x00binario"},
	)
	// La primera tanda de un proyecto revisa desde la punta hacia atrás.
	scanAll(t, s, p)
	rows := findings(t, s, p)
	if len(rows) != 1 || rows[0].Tx != 2 || rows[0].Path != "a.go" || rows[0].Line != 3 || rows[0].State != claves.StateOpen {
		t.Fatalf("hallazgos %+v", rows)
	}
	st, err := s.Q.GetSecretScanState(context.Background(), p.ID)
	if err != nil || st.ScannedTip != 4 || st.HistoryNext != 0 || st.SkippedBinary == 0 || st.SkippedDeps == 0 {
		t.Fatalf("avance %+v %v", st, err)
	}
	sent := len(hub.events)
	if sent == 0 {
		t.Fatal("no avisó")
	}
	for _, ev := range hub.events {
		if ev.Kind != notify.KindLeak || strings.Contains(ev.Title+ev.Body+ev.Href+ev.Key+ev.Subject, body36[:8]) || len(ev.Targets) == 0 {
			t.Errorf("aviso %+v", ev)
		}
	}
	scanAll(t, s, p)
	if len(findings(t, s, p)) != 1 || len(hub.events) != sent {
		t.Error("repetir la revisión no repite hallazgos ni avisos")
	}
}

// La revisión viene apagada: sin ajustes, o apagada a mano, no mira lo que entra ni avisa. La de antes de que más gente vea el
// proyecto no depende de ese ajuste y mira la historia igual.
func TestApagadaNoRevisaPeroAntesDeAbrirSeMira(t *testing.T) {
	for name, saved := range map[string]bool{"sin fila": false, "apagada a mano": true} {
		t.Run(name, func(t *testing.T) {
			s, p, hub := setupOff(t, func(op string, _ map[string]any) (any, *jigd.Error, bool) {
				if op != "trunks" {
					return nil, nil, false
				}
				return map[string]any{"project": "jig", "trunks": []any{map[string]any{"name": "principal", "state": "abierto", "tip": 2, "green": 2}}}, nil, true
			}, map[string]string{"a.go": "var t = \"" + fake + "\"\n"}, map[string]string{"a.go": "package x\n"})
			ctx := context.Background()
			if saved {
				if err := s.SetSettings(ctx, p.ID, false, false); err != nil {
					t.Fatal(err)
				}
			}
			if detect, hold, err := s.Settings(ctx, p.ID); err != nil || detect || hold {
				t.Fatalf("de fábrica: %v %v %v", detect, hold, err)
			}
			if more, err := s.Step(ctx, p); err != nil || more || len(findings(t, s, p)) != 0 || len(hub.events) != 0 {
				t.Fatalf("apagada no revisa: %v %v %d avisos", more, err, len(hub.events))
			}
			_, err := s.Review(ctx, p, nil)
			var stop *claves.Stop
			if !errors.As(err, &stop) || len(stop.Findings) != 1 || stop.Findings[0].Path != "a.go" {
				t.Fatalf("antes de abrir se mira la historia: %v", err)
			}
			if rows := findings(t, s, p); len(rows) != 1 || rows[0].Tx != 1 {
				t.Fatalf("lo hallado queda anotado: %+v", rows)
			}
		})
	}
}

// El aviso que junta lo que no cupo suelto nombra el proyecto con su organización.
func TestElResumenDeClavesNombraOrganizacionYProyecto(t *testing.T) {
	var file strings.Builder
	file.WriteString("package x\n\n")
	for i := range 21 { // una más de las que se avisan sueltas
		fmt.Fprintf(&file, "var t%d = \"%s%02d\"\n", i, fake[:len(fake)-2], i)
	}
	s, p, hub := setup(t, map[string]string{"a.go": file.String()})
	scanAll(t, s, p)
	for _, ev := range hub.events {
		if strings.Contains(ev.Title, "claves filtradas más") {
			if !strings.HasSuffix(ev.Title, " en equipo/jig") {
				t.Errorf("título %q", ev.Title)
			}
			return
		}
	}
	t.Fatalf("no salió el resumen: %d avisos", len(hub.events))
}

func TestRetenerNiegaElCambioHastaQueSeMarca(t *testing.T) {
	s, p, _ := setup(t, map[string]string{"a.go": "package x\n"})
	ctx := context.Background()
	in := jigd.LandInput{Project: "jig", Base: 1, Agent: "ana", Files: []jigd.LandFile{{Path: "b.go", Content: []byte("var t = \"" + fake + "\"")}}}
	if err := s.CheckLand(ctx, in); err != nil {
		t.Fatalf("sin retener, entra: %v", err)
	}
	if err := s.SetSettings(ctx, p.ID, false, true); err != nil {
		t.Fatal(err)
	}
	if detect, hold, err := s.Settings(ctx, p.ID); err != nil || !detect || !hold {
		t.Fatalf("retener enciende la búsqueda: %v %v %v", detect, hold, err)
	}
	err := s.CheckLand(ctx, in)
	var je *jigd.Error
	if !errors.As(err, &je) || je.Code != jigd.CodeSecretHeld || !je.NotApplied {
		t.Fatalf("tenía que retener: %v", err)
	}
	if strings.Contains(err.Error(), body36[:8]) || !strings.Contains(je.Message, "b.go") {
		t.Errorf("mensaje %q", je.Message)
	}
	rows := findings(t, s, p)
	if len(rows) != 1 || rows[0].Tx != 0 {
		t.Fatalf("queda anotada como retenida: %+v", rows)
	}
	user, err := s.Q.GetUserByHandle(ctx, "jefa")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mark(ctx, p, rows[0].ID, "borrada", user.ID); !errors.Is(err, claves.ErrState) {
		t.Errorf("estado inventado: %v", err)
	}
	if _, err := s.Mark(ctx, store.Project{ID: uuid.New()}, rows[0].ID, claves.StateFalse, user.ID); !errors.Is(err, claves.ErrNotFound) {
		t.Errorf("hallazgo de otro proyecto: %v", err)
	}
	if _, err := s.Mark(ctx, p, rows[0].ID, claves.StateFalse, user.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckLand(ctx, in); err != nil {
		t.Errorf("marcada como falsa alarma, entra: %v", err)
	}
}

// Lo que ya estaba en la base, o solo se mueve de archivo, no lo mete este cambio.
func TestRetenerNoNiegaLoQueYaEstaba(t *testing.T) {
	line := "var t = \"" + fake + "\"\n"
	s, p, _ := setup(t, map[string]string{"viejo.go": line})
	ctx := context.Background()
	if err := s.SetSettings(ctx, p.ID, true, true); err != nil {
		t.Fatal(err)
	}
	for name, files := range map[string][]jigd.LandFile{
		"editar al lado": {{Path: "viejo.go", Content: []byte(line + "// más\n")}},
		"mover":          {{Path: "viejo.go", Delete: true}, {Path: "nuevo.go", Content: []byte(line)}},
	} {
		if err := s.CheckLand(ctx, jigd.LandInput{Project: "jig", Base: 1, Files: files}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Un enlace simbólico no para la revisión: se mira su destino como texto, sin seguirlo, y se sigue con lo demás.
func TestUnEnlaceNoParaLaRevision(t *testing.T) {
	other := "gh" + "p_" + "Z9y8X7w6V5u4T3s2R1q0P9o8N7m6L5k4J3h2"
	targets := map[any]string{"enlace": "a.go", "roto": fake}
	link := func(op string, args map[string]any) (any, *jigd.Error, bool) {
		target, ok := targets[args["path"]]
		if op != "cat" || !ok {
			return nil, nil, false
		}
		return map[string]any{"tx": args["tx"], "path": args["path"], "kind": "symlink", "target": target, "size": len(target)}, nil, true
	}
	s, p, _ := setupAnswer(t, link, map[string]string{"enlace": "a.go", "roto": fake, "z.go": "var t = \"" + other + "\"\n"})
	scanAll(t, s, p)
	var paths []string
	for _, row := range findings(t, s, p) {
		paths = append(paths, row.Path)
	}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{"roto", "z.go"}) {
		t.Errorf("hallazgos en %v", paths)
	}
}

// Un @N de muchos archivos se lee por tandas.
func TestUnCambioGrandeSeLeePorTandas(t *testing.T) {
	files := map[string]string{"src/clave.go": lines(0, 1)}
	for i := range 40 {
		files[fmt.Sprintf("docs/%02d.txt", i)] = fmt.Sprintf("nota %d\n", i)
	}
	var cats, batches atomic.Int64
	s, p, _ := setupAnswer(t, func(op string, _ map[string]any) (any, *jigd.Error, bool) {
		switch op {
		case "cat":
			cats.Add(1)
		case "trunk_blobs":
			batches.Add(1)
		}
		return nil, nil, false
	}, files)
	scanAll(t, s, p)
	if rows := findings(t, s, p); len(rows) != 1 || rows[0].Path != "src/clave.go" {
		t.Fatalf("hallazgos %+v", rows)
	}
	if cats.Load() != 0 || batches.Load() == 0 || batches.Load() > 3 {
		t.Errorf("cat=%d trunk_blobs=%d", cats.Load(), batches.Load())
	}
}
