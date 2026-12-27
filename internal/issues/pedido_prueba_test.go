package issues_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	_ "jighub/internal/claves" // pone el detector
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// pngPrueba es lo bastante para que el contenido se reconozca como PNG; la cola distingue unos bytes de otros.
func pngPrueba(tail string) []byte { return []byte("\x89PNG\r\n\x1a\n" + tail) }

var onIssue = issues.LeftRef{Issue: 1}

func (e env) person() issues.LeftBy {
	return issues.LeftBy{ID: e.ana.ID, Owner: e.ana.ID, Name: "ana"}
}

func (e env) agentBy() issues.LeftBy {
	return issues.LeftBy{ID: e.bot.ID, Owner: e.ana.ID, Name: "robot", Agent: true}
}

// withRequest deja el issue #1 con los cambios @1 y @2 puestos.
func withRequest(t *testing.T) env {
	t.Helper()
	e := setup(t)
	if _, err := e.svc.Create(context.Background(), e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Pedido"}); err != nil {
		t.Fatal(err)
	}
	e.land(t, 1, "land", "fixes #1", "", nil)
	e.land(t, 2, "land", "más", "issue #1: repasar", nil)
	e.sync(t, 2)
	return e
}

func (e env) prove(t *testing.T, ref issues.LeftRef, in issues.ProofIn) issues.Proof {
	t.Helper()
	got, err := e.svc.Prove(context.Background(), e.cp, e.agentBy(), ref, in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (e env) proof(t *testing.T, ref issues.LeftRef) issues.Proof {
	t.Helper()
	got, err := e.svc.Proof(context.Background(), e.cp, ref)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (e env) leave(t *testing.T, ref issues.LeftRef, name string, data []byte) issues.LeftFile {
	t.Helper()
	f, err := e.svc.Leave(context.Background(), e.cp, e.agentBy(), ref, name, data)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (e env) proofRows(t *testing.T) (total, visible int) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*), count(*) FILTER (WHERE removed_at IS NULL) FROM request_proofs").
		Scan(&total, &visible); err != nil {
		t.Fatal(err)
	}
	return total, visible
}

func TestPruebaEstadosSegunLosCambios(t *testing.T) {
	e := withRequest(t)
	if got := e.proof(t, onIssue); got.State != issues.ProofNone || got.Rev != 0 {
		t.Fatalf("sin prueba: %+v", got)
	}
	got := e.prove(t, onIssue, issues.ProofIn{What: "  ahora entra  ", TryURL: "https://example.com/x"})
	if got.State != issues.ProofCurrent || got.Rev != 1 || got.What != "ahora entra" || got.TryURL != "https://example.com/x" ||
		!slices.Equal(got.Changes, []uint64{1, 2}) || len(got.Missing) != 0 || len(got.Reverted) != 0 || got.By != "robot" || !got.Agent || got.At.IsZero() {
		t.Fatalf("recién demostrado: %+v", got)
	}
	if again := e.proof(t, onIssue); again.State != issues.ProofCurrent || !slices.Equal(again.Changes, []uint64{1, 2}) {
		t.Fatalf("leída: %+v", again)
	}

	e.land(t, 3, "land", "otro arreglo", "issue #1: seguir", nil)
	e.sync(t, 3)
	if got := e.proof(t, onIssue); got.State != issues.ProofOutdated || !slices.Equal(got.Missing, []uint64{3}) {
		t.Fatalf("entró @3: %+v", got)
	}

	of1, of2, of3 := int64(1), int64(2), int64(3)
	e.land(t, 4, "revert", "revierte @1", "", &of1)
	e.land(t, 5, "revert", "revierte @3", "", &of3)
	e.sync(t, 5)
	if got := e.proof(t, onIssue); got.State != issues.ProofCurrent || !slices.Equal(got.Reverted, []uint64{1}) || len(got.Missing) != 0 {
		t.Fatalf("deshechos @1 y @3: %+v", got)
	}
	// Por omisión se cubre solo lo que sigue puesto.
	if got := e.prove(t, onIssue, issues.ProofIn{What: "queda @2"}); !slices.Equal(got.Changes, []uint64{2}) || got.State != issues.ProofCurrent {
		t.Fatalf("lo que sigue puesto: %+v", got)
	}
	e.land(t, 6, "revert", "revierte @2", "", &of2)
	e.sync(t, 6)
	if got := e.proof(t, onIssue); got.State != issues.ProofReverted || !slices.Equal(got.Reverted, []uint64{2}) {
		t.Fatalf("todo deshecho: %+v", got)
	}
}

// Con todo lo demostrado deshecho pero algo nuevo sin demostrar, lo que manda es que falta.
func TestPruebaDeshechaConAlgoNuevoQuedaAtrasada(t *testing.T) {
	e := withRequest(t)
	e.prove(t, onIssue, issues.ProofIn{What: "x", Changes: []uint64{1, 1}})
	if got := e.proof(t, onIssue); !slices.Equal(got.Changes, []uint64{1}) || got.State != issues.ProofOutdated || !slices.Equal(got.Missing, []uint64{2}) {
		t.Fatalf("cubre solo @1: %+v", got)
	}
	of := int64(1)
	e.land(t, 3, "revert", "revierte @1", "", &of)
	e.sync(t, 3)
	if got := e.proof(t, onIssue); got.State != issues.ProofOutdated || !slices.Equal(got.Reverted, []uint64{1}) || !slices.Equal(got.Missing, []uint64{2}) {
		t.Fatalf("deshecho lo cubierto y @2 sin cubrir: %+v", got)
	}
}

func TestPruebaRechazaLoQueNoVale(t *testing.T) {
	e := withRequest(t)
	if _, err := e.svc.Create(context.Background(), e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Otro"}); err != nil {
		t.Fatal(err)
	}
	e.land(t, 3, "land", "fixes #2", "", nil)
	e.sync(t, 3)
	e.leave(t, onIssue, "bien.png", pngPrueba("a"))
	e.leave(t, onIssue, "dibujo.png", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`))
	e.leave(t, issues.LeftRef{Issue: 2}, "ajena.png", pngPrueba("b"))
	quitada := e.leave(t, onIssue, "quitada.png", pngPrueba("c"))
	if _, err := e.svc.Unleave(context.Background(), e.cp, e.agentBy(), quitada.ID, false); err != nil {
		t.Fatal(err)
	}

	after := func(name string) []issues.ProofShotIn { return []issues.ProofShotIn{{After: name}} }
	bad := map[string]issues.ProofIn{
		"sin what":          {What: "   "},
		"what largo":        {What: strings.Repeat("a", issues.MaxProofWhat+1)},
		"cambio de otro":    {What: "x", Changes: []uint64{3}},
		"cambio que no hay": {What: "x", Changes: []uint64{1, 99}},
		"javascript":        {What: "x", TryURL: "javascript:alert(1)"},
		"usuario y clave":   {What: "x", TryURL: "https://ana:clave@example.com/"},
		"solo usuario":      {What: "x", TryURL: "https://ana@example.com/"},
		"sin host":          {What: "x", TryURL: "https:///ruta"},
		"otro esquema":      {What: "x", TryURL: "ftp://example.com/"},
		"con espacios":      {What: "x", TryURL: "https://example.com/a b"},
		"dirección larga":   {What: "x", TryURL: "https://example.com/" + strings.Repeat("a", issues.MaxProofURL)},
		"no es imagen":      {What: "x", Shots: after("dibujo.png")},
		"no está":           {What: "x", Shots: after("nada.png")},
		"de otro pedido":    {What: "x", Shots: after("ajena.png")},
		"quitada":           {What: "x", Shots: after("quitada.png")},
		"antes que no está": {What: "x", Shots: []issues.ProofShotIn{{Before: "nada.png", After: "bien.png"}}},
		"sin después":       {What: "x", Shots: []issues.ProofShotIn{{Before: "bien.png"}}},
		"pie largo":         {What: "x", Shots: []issues.ProofShotIn{{Caption: strings.Repeat("a", issues.MaxProofCaption+1), After: "bien.png"}}},
		"demasiados pares":  {What: "x", Shots: slices.Repeat(after("bien.png"), issues.MaxProofShots+1)},
	}
	for name, in := range bad {
		var invalid issues.LeftInvalid
		if _, err := e.svc.Prove(context.Background(), e.cp, e.agentBy(), onIssue, in); !errors.As(err, &invalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if total, _ := e.proofRows(t); total != 0 {
		t.Fatalf("lo rechazado se guardó: %d", total)
	}
}

func TestPruebaCapturas(t *testing.T) {
	e := withRequest(t)
	ctx := context.Background()
	antes := e.leave(t, onIssue, "antes.png", pngPrueba("1"))
	despues := e.leave(t, onIssue, "despues.png", pngPrueba("2"))
	e.leave(t, onIssue, "igual.png", pngPrueba("1"))
	got := e.prove(t, onIssue, issues.ProofIn{What: "x", Shots: []issues.ProofShotIn{
		{Caption: " la lista ", Before: "antes.png", After: "despues.png"}, {Before: "antes.png", After: "igual.png"}, {After: "despues.png"},
	}})
	if len(got.Shots) != 3 || got.Shots[0].Same || !got.Shots[1].Same || got.Shots[2].Same || got.Shots[2].Before != nil || got.Shots[0].Caption != "la lista" {
		t.Fatalf("pares: %+v", got.Shots)
	}
	if b, a := got.Shots[0].Before, got.Shots[0].After; b == nil || a == nil || b.ID != antes.ID || a.ID != despues.ID || a.Name != "despues.png" || a.Rev != 1 || b.Gone || a.Gone {
		t.Fatalf("archivos: %+v %+v", b, a)
	}

	// Una versión más del archivo no quita la que se enseñó; cuando ya no se guarda, sí.
	for range 19 {
		e.leave(t, onIssue, "despues.png", pngPrueba("3"))
	}
	if a := e.proof(t, onIssue).Shots[0].After; a.Gone || a.Rev != 1 {
		t.Fatalf("la versión 1 aún se guarda: %+v", a)
	}
	e.leave(t, onIssue, "despues.png", pngPrueba("4"))
	if x := e.proof(t, onIssue).Shots[0]; !x.After.Gone || x.Before.Gone {
		t.Fatalf("la versión 1 ya no se guarda: %+v %+v", x.Before, x.After)
	}

	// Quitado por un agente (escondido) y por una persona (borrado).
	if _, err := e.svc.Unleave(ctx, e.cp, e.agentBy(), antes.ID, false); err != nil {
		t.Fatal(err)
	}
	if x := e.proof(t, onIssue).Shots[1]; !x.Before.Gone || x.After.Gone {
		t.Fatalf("antes escondido: %+v %+v", x.Before, x.After)
	}
	if _, err := e.svc.Unleave(ctx, e.cp, e.person(), e.proof(t, onIssue).Shots[1].After.ID, false); err != nil {
		t.Fatal(err)
	}
	listed, err := e.svc.ProofsOnChanges(ctx, e.cp, []int64{1})
	if err != nil || !listed[1].Shots[1].After.Gone {
		t.Fatalf("borrado, también en la lista: %+v %v", listed[1], err)
	}
}

func TestPruebaVersionesYTope(t *testing.T) {
	e := withRequest(t)
	e.prove(t, onIssue, issues.ProofIn{What: "uno"})
	if got := e.prove(t, onIssue, issues.ProofIn{What: "dos"}); got.Rev != 2 {
		t.Fatalf("segunda: %+v", got)
	}
	if got := e.proof(t, onIssue); got.Rev != 2 || got.What != "dos" {
		t.Fatalf("manda la última: %+v", got)
	}
	for range 20 {
		e.prove(t, onIssue, issues.ProofIn{What: "más"})
	}
	var n, first, last int
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*), min(rev), max(rev) FROM request_proofs").Scan(&n, &first, &last); err != nil {
		t.Fatal(err)
	}
	if n != 20 || first != 3 || last != 22 {
		t.Fatalf("se guardan %d, de la %d a la %d", n, first, last)
	}
}

func TestPruebaQuitar(t *testing.T) {
	e := withRequest(t)
	ctx := context.Background()
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	stranger := issues.LeftBy{ID: eva.ID, Owner: eva.ID, Name: "eva"}
	// Otro agente de la misma responsable no es quien la escribió.
	sibling := issues.LeftBy{ID: eva.ID, Owner: e.ana.ID, Name: "otro", Agent: true}
	unprove := func(by issues.LeftBy, maintains bool) error {
		return e.svc.Unprove(ctx, e.cp, by, onIssue, maintains)
	}
	two := func() {
		e.prove(t, onIssue, issues.ProofIn{What: "uno"})
		e.prove(t, onIssue, issues.ProofIn{What: "dos"})
	}

	if err := unprove(e.person(), true); !errors.Is(err, issues.ErrNotFound) {
		t.Fatalf("sin prueba: %v", err)
	}
	two()
	for name, by := range map[string]issues.LeftBy{"desconocida": stranger, "otro agente": sibling} {
		if err := unprove(by, false); !errors.Is(err, issues.ErrLeftForbidden) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if got := e.proof(t, onIssue); got.Rev != 2 {
		t.Fatalf("tras los «no»: %+v", got)
	}

	// La quita el agente que la escribió: se esconde, y la versión anterior no vuelve.
	if err := unprove(e.agentBy(), false); err != nil {
		t.Fatal(err)
	}
	if total, visible := e.proofRows(t); total != 2 || visible != 0 {
		t.Fatalf("escondida: %d filas, %d a la vista", total, visible)
	}
	if got := e.proof(t, onIssue); got.State != issues.ProofNone {
		t.Fatalf("tras esconder: %+v", got)
	}
	if listed, err := e.svc.ProofsOnChanges(ctx, e.cp, []int64{1, 2}); err != nil || len(listed) != 0 {
		t.Fatalf("escondida en la lista: %+v %v", listed, err)
	}

	// La responsable del agente la borra, con sus versiones (también las escondidas).
	two()
	if err := unprove(e.person(), false); err != nil {
		t.Fatal(err)
	}
	if total, _ := e.proofRows(t); total != 0 {
		t.Fatalf("borrada: quedan %d filas", total)
	}
	if got := e.proof(t, onIssue); got.State != issues.ProofNone {
		t.Fatalf("tras borrar: %+v", got)
	}

	// Quien mantiene el proyecto quita la de otro.
	two()
	if err := unprove(stranger, true); err != nil {
		t.Fatal(err)
	}
	if got := e.proof(t, onIssue); got.State != issues.ProofNone {
		t.Fatalf("quien mantiene: %+v", got)
	}
}

func TestPruebaDePedidoAutomatico(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.land(t, 1, "land", "uno", "tarea", nil)
	e.land(t, 2, "land", "dos", "", nil)
	ref := issues.LeftRef{Change: 1}
	e.leave(t, ref, "despues.png", pngPrueba("x"))
	got := e.prove(t, ref, issues.ProofIn{What: "x", Shots: []issues.ProofShotIn{{After: "despues.png"}}})
	if got.State != issues.ProofCurrent || !slices.Equal(got.Changes, []uint64{1, 2}) || len(got.Shots) != 1 {
		t.Fatalf("automático: %+v", got)
	}
	// Desde cualquiera de sus cambios es el mismo pedido.
	if got := e.proof(t, issues.LeftRef{Change: 2}); got.Rev != 1 || got.State != issues.ProofCurrent {
		t.Fatalf("por @2: %+v", got)
	}
	e.land(t, 3, "land", "tres", "", nil)
	if got := e.proof(t, ref); got.State != issues.ProofOutdated || !slices.Equal(got.Missing, []uint64{3}) {
		t.Fatalf("entró @3: %+v", got)
	}
	if got := e.prove(t, issues.LeftRef{Change: 3}, issues.ProofIn{What: "y"}); got.Rev != 2 || !slices.Equal(got.Changes, []uint64{1, 2, 3}) {
		t.Fatalf("segunda por @3: %+v", got)
	}
	if _, err := e.svc.Proof(ctx, e.cp, issues.LeftRef{Change: 99}); !errors.Is(err, issues.ErrNotFound) {
		t.Fatalf("un @N que no hay: %v", err)
	}
}

func TestPruebaNoSaleDeSuProyecto(t *testing.T) {
	e := withRequest(t)
	ctx := context.Background()
	p2, other := e.second(t)
	if _, err := e.svc.Create(ctx, other, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Allí"}); err != nil {
		t.Fatal(err)
	}
	e.landIn(t, p2.ID, 1, "land", "allí", nil)
	e.prove(t, onIssue, issues.ProofIn{What: "de aquí"})
	for _, ref := range []issues.LeftRef{onIssue, {Change: 1}} {
		if got, err := e.svc.Proof(ctx, other, ref); err != nil || got.State != issues.ProofNone {
			t.Fatalf("en el otro %+v: %+v %v", ref, got, err)
		}
		if err := e.svc.Unprove(ctx, other, e.person(), ref, true); !errors.Is(err, issues.ErrNotFound) {
			t.Fatalf("quitar desde el otro: %v", err)
		}
	}
	if got, err := e.svc.ProofsOnChanges(ctx, other, []int64{1, 2}); err != nil || len(got) != 0 {
		t.Fatalf("lista del otro: %+v %v", got, err)
	}
	if got := e.proof(t, onIssue); got.What != "de aquí" {
		t.Fatalf("sigue aquí: %+v", got)
	}
}

func TestPruebasPorCambio(t *testing.T) {
	e := withRequest(t)
	ctx := context.Background()
	e.prove(t, onIssue, issues.ProofIn{What: "los dos"})
	of := int64(1)
	e.land(t, 3, "revert", "revierte @1", "", &of)
	got, err := e.svc.ProofsOnChanges(ctx, e.cp, []int64{1, 2, 9})
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if !slices.Equal(got[1].Reverted, []uint64{1}) || got[1].State != issues.ProofCurrent {
		t.Fatalf("@1: %+v", got[1])
	}
	// Una versión nueva sustituye a la anterior también para los @N que ya no cubre.
	e.prove(t, onIssue, issues.ProofIn{What: "solo @2", Changes: []uint64{2}})
	got, err = e.svc.ProofsOnChanges(ctx, e.cp, []int64{1, 2})
	if err != nil || len(got) != 1 || got[2].Rev != 2 || got[2].What != "solo @2" || got[2].State != issues.ProofCurrent {
		t.Fatalf("la versión vieja sigue saliendo: %+v %v", got, err)
	}
	of2 := int64(2)
	e.land(t, 4, "revert", "revierte @2", "", &of2)
	if got, err = e.svc.ProofsOnChanges(ctx, e.cp, []int64{2}); err != nil || got[2].State != issues.ProofReverted {
		t.Fatalf("deshecho: %+v %v", got, err)
	}

	// Muchas versiones más nuevas de otros pedidos no dejan sin prueba a un cambio más viejo.
	for i := range 250 {
		n := int32(100 + i/20)
		if _, err := e.q.InsertRequestProof(ctx, store.InsertRequestProofParams{ProjectID: e.proj.ID, IssueNumber: &n, Rev: int32(i%20 + 1),
			What: "otra", Shots: []byte("[]"), Changes: []int64{50}, CreatedByName: "robot"}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err = e.svc.ProofsOnChanges(ctx, e.cp, []int64{2, 50}); err != nil || got[2].What != "solo @2" || got[50].What != "otra" {
		t.Fatalf("con 250 más nuevas: @2 %q, @50 %q, %v", got[2].What, got[50].What, err)
	}
}

// Lo que parece una clave en lo escrito llega tapado a quien no es miembro; el miembro lo ve como se escribió.
func TestPruebaTapadaAQuienNoEsMiembro(t *testing.T) {
	e := withRequest(t)
	ctx := context.Background()
	token := "gh" + "p_" + strings.Repeat("Ab3dE7hJ9k", 4)[:36]
	e.leave(t, onIssue, "despues.png", pngPrueba("x"))
	in := issues.ProofIn{What: "entra con " + token, TryURL: "https://example.com/?t=" + token,
		Shots: []issues.ProofShotIn{{Caption: "con " + token, After: "despues.png"}}}
	e.prove(t, onIssue, in)
	outside := tapado.ConFuera(ctx, func(context.Context, uuid.UUID) bool { return true })
	inside := tapado.ConFuera(ctx, func(context.Context, uuid.UUID) bool { return false })
	read := func(ctx context.Context) []issues.Proof {
		t.Helper()
		one, err := e.svc.Proof(ctx, e.cp, onIssue)
		if err != nil {
			t.Fatal(err)
		}
		many, err := e.svc.ProofsOnChanges(ctx, e.cp, []int64{1})
		if err != nil {
			t.Fatal(err)
		}
		return []issues.Proof{one, many[1]}
	}
	for _, x := range read(outside) {
		for _, got := range []string{x.What, x.TryURL, x.Shots[0].Caption} {
			if strings.Contains(got, token[4:20]) || !strings.Contains(got, "[clave tapada: ") {
				t.Fatalf("de fuera, sin tapar: %q", got)
			}
		}
	}
	for _, x := range read(inside) {
		if x.What != in.What || x.TryURL != in.TryURL || x.Shots[0].Caption != in.Shots[0].Caption {
			t.Fatalf("miembro: %+v", x)
		}
	}
}

// Quitar lo dejado o su prueba deja sin efecto el archivo del proyecto ya preparado, que lo lleva.
func TestQuitarLoDejadoCaducaLoExportado(t *testing.T) {
	e := withRequest(t)
	ctx := context.Background()
	ready := func() {
		t.Helper()
		if _, err := e.pool.Exec(ctx, `INSERT INTO project_exports (project_id, requested_by, state, expires_at)
			VALUES ($1, $2, 'ready', now() + interval '1 day')`, e.cp.ID, e.ana.ID); err != nil {
			t.Fatal(err)
		}
	}
	left := func() (n int) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM project_exports WHERE state = 'ready'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	f := e.leave(t, onIssue, "informe.txt", []byte("uno"))
	e.prove(t, onIssue, issues.ProofIn{What: "queda"})
	ready()
	if _, err := e.svc.Unleave(ctx, e.cp, e.person(), f.ID, false); err != nil {
		t.Fatal(err)
	}
	if n := left(); n != 0 {
		t.Errorf("tras quitar el archivo quedan %d exportaciones listas", n)
	}
	ready()
	if err := e.svc.Unprove(ctx, e.cp, e.person(), onIssue, false); err != nil {
		t.Fatal(err)
	}
	if n := left(); n != 0 {
		t.Errorf("tras quitar la prueba quedan %d exportaciones listas", n)
	}
}
