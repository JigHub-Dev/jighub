package web_test

import (
	"strconv"
	"strings"
	"testing"

	"jighub/internal/store"
)

func (b *bandeja) sql(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := b.e.pl.Exec(b.ctx, query, args...); err != nil {
		t.Fatal(err)
	}
}

// Un guardado antiguo queda fuera del recorte de la lista y aun así sale en «Guardados».
func TestSavedViewKeepsOldNoticeBeyondListLimit(t *testing.T) {
	b := newBandeja(t)
	old := b.add(t, b.p, "incidente", "Guardado de hace meses")
	// Informativo: lo que pide algo se conserva en la lista aunque sea viejo (paramirar_muchos.go).
	b.sql(t, `UPDATE notifications SET saved_at = now(), updated_at = now() - interval '90 days', urgency = 'resumen' WHERE id = $1`, old.ID)
	b.sql(t, `INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title)
		SELECT $1, $2, 'incidente', 'inmediata', 'r' || i, 'Relleno ' || i FROM generate_series(1, 205) i`, b.u.ID, b.p.ID)

	if strings.Contains(b.page(t, "?n=-"), "Guardado de hace meses") {
		t.Fatal("la prueba necesita que el antiguo caiga fuera de la lista principal")
	}
	if !strings.Contains(b.page(t, ""), "tipo=guardados") {
		t.Error("la pestaña Guardados sale aunque lo guardado esté fuera del recorte")
	}
	if g := b.page(t, "?tipo=guardados"); !strings.Contains(g, "Guardado de hace meses") || strings.Contains(g, "Relleno 1<") {
		t.Error("Guardados enseña el antiguo y nada más")
	}
}

func TestSavedViewPagesAndFollowsSelection(t *testing.T) {
	b := newBandeja(t)
	var all []store.Notification
	for i := 1; i <= 52; i++ {
		n := b.add(t, b.p, "incidente", "Guardado número "+strconv.Itoa(i)+".")
		b.sql(t, `UPDATE notifications SET saved_at = now(), updated_at = now() - make_interval(mins => $2) WHERE id = $1`, n.ID, i)
		all = append(all, n)
	}
	first := b.page(t, "?tipo=guardados")
	if !strings.Contains(first, "Página siguiente") || strings.Contains(first, "Guardado número 51.") {
		t.Error("la primera página corta en 50 y ofrece la siguiente")
	}
	for name, query := range map[string]string{"por página": "?tipo=guardados&pag=2", "por el aviso elegido": "?tipo=guardados&n=" + key(all[50])} {
		if p := b.page(t, query); !strings.Contains(p, "Guardado número 51.") || !strings.Contains(p, "Página anterior") {
			t.Errorf("%s: falta la segunda página", name)
		}
	}
	if !strings.Contains(b.page(t, "?tipo=guardados&pag=999"), "Guardado número 52.") {
		t.Error("una página de más enseña la última")
	}
}

// Lo que el sistema cierra solo sigue en «Guardados» y se puede quitar; lo de un proyecto que ya no se lee no se ve.
func TestSavedViewClosedByItselfAndUnreadableProject(t *testing.T) {
	b := newBandeja(t)
	n := b.add(t, b.p, "incidente", "Se cerró solo")
	b.sql(t, `UPDATE notifications SET saved_at = now(), state = 'hecha', done_at = now() WHERE id = $1`, n.ID)
	g := b.page(t, "?tipo=guardados&n="+key(n))
	if !strings.Contains(g, "Se cerró solo") || !strings.Contains(g, "/para-mirar/"+key(n)+"/guardar") {
		t.Fatal("sigue en Guardados y se puede quitar")
	}
	post(t, b.e, "/para-mirar/"+key(n)+"/guardar", "guardar=0")
	if strings.Contains(b.page(t, "?tipo=guardados"), "Se cerró solo") {
		t.Error("quitado, ya no sale")
	}

	hidden := b.add(t, b.p2, "incidente", "De un proyecto que ya no lee")
	b.sql(t, `UPDATE notifications SET saved_at = now() WHERE id = $1`, hidden.ID)
	// Deja de ser de la organización: el proyecto privado ya no se lee.
	b.sql(t, `DELETE FROM org_members WHERE user_id = $1`, b.u.ID)
	if strings.Contains(b.page(t, "?tipo=guardados"), "De un proyecto que ya no lee") {
		t.Error("sin acceso no se ve lo guardado")
	}
}
