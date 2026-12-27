package trunks_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// fakeJig imita un jigd con troncos (P1) y marcadores (P2).
type fakeJig struct {
	trunks  []jigd.TrunkInfo
	max     int
	markers []jigd.MarkerInfo
	created []string
	closed  []jigd.TrunkCloseInput
	failNew error
	// principalGrafts es lo que `Client.Trunks` deja en la fila de `principal`.
	principalGrafts []jigd.GraftedChange
}

func (f *fakeJig) openCount() int {
	n := 1
	for _, t := range f.trunks {
		if t.Name != "principal" && !t.IsClosed() {
			n++
		}
	}
	return n
}

// Trunks da las filas como jig: toda la que no es `principal` trae `pending_graft`.
func (f *fakeJig) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	all := []jigd.TrunkInfo{{Name: "principal", State: "abierto", Tip: 70, Keep: true, GraftedChanges: f.principalGrafts}}
	for _, t := range f.trunks {
		if t.PendingGraft == nil {
			t.PendingGraft = &jigd.PendingGraft{To: "principal"}
		}
		all = append(all, t)
	}
	return jigd.TrunksResult{Trunks: all, Open: f.openCount(), Max: f.max}, nil
}
func (f *fakeJig) TrunkCreate(_ context.Context, _ string, in jigd.TrunkCreateInput) error {
	if f.failNew != nil {
		return f.failNew
	}
	f.trunks = append(f.trunks, jigd.TrunkInfo{Name: in.Name, State: "abierto", Purpose: in.Purpose, CreatedBy: in.By, Origin: &jigd.Origin{Trunk: "principal", Tx: 5}, Tip: 1})
	f.created = append(f.created, "trunk:"+in.Name+"<"+in.Origin)
	return nil
}

// closedTrunk es el `Closed` de jig: en un tronco cerrado no se cierra otra vez ni se tocan marcadores.
func (f *fakeJig) closedTrunk(name string) error {
	for _, t := range f.trunks {
		if t.Name == name && t.IsClosed() {
			return &jigd.Error{Code: "Closed", Message: "el tronco " + name + " está cerrado"}
		}
	}
	return nil
}

func (f *fakeJig) TrunkClose(_ context.Context, _ string, in jigd.TrunkCloseInput) error {
	if err := f.closedTrunk(in.Name); err != nil {
		return err
	}
	f.closed = append(f.closed, in)
	for i := range f.trunks {
		if f.trunks[i].Name == in.Name {
			f.trunks[i].State, f.trunks[i].GraftedTo, f.trunks[i].ClosedReason, f.trunks[i].ClosedMs = "cerrado", in.GraftedTo, in.Reason, 5000
		}
	}
	return nil
}
func (f *fakeJig) Markers(context.Context, string) (jigd.MarkersResult, error) {
	tx := uint64(60)
	full := uint64(50)
	return jigd.MarkersResult{Reserved: []jigd.ReservedMarker{{Name: "verde", Tx: &tx}, {Name: "verde-completo", Tx: &full}, {Name: "punta", Tx: &tx}}, Markers: f.markers}, nil
}
func (f *fakeJig) MarkCreate(ctx context.Context, _, name, kind string, tx uint64, _, by string) error {
	if err := f.closedTrunk(jigd.TrunkOf(ctx)); err != nil {
		return err
	}
	for _, m := range f.markers {
		if m.Name == name {
			return &jigd.Error{Code: "Conflict", Message: "el nombre ya se usó"}
		}
	}
	f.created = append(f.created, "mark:"+name)
	f.markers = append(f.markers, jigd.MarkerInfo{Name: name, Kind: kind, Tx: tx, CreatedBy: by})
	return nil
}
func (f *fakeJig) MarkMove(ctx context.Context, _, name string, tx uint64, _, _ string) error {
	if err := f.closedTrunk(jigd.TrunkOf(ctx)); err != nil {
		return err
	}
	for i := range f.markers {
		if f.markers[i].Name == name {
			if f.markers[i].Kind == "fixed" {
				return &jigd.Error{Code: "Conflict", Message: "x", Details: []byte(`{"reason":"fixed"}`)}
			}
			f.markers[i].Tx = tx
			return nil
		}
	}
	return &jigd.Error{Code: "NotFound", Message: "no existe"}
}

func (f *fakeJig) MarkDelete(ctx context.Context, _, name, _, _ string) error {
	if err := f.closedTrunk(jigd.TrunkOf(ctx)); err != nil {
		return err
	}
	for i := range f.markers {
		if f.markers[i].Name == name {
			f.markers = append(f.markers[:i], f.markers[i+1:]...)
			return nil
		}
	}
	return &jigd.Error{Code: "NotFound", Message: "no existe"}
}

func setup(t *testing.T, f trunks.Jig) (*trunks.Service, store.Project) {
	t.Helper()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	ctx := context.Background()
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	return trunks.New(q, f), p
}

// Un enjambre que pide troncos a la vez no pasa el cupo de su responsable.
func TestOwnerQuotaAtOnce(t *testing.T) {
	pool := dbtest.Pool(t)
	q := store.New(pool)
	ctx := context.Background()
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeJig{}
	s := trunks.New(q, f)
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}
	var wg sync.WaitGroup
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Create(ctx, p, who, trunks.CreateInput{Name: name, Purpose: "probar el cupo"}); err != nil && !trunks.IsUserError(err) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if most := trunks.DefaultSettings().PerOwner; len(f.created) != most {
		t.Fatalf("troncos creados: %v, el cupo es %d", f.created, most)
	}
}

func TestMarkers(t *testing.T) {
	f := &fakeJig{}
	s, p := setup(t, f)
	ctx := context.Background()
	who := trunks.Actor{Name: "ana"}
	pr := trunks.PrincipalState{Tip: 70, Reverts: map[uint64]uint64{44: 71}}
	ms, err := s.Markers(ctx, p, pr)
	if err != nil || len(ms) != 2 || ms[0].Name != "verde" || ms[1].Name != "verde-completo" || ms[0].Kind != "auto" {
		t.Fatalf("los del servidor: %+v %v", ms, err)
	}
	// Nombres inválidos y reservados se rechazan antes de llamar a jig.
	for _, bad := range []string{"verde", "punta", "12", "Mayus", "con espacio"} {
		if err := s.CreateMarker(ctx, p, who, bad, "fixed", 5, ""); !trunks.IsUserError(err) {
			t.Fatalf("%q debía rechazarse: %v", bad, err)
		}
	}
	if len(f.created) != 0 {
		t.Fatalf("no se debió llamar a jig: %v", f.created)
	}
	if err := s.CreateMarker(ctx, p, who, "produccion", "moving", 44, "a producción"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMarker(ctx, p, who, "sin-motivo", "fixed", 40, " "); !trunks.IsUserError(err) {
		t.Fatalf("jig exige el motivo: %v", err)
	}
	if err := s.CreateMarker(ctx, p, who, "v1.0", "fixed", 40, "primera"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMarker(ctx, p, who, "v1.0", "fixed", 41, "otra"); !trunks.IsUserError(err) || !strings.Contains(err.Error(), "ya se usó") {
		t.Fatalf("repetido: %v", err)
	}
	if err := s.MoveMarker(ctx, p, who, "produccion", 60, "sube"); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveMarker(ctx, p, who, "v1.0", 60, "no"); !trunks.IsUserError(err) || !strings.Contains(err.Error(), "es fijo y no se mueve") {
		t.Fatalf("un fijo no se mueve: %v", err)
	}
	ms, _ = s.Markers(ctx, p, pr)
	if len(ms) != 4 || ms[2].Name != "produccion" || ms[2].Tx != 60 || ms[3].Name != "v1.0" {
		t.Fatalf("lista: %+v", ms)
	}
	if err := s.DeleteMarker(ctx, p, who, "verde", "fuera"); !trunks.IsUserError(err) {
		t.Fatalf("un reservado no se borra: %v", err)
	}
	if err := s.DeleteMarker(ctx, p, who, "produccion", "ya no"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMarker(ctx, p, who, "produccion", "moving", 44, "vuelve"); err != nil {
		t.Fatal(err)
	}
	// Una etiqueta de versión: idempotente en el mismo @N, error en otro.
	if err := s.EnsureFixedTag(ctx, p, who, "v1.0", 40, ""); err != nil {
		t.Fatalf("mismo @N: %v", err)
	}
	if err := s.EnsureFixedTag(ctx, p, who, "v1.0", 41, ""); !trunks.IsUserError(err) {
		t.Fatalf("otro @N: %v", err)
	}
	if err := s.EnsureFixedTag(ctx, p, who, "produccion", 60, ""); !trunks.IsUserError(err) {
		t.Fatalf("un móvil no es una versión: %v", err)
	}
	if err := s.EnsureFixedTag(ctx, p, who, "v2.0", 60, ""); err != nil {
		t.Fatal(err)
	}
	// Un cambio revertido se señala.
	if err := s.CreateMarker(ctx, p, who, "malo", "fixed", 44, "el revertido"); err != nil {
		t.Fatal(err)
	}
	ms, _ = s.Markers(ctx, p, pr)
	for _, m := range ms {
		if m.Name == "malo" && m.Reverted != 71 {
			t.Fatalf("revertido: %+v", m)
		}
	}
}

func ptr(v uint64) *uint64 { return &v }

func msp(v int64) *int64 { return &v }

// Lo llevado de `principal` a una versión tiene que verse en ella: de ahí salen «qué le falta» y «dónde está ya un cambio».
func TestListCopiesPrincipalGraftsIntoTheirTrunk(t *testing.T) {
	f := &fakeJig{
		max:             8,
		trunks:          []jigd.TrunkInfo{{Name: "v1", State: "abierto", Origin: &jigd.Origin{Trunk: "principal", Tx: 50}, Tip: 2}},
		principalGrafts: []jigd.GraftedChange{{Trunk: "v1", Tx: 2, From: 66, To: 66, Exact: true}},
	}
	s, p := setup(t, f)
	ts, _, _, err := s.List(context.Background(), p, trunks.PrincipalState{Tip: 70})
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 2 || len(ts[1].GraftsIn) != 1 {
		t.Fatalf("injertos que entraron a v1: %+v", ts)
	}
	if g := ts[1].GraftsIn[0]; g.FromTrunk != "principal" || g.FromTx != 66 || g.ToTx != 2 {
		t.Fatalf("injerto: %+v", g)
	}
}

func TestListMapsTrunksFromJig(t *testing.T) {
	f := &fakeJig{
		max: 8,
		trunks: []jigd.TrunkInfo{
			{Name: "v1", State: "abierto", Purpose: "mantenimiento", Origin: &jigd.Origin{Trunk: "principal", Tx: 50}, Tip: 6, Green: ptr(4), CreatedBy: "ana", CreatedMs: 1000, LastLandMs: 2000, BusyFolders: 1, IdleCloseMs: msp(300_000_000),
				PendingGraft:   &jigd.PendingGraft{To: "principal", Ranges: []jigd.GraftRange{{From: 4, To: 6}}, Count: 3},
				GraftedChanges: []jigd.GraftedChange{{Trunk: "principal", Tx: 68, From: 2, To: 2, Exact: false}, {Trunk: "principal", Tx: 69, From: 3, To: 3, Exact: true}}},
			{Name: "propuesta/3", State: "abierto", Purpose: "arregla X", Origin: &jigd.Origin{Trunk: "principal", Tx: 60}, Tip: 3, Incident: ptr(9), CreatedBy: "jighub", LastLandMs: 3000, IdleCloseMs: msp(300_000_000), ClosesAtMs: msp(300_003_000),
				PendingGraft: &jigd.PendingGraft{To: "principal", Ranges: []jigd.GraftRange{{From: 2, To: 3}}, Count: 2}},
			{Name: "viejo", State: "cerrado", Purpose: "ya", Origin: &jigd.Origin{Trunk: "principal", Tx: 10}, Tip: 4, ClosedMs: 9000, ClosedReason: "grafted", GraftedTo: "principal",
				GraftedChanges: []jigd.GraftedChange{{Trunk: "principal", Tx: 66, From: 2, To: 4, Exact: true, Squash: true}}},
			{Name: "tirado", State: "cerrado", Origin: &jigd.Origin{Trunk: "principal", Tx: 10}, Tip: 1, ClosedMs: 8000, ClosedReason: "idle"},
		},
	}
	s, p := setup(t, f)
	ctx := context.Background()
	// jighub recuerda quién creó v1 (una persona) para el cupo.
	uid := uuid.New()
	if err := s.Create(ctx, p, trunks.Actor{Kind: "user", ID: &uid, Name: "ana", ResponsibleID: &uid}, trunks.CreateInput{Name: "otro", Purpose: "otro tronco"}); err != nil {
		t.Fatal(err)
	}
	f.created = nil

	ts, ov, st, err := s.List(ctx, p, trunks.PrincipalState{Tip: 70, Green: 60, GreenFull: 50})
	if err != nil {
		t.Fatal(err)
	}
	if ov.Open != 4 || ov.Max != 8 || st.PerOwner != 2 {
		t.Fatalf("cupo: %+v %+v", ov, st)
	}
	names := []string{}
	for _, x := range ts {
		names = append(names, x.Name)
	}
	if strings.Join(names, ",") != "principal,v1,propuesta/3,otro,viejo,tirado" {
		t.Fatalf("orden (principal, abiertos, cerrados): %v", names)
	}
	by := map[string]trunks.Trunk{}
	for _, x := range ts {
		by[x.Name] = x
	}
	v1 := by["v1"]
	if v1.Behind != 20 || v1.Ahead != 3 || v1.PendingTo != "principal" || len(v1.Pending) != 1 || v1.IdleClose != 300_000*time.Second || !v1.ClosesAt.IsZero() || v1.Green != 4 || v1.OwnerName != "ana" || v1.OwnerKind != "agent" || v1.BusyFolders != 1 || v1.State != "open" || v1.Purpose != "mantenimiento" {
		t.Fatalf("v1: %+v", v1)
	}
	pr := by["propuesta/3"]
	if pr.Proposal != 3 || !pr.Incident || pr.Ahead != 2 || pr.ClosesAt.UnixMilli() != 300_003_000 {
		t.Fatalf("propuesta/3: %+v", pr)
	}
	if o := by["otro"]; o.OwnerKind != "user" || o.OwnerOpen != 1 || o.OwnerMax != 2 || o.OwnerName != "ana" {
		t.Fatalf("dueño guardado en jighub: %+v", o)
	}
	if c := by["viejo"]; c.State != "closed" || c.CloseWhy != "injertado" || c.GraftedTo != "principal" || c.ClosedAt.IsZero() {
		t.Fatalf("cerrado e injertado: %+v", c)
	}
	if c := by["tirado"]; c.CloseWhy != "inactivo" {
		t.Fatalf("cerrado por inactividad: %+v", c)
	}
	// Los injertos salen de jig y se ven en el tronco de origen y en el de destino.
	if len(v1.GraftsOut) != 2 || v1.GraftsOut[0].ToTx != 69 || v1.GraftsOut[1].Exact {
		t.Fatalf("injertos de v1: %+v", v1.GraftsOut)
	}
	if len(ts[0].GraftsIn) != 3 || ts[0].GraftsIn[0].ToTx != 69 {
		t.Fatalf("injertos que entraron a principal: %+v", ts[0].GraftsIn)
	}
	if g := by["viejo"].GraftsOut[0]; g.FromTx != 2 || g.FromTo != 4 || !g.Squash || g.ToTrunk != "principal" || g.ToTx != 66 {
		t.Fatalf("rango injertado: %+v", g)
	}

}

func TestCreateValidatesAndTranslatesJigErrors(t *testing.T) {
	f := &fakeJig{max: 10}
	s, p := setup(t, f)
	ctx := context.Background()
	uid := uuid.New()
	who := trunks.Actor{Kind: "user", ID: &uid, Name: "ana", ResponsibleID: &uid}
	for _, bad := range []string{"principal", "12", "Mayus", "con espacio"} {
		if err := s.Create(ctx, p, who, trunks.CreateInput{Name: bad, Purpose: "algo"}); !trunks.IsUserError(err) {
			t.Fatalf("debía rechazar el nombre %q: %v", bad, err)
		}
	}
	if err := s.Create(ctx, p, who, trunks.CreateInput{Name: "v1", Purpose: ""}); !trunks.IsUserError(err) {
		t.Fatalf("un tronco necesita propósito: %v", err)
	}
	if len(f.created) != 0 {
		t.Fatalf("nada de eso debió llegar a jig: %v", f.created)
	}
	if err := s.Create(ctx, p, who, trunks.CreateInput{Name: "v1", Purpose: "mantenimiento 1.x", Origin: "principal@50", Keep: true}); err != nil {
		t.Fatal(err)
	}
	if len(f.created) != 1 || f.created[0] != "trunk:v1<principal@50" {
		t.Fatalf("lo que se pidió a jig: %v", f.created)
	}
	// Cupo por responsable (2 por defecto): el tercero se rechaza antes de llamar a jig.
	if err := s.Create(ctx, p, who, trunks.CreateInput{Name: "v2", Purpose: "otro más"}); err != nil {
		t.Fatal(err)
	}
	err := s.Create(ctx, p, who, trunks.CreateInput{Name: "v3", Purpose: "uno de más"})
	var te *trunks.Error
	if !errors.As(err, &te) || te.Code != "TrunkLimit" || !strings.Contains(te.Msg, "cupo por responsable") {
		t.Fatalf("cupo por responsable: %v", err)
	}
	// Otra persona sí puede, pero jig ya está en su máximo (principal + 2 = 3 de 3): lo dice antes de llamar a jig.
	f.max = 3
	uid2 := uuid.New()
	other := trunks.Actor{Kind: "user", ID: &uid2, Name: "luis", ResponsibleID: &uid2}
	err = s.Create(ctx, p, other, trunks.CreateInput{Name: "v4", Purpose: "otro dueño"})
	if !errors.As(err, &te) || te.Code != "TrunkLimit" || !strings.Contains(te.Msg, "cierra uno") {
		t.Fatalf("máximo del proyecto: %v", err)
	}
	// Lo que jig rechaza se traduce.
	f.max = 0
	f.failNew = &jigd.Error{Op: "trunk_create", Code: "Conflict", Message: "el tronco v9 existe"}
	if err := s.Create(ctx, p, other, trunks.CreateInput{Name: "v9", Purpose: "repetido"}); !errors.As(err, &te) || te.Code != "Conflict" || !strings.Contains(te.Msg, "Ya hay un tronco") {
		t.Fatalf("Conflict: %v", err)
	}
	f.failNew = &jigd.Error{Op: "trunk_create", Code: "TrunkLimit", Message: "el proyecto ya tiene 8 troncos abiertos"}
	if err := s.Create(ctx, p, other, trunks.CreateInput{Name: "v8", Purpose: "lleno"}); !errors.As(err, &te) || te.Code != "TrunkLimit" || !strings.Contains(te.Msg, "8 troncos abiertos") {
		t.Fatalf("TrunkLimit de jig: %v", err)
	}
	f.failNew = &jigd.Error{Op: "trunk_create", Code: "NotFound", Message: "principal@999 no existe: principal llega a @70"}
	if err := s.Create(ctx, p, other, trunks.CreateInput{Name: "v7", Purpose: "origen malo", Origin: "principal@999"}); !errors.As(err, &te) || !strings.Contains(te.Msg, "@999") {
		t.Fatalf("NotFound: %v", err)
	}
}

func TestClose(t *testing.T) {
	f := &fakeJig{trunks: []jigd.TrunkInfo{{Name: "v1", State: "abierto", Purpose: "x"}}}
	s, p := setup(t, f)
	ctx := context.Background()
	who := trunks.Actor{Kind: "user", Name: "ana"}
	if err := s.Close(ctx, p, who, "principal", "", ""); !trunks.IsUserError(err) {
		t.Fatalf("principal no se cierra: %v", err)
	}
	if err := s.Close(ctx, p, who, "v1", strings.Repeat("x", 201), ""); !trunks.IsUserError(err) {
		t.Fatalf("motivo largo: %v", err)
	}
	if len(f.closed) != 0 {
		t.Fatalf("no debió llamar a jig: %v", f.closed)
	}
	if err := s.Close(ctx, p, who, "v1", " ya no hace falta ", "principal"); err != nil {
		t.Fatal(err)
	}
	if len(f.closed) != 1 || f.closed[0].Reason != "ya no hace falta" || f.closed[0].GraftedTo != "principal" || f.closed[0].By != "ana" {
		t.Fatalf("lo que se pidió a jig: %+v", f.closed)
	}
	ts, _, _, _ := s.List(ctx, p, trunks.PrincipalState{Tip: 70})
	if ts[1].State != "closed" || ts[1].CloseWhy != "ya no hace falta" || ts[1].GraftedTo != "principal" {
		t.Fatalf("cerrado: %+v", ts[1])
	}
}

func TestParseOriginAndProposalOf(t *testing.T) {
	for in, want := range map[string]string{"": "", "50": "principal@50", "@50": "principal@50", "v1@12": "v1@12", "propuesta/3@4": "propuesta/3@4", "@verde": "principal@verde", "v1@tip": "v1@tip"} {
		if got, err := trunks.ParseOrigin(in); err != nil || got != want {
			t.Errorf("ParseOrigin(%q) = %q, %v; quería %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"v1", "@", "@x", "V1@3", "v1@0", "@0", "a b@3"} {
		if got, err := trunks.ParseOrigin(bad); err == nil {
			t.Errorf("ParseOrigin(%q) = %q: debía fallar", bad, got)
		}
	}
	for in, want := range map[string]int{"propuesta/3": 3, "propuesta/12-r2": 12, "propuesta/x": 0, "principal": 0, "v1": 0} {
		if got := trunks.ProposalOf(in); got != want {
			t.Errorf("ProposalOf(%q) = %d; quería %d", in, got, want)
		}
	}
}

func TestGraftsOfShow(t *testing.T) {
	var sh jigd.Show
	sh.ServerSaw.GraftedFrom = &jigd.GraftFrom{Trunk: "propuesta/3", From: 2, To: 4, Squash: true, Exact: true}
	sh.ServerSaw.GraftedTo = []jigd.GraftTo{{Trunk: "v1", Tx: 9, Exact: false}}
	in, out := trunks.GraftsOfShow("", 71, sh)
	if len(in) != 1 || in[0].FromProposal != 3 || in[0].FromTx != 2 || in[0].FromTo != 4 || in[0].ToTrunk != "principal" || in[0].ToTx != 71 || !in[0].Squash {
		t.Fatalf("entró: %+v", in)
	}
	if len(out) != 1 || out[0].FromTrunk != "principal" || out[0].ToTrunk != "v1" || out[0].ToTx != 9 || out[0].Exact {
		t.Fatalf("salió: %+v", out)
	}
}
