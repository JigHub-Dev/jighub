package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/store"
)

func hacerPublicoParaCola(t *testing.T, e *env) {
	t.Helper()
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
}

// La cola tiene pantalla propia: el lote en curso con su fase, quién espera con su puesto, los últimos lotes y los números.
func TestQueuePageShowsRunningWaitingAndRecentBatches(t *testing.T) {
	vivoQueueSlow.Store(false)
	e := newVivoEnv(t)
	e.login(t)
	w := e.get(t, "/equipo/jig/cola")
	if w.Code != 200 {
		t.Fatalf("cola: %d", w.Code)
	}
	b := body(w)
	mustContain(t, "cola de un miembro", b,
		"Cola de land", "Lote en curso", "compilando ahora", "migrar la autenticación", // el lote en curso (batch 9) y su fase
		"Esperando su turno", "tocar pagos", `aria-label="Puesto 1"`, "espera 4,0 s", // bea espera en el puesto 1
		"Últimos lotes", `id="lote-8"`, `id="lote-7"`, `id="lote-6"`, // un ancla por lote, para enlazar desde la ficha
		`href="/equipo/jig/cambio/2"`, `href="/equipo/jig/cambio/3"`,
		"choque", "no compiló", "romper la compilación", "cris", // quién chocó o no compiló, con su tarea
		"Que el agente haga jig sync", "No compiló al unirlo", // y por qué
		"Entraron limpios", "1 de 3", // solo el lote 7 entró sin ningún miembro caído
		"Con choque", "33 %", // el lote 8 tuvo un choque de tres
		"Duración mediana", "900 ms", // 100, 900 y 3000 ms
		`href="/equipo/jig/cola"`, // la pestaña de la navegación del proyecto
		`data-vivo-sse="/equipo/jig/eventos"`, `hx-get="/equipo/jig/cola/vivo"`)
	if strings.Contains(b, "atascado") {
		t.Error("con un lote de 1,5 s y una espera de 4 s no hay nada atascado")
	}
	// El fragmento que sondea la pantalla trae la misma zona viva, sin la página entera.
	f := body(e.get(t, "/equipo/jig/cola/vivo"))
	if !strings.Contains(f, `id="cola-viva"`) || strings.Contains(f, "<html") {
		t.Errorf("el fragmento vivo debe ser solo la zona viva: %.200s", f)
	}
}

// Pasados 10 minutos, el lote y quien espera se marcan como atascados en la pantalla (el aviso lo publica el Watcher).
func TestQueuePageMarksStuckBatchAndWaiter(t *testing.T) {
	vivoQueueSlow.Store(true)
	t.Cleanup(func() { vivoQueueSlow.Store(false) })
	e := newVivoEnv(t)
	e.login(t)
	b := body(e.get(t, "/equipo/jig/cola"))
	mustContain(t, "cola atascada", b, "atascado", "Lleva más de 10 min")
}

// Quien no es miembro no ve la cola: ni quién espera, ni tareas, ni quién chocó (como el Enjambre).
func TestQueuePageHiddenFromAnonymous(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	hacerPublicoParaCola(t, e)
	e.cookie = nil
	w := e.get(t, "/equipo/jig/cola")
	if w.Code != 200 {
		t.Fatalf("cola de un anónimo en un proyecto público: %d", w.Code)
	}
	b := body(w)
	if !strings.Contains(b, "solo lo ve quien es miembro") {
		t.Error("el anónimo debe ver por qué no hay cola")
	}
	for _, leak := range []string{"tocar pagos", "migrar la autenticación", "romper la compilación", `id="lote-8"`, "Esperando su turno", "Últimos lotes"} {
		if strings.Contains(b, leak) {
			t.Errorf("el anónimo no debe ver %q", leak)
		}
	}
	if f := body(e.get(t, "/equipo/jig/cola/vivo")); strings.Contains(f, "tocar pagos") || strings.Contains(f, `id="lote-8"`) {
		t.Error("el fragmento vivo tampoco enseña la cola a un anónimo")
	}
}

// El Enjambre ya no repite la cola: es un resumen con enlace a la pantalla Cola (una sola vía).
func TestSwarmOnlySummarisesTheQueue(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	b := body(e.get(t, "/equipo/jig/enjambre"))
	mustContain(t, "enjambre", b, "Cola de land", "Ver la cola", `href="/equipo/jig/cola"`, "compilando ahora", "esperando", "Último lote")
	for _, dup := range []string{"Esperando su turno", "Últimos lotes", "Cola de land y lotes"} {
		if strings.Contains(b, dup) {
			t.Errorf("el Enjambre no debe repetir el detalle de la cola: %q", dup)
		}
	}
}

// La ficha de un cambio que entró en un lote enlaza con la cola mientras ese lote siga entre los recientes; el anónimo lo lee sin enlace.
func TestChangePageLinksItsBatch(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	b := body(e.get(t, "/equipo/jig/cambio/3"))
	mustContain(t, "ficha de @3", b, `href="/equipo/jig/cola#lote-8"`, "Entró en el lote de 2 cambios")
	// @2 no pasó por un lote que jigd recuerde: sin fila de lote.
	if b := body(e.get(t, "/equipo/jig/cambio/2")); strings.Contains(b, "Entró en el lote") || strings.Contains(b, "/cola#lote") {
		t.Error("un cambio sin lote no muestra la fila Lote")
	}
	hacerPublicoParaCola(t, e)
	e.cookie = nil
	b = body(e.get(t, "/equipo/jig/cambio/3"))
	if strings.Contains(b, "/cola#lote") {
		t.Error("el anónimo no recibe el enlace a la cola")
	}
	if !strings.Contains(b, "Entró en el lote de 2 cambios") {
		t.Error("el anónimo sí lee que entró en un lote de 2 cambios")
	}
}
