package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// El cronograma por la web: quien lee todo ve fechas, hitos y dependencias; quien no lee un proyecto no ve de él ni filas, ni
// hitos, ni fechas, ni cuántos hay.
func TestCronogramaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	q := store.New(e.pl)
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	user, err := q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	c := conv.New(e.pl, q)
	lab := labels.New(q, c)
	iss := issues.New(e.pl, q, c, lab)
	svc := boards.New(e.pl, q, iss, lab)
	actor := conv.User(user.ID, user.Handle)
	b, err := svc.Create(ctx, org.ID, actor, boards.BoardInput{Title: "Plan", Visibility: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	date, err := svc.AddField(ctx, b, boards.FieldInput{Name: "Entrega", Kind: boards.KindDate})
	if err != nil {
		t.Fatal(err)
	}
	project := func(slug, visibility string) conv.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		return conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: slug}
	}
	open, secret := project("acuario", "public"), project("secreto", "private")
	add := func(p conv.Project, title, mile, due, when string) string {
		i, err := iss.Create(ctx, p, actor, issues.CreateInput{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if mile != "" {
			m, err := iss.CreateMilestone(ctx, p, actor, issues.MilestoneInput{Title: mile, Due: due})
			if err != nil {
				t.Fatal(err)
			}
			if err := iss.SetMilestone(ctx, p, i.Number, actor, &m.ID); err != nil {
				t.Fatal(err)
			}
		}
		id, err := svc.AddIssue(ctx, b, p.ID, i.Number, actor)
		if err != nil {
			t.Fatal(err)
		}
		if when != "" {
			if err := svc.SetValue(ctx, b, id, date.ID, when, "ana"); err != nil {
				t.Fatal(err)
			}
		}
		return id.String()
	}
	add(open, "Publicar la puja", "Versión uno", "2027-03-01", "")
	add(open, "Arreglar el cierre", "", "", "2027-04-01")
	hidden := add(secret, "Plan confidencial", "Lanzamiento reservado", "2031-07-09", "")
	add(secret, "Pieza reservada", "", "", "2032-05-05")
	if err := iss.AddBlocker(ctx, open, 1, actor, 2); err != nil {
		t.Fatal(err)
	}
	if err := iss.AddBlocker(ctx, secret, 1, actor, 2); err != nil {
		t.Fatal(err)
	}
	view, err := svc.AddView(ctx, b, "Plan en el tiempo", boards.LayoutRoadmap, boards.ViewConfig{})
	if err != nil {
		t.Fatal(err)
	}
	path := "/equipo/tableros/1?v=" + view.ID.String()

	all := body(e.get(t, path))
	for _, want := range []string{"Línea de tiempo", "acuario#1", "secreto#1", "Lanzamiento reservado", `datetime="2031-07-09"`, `datetime="2032-05-05"`,
		"Espera a", "acaba después", "Cambiar fechas", `datetime="2027-03-01"`,
		// Las dependencias: flecha discontinua (acaban después) y el aviso escrito.
		"tb-tl-punta", "tb-tl-choca", "las fechas no cuadran", "2 ítems tienen fechas que no cuadran"} {
		if !strings.Contains(all, want) {
			t.Fatalf("el cronograma no tiene %q: %s", want, all[:min(len(all), 500)])
		}
	}
	if strings.Contains(all, "style=") {
		t.Fatal("la política de seguridad no admite estilos en línea")
	}
	// El control de fecha trae la fecha guardada como la entiende el navegador: guardar sin tocarla no la borra.
	if !strings.Contains(all, `type="date" value="2032-05-05"`) {
		t.Fatal("el formulario de fecha trae la fecha guardada")
	}
	// Sin arrastrar: el formulario cambia la fecha y vuelve al cronograma.
	w := e.post(t, "/equipo/tableros/1/items/"+hidden+"/valor", url.Values{"campo": {date.ID.String()}, "valor": {"2031-08-01"}, "volver": {path}}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != path {
		t.Fatalf("cambiar la fecha: %d %s", w.Code, w.Header().Get("Location"))
	}

	// Sin sesión, un tablero público: solo el proyecto público.
	if _, err := q.UpdateBoard(ctx, store.UpdateBoardParams{ID: b.ID, Title: b.Title, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	w = e.get(t, path)
	if w.Code != http.StatusOK {
		t.Fatalf("tablero público sin sesión: %d", w.Code)
	}
	anon := body(w)
	for _, want := range []string{"acuario#1", "Versión uno", "Espera a", "2 ítems, 0 cerrados", "tb-tl-punta", "1 ítem tiene fechas que no cuadran"} {
		if !strings.Contains(anon, want) {
			t.Fatalf("sin sesión falta %q: %s", want, anon[:min(len(anon), 500)])
		}
	}
	for _, no := range []string{"secreto#", "Plan confidencial", "Pieza reservada", "Lanzamiento reservado", "2031-07-09", "2031-08-01", "2032-05-05", hidden, "ítems ocultos", "ítem oculto", "Cambiar fechas"} {
		if strings.Contains(anon, no) {
			t.Fatalf("sin sesión asoma %q", no)
		}
	}
}

// Inicio y fin propios, y las filas de la tabla: el inicio se elige en la vista (sin campos de fecha no aparece nada nuevo) y
// las filas solo se pueden mover en el orden manual y por quien cambia el tablero.
func TestCronogramaInicioYOrdenWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	q := store.New(e.pl)
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	user, err := q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	c := conv.New(e.pl, q)
	lab := labels.New(q, c)
	svc := boards.New(e.pl, q, issues.New(e.pl, q, c, lab), lab)
	actor := conv.User(user.ID, user.Handle)
	b, err := svc.Create(ctx, org.ID, actor, boards.BoardInput{Title: "Plan", Visibility: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := svc.AddDraft(ctx, b, "Pieza uno", "", actor)
	if err != nil {
		t.Fatal(err)
	}
	road, err := svc.AddView(ctx, b, "Tiempo", boards.LayoutRoadmap, boards.ViewConfig{})
	if err != nil {
		t.Fatal(err)
	}
	table, err := svc.AddView(ctx, b, "Filas", boards.LayoutTable, boards.ViewConfig{})
	if err != nil {
		t.Fatal(err)
	}
	roadPath := "/equipo/tableros/1?v=" + road.ID.String()
	tablePath := "/equipo/tableros/1?v=" + table.ID.String()
	if got := body(e.get(t, roadPath)); strings.Contains(got, "tb-inicio") {
		t.Fatal("un tablero sin campos de fecha se ve igual que antes")
	}
	start, err := svc.AddField(ctx, b, boards.FieldInput{Name: "Arranque", Kind: boards.KindDate})
	if err != nil {
		t.Fatal(err)
	}
	end, err := svc.AddField(ctx, b, boards.FieldInput{Name: "Objetivo", Kind: boards.KindDate})
	if err != nil {
		t.Fatal(err)
	}
	for f, v := range map[uuid.UUID]string{start.ID: "2027-03-01", end.ID: "2027-03-20"} {
		if err := svc.SetValue(ctx, b, draft, f, v, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	got := body(e.get(t, roadPath+"&f=1&inicio="+start.ID.String()))
	for _, want := range []string{"1 mar – 20 mar 2027", `datetime="2027-03-20"`, `type="date" value="2027-03-01"`, `type="date" value="2027-03-20"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("con inicio falta %q", want)
		}
	}
	if got := body(e.get(t, tablePath)); !strings.Contains(got, `data-fila="`+draft.String()+`"`) || !strings.Contains(got, "data-tb-asa") {
		t.Fatal("en el orden manual las filas se mueven")
	}
	if got := body(e.get(t, tablePath+"&f=1&orden=titulo")); strings.Contains(got, "data-tb-asa") {
		t.Fatal("ordenada por una columna no se mueve")
	}
	if _, err := q.UpdateBoard(ctx, store.UpdateBoardParams{ID: b.ID, Title: b.Title, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	if got := body(e.get(t, tablePath)); !strings.Contains(got, "Pieza uno") || strings.Contains(got, "data-tb-asa") || strings.Contains(got, "data-fila") {
		t.Fatal("sin permiso no se mueve")
	}
}
