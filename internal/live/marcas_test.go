package live

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

func marca(epoch string, seq int64) map[string]any {
	return map[string]any{"principal": map[string]any{"epoch": epoch, "seq": seq}}
}

// compara pregunta las marcas a jig y dice si a la escena le toca leerse entera.
func (e *escena) compara(t *testing.T) bool {
	t.Helper()
	all, offered, err := e.w.JD.DiaryMarks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	e.w.compareDiaries(all, offered)
	_, later, _ := e.w.waiting(e.p.ID)
	return later == readAll
}

// lee da el paso que toca, con turno.
func (e *escena) lee(t *testing.T) {
	t.Helper()
	if err := e.w.step(context.Background(), e.p, e.w.take(e.p.ID, true)); err != nil {
		t.Fatal(err)
	}
}

// arranca es otro proceso de jighub sobre la misma base y el mismo jig.
func (e *escena) arranca(version string) (same bool) {
	e.w = &Watcher{Q: e.q, JD: e.w.JD, Hub: e.w.Hub, OrgSlug: "equipo", Fast: time.Millisecond, Version: version, round: make(chan struct{}, 1)}
	e.w.recall(context.Background())
	e.w.listen(e.p, e.b.kick)
	same = e.w.remember(e.p.ID)
	e.w.checkAll()
	return same
}

// Con la marca del diario, un arranque y un repaso solo leen el proyecto que cambió.
func TestSoloSeLeeElProyectoCuyoDiarioSeMovio(t *testing.T) {
	e := nuevaEscena(t)
	e.jig.with(func() { e.jig.marks = marca("e1", 5) })
	e.arranca("v1")
	if !e.compara(t) {
		t.Fatal("de lo que no hay nada guardado se lee todo")
	}
	e.lee(t)
	if e.compara(t) {
		t.Fatal("leído y sin moverse, el repaso no lo vuelve a leer")
	}
	if !e.arranca("v1") || e.compara(t) {
		t.Fatal("tras un arranque no se lee lo que ya se leyó")
	}
	if same := e.arranca("v2"); same || e.compara(t) {
		t.Fatal("otra versión no lo lee al arrancar, pero tiene que saberlo para leerlo en el primer repaso")
	}
	e.jig.with(func() { e.jig.marks = marca("e1", 6) })
	if !e.compara(t) {
		t.Fatal("el diario avanzó y nadie lo trajo: se lee")
	}
	e.lee(t)
	e.jig.with(func() { e.jig.marks = marca("e2", 6) })
	if !e.compara(t) {
		t.Fatal("con otra época se lee entero")
	}
	e.lee(t)
	e.jig.with(func() { e.jig.marks["v9"] = map[string]any{"epoch": "x", "seq": 0} })
	if !e.compara(t) {
		t.Fatal("con un tronco que no se conocía se lee")
	}
	e.lee(t)
	e.jig.with(func() { e.jig.marks = marca("e2", 2) })
	e.w.checkAll()
	if !e.compara(t) {
		t.Fatal("un jig que volvió atrás se lee")
	}
}

// Lo que trajo el flujo cuenta como visto; un acceso no cuenta, y tras un hueco no se sabe.
func TestElFlujoMueveLaMarca(t *testing.T) {
	e := nuevaEscena(t)
	e.jig.with(func() { e.jig.marks = marca("e1", 5) })
	e.arranca("v1")
	e.compara(t)
	e.lee(t)
	e.jig.with(func() { e.jig.marks = marca("e1", 7) })
	if err := e.aviso(jigd.Event{Type: "note_added", Seq: 7}, jigd.Event{Type: "access", Seq: 9}); err != nil {
		t.Fatal(err)
	}
	if e.compara(t) {
		t.Fatal("lo del 7 ya se leyó por su aviso")
	}
	if e.arranca("v1"); e.compara(t) {
		t.Fatal("y quedó guardado, sin contar el acceso")
	}
	if err := e.aviso(jigd.Event{Type: "reset"}); err != nil {
		t.Fatal(err)
	}
	if !e.compara(t) {
		t.Fatal("tras un hueco se comprueba")
	}
}

// Si el proceso acaba antes de leer lo que cambió, o alguien sigue trabajando, el siguiente arranque lo lee.
func TestLoQueNoSeAcaboDeLeerNoSeDaPorLeido(t *testing.T) {
	e := nuevaEscena(t)
	e.jig.with(func() { e.jig.marks = marca("e1", 5) })
	e.arranca("v1")
	e.compara(t)
	if err := e.aviso(jigd.Event{Type: "note_added", Seq: 5}); err != nil { // con la lectura entera todavía en la cola
		t.Fatal(err)
	}
	e.arranca("v1")
	if !e.compara(t) {
		t.Fatal("la lectura entera seguía pendiente")
	}
	e.jig.with(func() { e.jig.broken = map[string]bool{"board": true} })
	if err := e.w.step(context.Background(), e.p, e.w.take(e.p.ID, true)); err == nil {
		t.Fatal("el tablero estaba roto")
	}
	e.arranca("v1")
	if !e.compara(t) {
		t.Fatal("una lectura a medias no cuenta")
	}
	e.jig.with(func() {
		e.jig.broken, e.jig.folder = nil, map[string]any{"folder": "jig-01", "state": "busy", "agent": "robot"}
	})
	e.lee(t)
	e.arranca("v1")
	if !e.compara(t) {
		t.Fatal("con alguien trabajando hay que volver a mirarlo: una parada no la avisa el diario")
	}
}

// Un jigd que no da la marca se lee como siempre: entero al arrancar y al perder el hilo, y no en cada comparación.
func TestSinMarcaSeLeeTodo(t *testing.T) {
	e := nuevaEscena(t)
	e.arranca("v1")
	if !e.compara(t) || e.w.marked.Load() {
		t.Fatal("al arrancar se lee entero")
	}
	e.lee(t)
	if e.compara(t) {
		t.Fatal("lo pedido ya se leyó")
	}
	e.w.checkAll()
	if !e.compara(t) {
		t.Fatal("al perder el hilo se lee entero")
	}
}

// Lo que no se lee porque no cambió se confirma, para que la pantalla de su organización no diga que no hay datos.
func TestLoQueNoCambioSeConfirma(t *testing.T) {
	e := nuevaEscena(t)
	e.jig.with(func() { e.jig.marks = marca("e1", 5) })
	e.arranca("v1")
	e.compara(t)
	e.lee(t)
	e.arranca("v1")
	var still []uuid.UUID
	e.w.OnStill = func(_ context.Context, ids []uuid.UUID) { still = ids }
	e.w.confirm(context.Background())
	if still != nil {
		t.Fatal("sin comparar todavía no se sabe")
	}
	e.compara(t)
	e.w.confirm(context.Background())
	if !slices.Equal(still, []uuid.UUID{e.p.ID}) {
		t.Fatalf("confirmados: %v", still)
	}
}

// Las subidas se dicen a quien reparte el espacio en cuanto llega su aviso, y al perder el hilo que mire todas.
func TestLosAvisosDeSubidaLlegan(t *testing.T) {
	var told []string
	w := &Watcher{OnUpload: func(p string) { told = append(told, p) }}
	w.listen(store.Project{ID: uuid.New(), JigdProject: "a"}, make(chan struct{}, 1))
	for _, ev := range []jigd.Event{{Project: "a", Type: "upload_started"}, {Project: "a", Type: "note_added"}, {Project: "a", Type: "upload_ended"}, {Type: "reset"}} {
		_ = w.deliver(ev)
	}
	if !slices.Equal(told, []string{"a", "a", ""}) {
		t.Fatalf("avisado: %q", told)
	}
}

// El Watcher entero: al arrancar pregunta una vez hasta dónde llega cada diario y no lee el proyecto que no cambió; al perder el
// hilo lo comprueba y lee el que sí.
func TestAlArrancarNoSeLeeLoQueNoCambio(t *testing.T) {
	e := nuevaEscena(t)
	e.jig.with(func() { e.jig.marks = marca("e1", 5) })
	e.arranca("v1")
	e.compara(t)
	e.lee(t)
	e.jig.preguntado()
	w := &Watcher{Q: e.q, JD: e.w.JD, Hub: e.w.Hub, OrgSlug: "equipo", Version: "v1"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); w.Run(ctx) }()
	defer func() { cancel(); <-done }()
	aguarda(t, "no preguntó por las marcas", w.marked.Load)
	time.Sleep(5 * turnEvery) // lo que tardaría en tocarle el turno
	asked := e.jig.preguntado()
	if !slices.Contains(asked, "projects") || slices.Contains(asked, "folders") {
		t.Fatalf("sin cambios solo se piden las marcas: %v", asked)
	}
	e.jig.with(func() { e.jig.marks = marca("e1", 6) })
	w.checkAll()
	aguarda(t, "lo que cambió no se leyó", func() bool { return slices.Contains(e.jig.preguntado(), "folders") })
}
