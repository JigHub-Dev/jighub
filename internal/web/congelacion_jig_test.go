package web_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/jigd"
)

// jigVentanas es un jigd de juguete para las ventanas: guarda las que le ponen y puede dejar de contestar.
type jigVentanas struct {
	mu     sync.Mutex
	down   bool
	except bool // anuncia `freeze_except`
	next   uint64
	have   map[uint64]jigd.JigFreeze
}

func (j *jigVentanas) FreezeWindows(context.Context) (bool, error) { return true, nil }

func (j *jigVentanas) FreezeExcept(context.Context) (bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.except, nil
}

func (j *jigVentanas) Freezes(context.Context, string) ([]jigd.JigFreeze, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.down {
		return nil, jigd.ErrUnavailable
	}
	var out []jigd.JigFreeze
	for _, f := range j.have {
		out = append(out, f)
	}
	return out, nil
}

func (j *jigVentanas) SetFreeze(_ context.Context, _ string, f jigd.JigFreeze) (jigd.JigFreeze, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.down {
		return jigd.JigFreeze{}, jigd.ErrUnavailable
	}
	j.next++
	f.ID = j.next
	j.have[f.ID] = f
	return f, nil
}

func (j *jigVentanas) RemoveFreeze(_ context.Context, _ string, id uint64) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.down {
		return jigd.ErrUnavailable
	}
	delete(j.have, id)
	return nil
}

func (j *jigVentanas) setDown(down bool) { j.mu.Lock(); j.down = down; j.mu.Unlock() }

// only es la única ventana que tiene jig; falla si hay otra cantidad.
func (j *jigVentanas) only(t *testing.T) jigd.JigFreeze {
	t.Helper()
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.have) != 1 {
		t.Fatalf("jig tiene %d ventanas: %+v", len(j.have), j.have)
	}
	for _, f := range j.have {
		return f
	}
	return jigd.JigFreeze{}
}

func TestLasVentanasPasanAJig(t *testing.T) {
	e := newSubEnv(t)
	ctx := context.Background()
	jig := &jigVentanas{down: true, have: map[uint64]jigd.JigFreeze{}}
	freeze := e.srv.Freeze()
	freeze.Jig, freeze.ByNetwork = jig, true
	const page = "/equipo/jig/congelacion"
	until := time.Now().UTC().Add(72 * time.Hour).Format("2006-01-02T15:04")
	syncAll := func() {
		t.Helper()
		if err := freeze.SyncAll(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Sin que jig conteste: se guarda y la pantalla dice que no está aplicada.
	expect(t, e.cpost(t, page, url.Values{"tronco": {"principal"}, "hasta": {until}, "motivo": {"cierre"}, "excepciones": {"ana"}}), http.StatusSeeOther)
	expect(t, e.get(t, page), 200, "Sin aplicar en jig", "se reintenta sola")

	jig.setDown(false)
	syncAll()
	if f := jig.only(t); f.Trunk != "principal" || f.Reason != "cierre" || len(f.Exempt) != 0 {
		t.Fatalf("en jig: %+v", f)
	}
	b := expect(t, e.get(t, page), 200, "Frena la web, la API y jig.")
	for _, gone := range []string{"Sin aplicar en jig", "solo queda el aviso", "lo que entre con jig no se frena"} {
		if strings.Contains(b, gone) {
			t.Errorf("sobra %q", gone)
		}
	}
	syncAll()
	if f := jig.only(t); f.ID != 1 {
		t.Fatalf("repetir no vuelve a ponerla: %+v", f)
	}

	// Un pase: jig deja pasar a esa cuenta, y deja de hacerlo al vencer.
	var id string
	if err := e.pl.QueryRow(ctx, `SELECT id::text FROM freeze_windows`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, page+"/"+id+"/pase", url.Values{"motivo": {"arreglo urgente"}}), http.StatusSeeOther)
	if f := jig.only(t); !slices.Equal(f.Exempt, []string{"ana"}) {
		t.Fatalf("con pase: %+v", f)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE freeze_passes SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	syncAll()
	if f := jig.only(t); len(f.Exempt) != 0 {
		t.Fatalf("pase vencido: %+v", f)
	}

	// Quitarla sin que jig conteste: la pantalla lo dice y la cola termina de quitarla.
	jig.setDown(true)
	expect(t, e.cpost(t, page+"/"+id+"/quitar", url.Values{}), http.StatusSeeOther)
	expect(t, e.get(t, page), 200, "Quitada, sin aplicar en jig")
	jig.setDown(false)
	syncAll()
	jig.mu.Lock()
	left := len(jig.have)
	jig.mu.Unlock()
	if left != 0 {
		t.Fatalf("siguen %d en jig", left)
	}
	if strings.Contains(body(e.get(t, page)), "Quitada, sin aplicar en jig") {
		t.Error("sigue saliendo como pendiente")
	}
}

// La de todo el proyecto deja fuera las propuestas solo si jigd lo entiende; la ya puesta se vuelve a poner cuando aparece.
func TestLasPropuestasQuedanFueraDeLaVentana(t *testing.T) {
	e := newSubEnv(t)
	jig := &jigVentanas{have: map[uint64]jigd.JigFreeze{}}
	freeze := e.srv.Freeze()
	freeze.Jig, freeze.ByNetwork = jig, true
	freeze.TrunkScope = func(context.Context) (bool, error) { return true, nil }
	const page = "/equipo/jig/congelacion"
	const closed, open = "cierra en jig también los troncos de las propuestas", "deja abiertos en jig los troncos de las propuestas"
	until := time.Now().UTC().Add(72 * time.Hour).Format("2006-01-02T15:04")
	expect(t, e.cpost(t, page, url.Values{"hasta": {until}, "motivo": {"cierre"}}), http.StatusSeeOther)
	if f := jig.only(t); f.Trunk != "" || len(f.Except) != 0 {
		t.Fatalf("sin la capacidad: %+v", f)
	}
	if b := expect(t, e.get(t, page), 200, closed); strings.Contains(b, open) {
		t.Error("promete las propuestas sin la capacidad")
	}

	jig.mu.Lock()
	jig.except = true
	jig.mu.Unlock()
	for range 2 { // la segunda pasada no la vuelve a poner
		if err := freeze.SyncAll(context.Background()); err != nil {
			t.Fatal(err)
		}
		if f := jig.only(t); f.ID != 2 || !slices.Equal(f.Except, []string{"propuesta/*"}) {
			t.Fatalf("con la capacidad: %+v", f)
		}
	}
	if b := expect(t, e.get(t, page), 200, open); strings.Contains(b, closed) {
		t.Error("sigue diciendo que las cierra")
	}
}

// Por el socket local jig no distingue a las personas: no va ninguna excepción y el pase no se abre.
func TestPorElSocketNoHayPases(t *testing.T) {
	e := newSubEnv(t)
	jig := &jigVentanas{have: map[uint64]jigd.JigFreeze{}}
	freeze := e.srv.Freeze()
	freeze.Jig, freeze.ByNetwork = jig, false
	const page = "/equipo/jig/congelacion"
	until := time.Now().UTC().Add(72 * time.Hour).Format("2006-01-02T15:04")
	expect(t, e.cpost(t, page, url.Values{"hasta": {until}, "motivo": {"cierre"}, "excepciones": {"ana"}}), http.StatusSeeOther)
	if f := jig.only(t); f.Trunk != "" || len(f.Exempt) != 0 {
		t.Fatalf("en jig: %+v", f)
	}
	expect(t, e.get(t, page), 200, "los pases no sirven")
	var id string
	if err := e.pl.QueryRow(context.Background(), `SELECT id::text FROM freeze_windows`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, page+"/"+id+"/pase", url.Values{"motivo": {"arreglo"}}), http.StatusSeeOther)
	if n := e.cuenta(t, `SELECT count(*) FROM freeze_passes`); n != 0 {
		t.Fatalf("se abrió un pase: %d", n)
	}
}
