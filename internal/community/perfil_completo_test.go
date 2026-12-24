package community_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

// star destaca directo en la base: aquí no se prueba el cupo de estrellas.
func (e *env) star(u store.User, p store.Project) error {
	_, err := e.pool.Exec(e.ctx, `INSERT INTO stars (user_id, project_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, u.ID, p.ID)
	return err
}

func TestEstadoDeCuentaSeValida(t *testing.T) {
	st, err := community.CleanStatus("  revisando   propuestas \n", " Ocupada ")
	if err != nil || st.Message != "revisando propuestas" || st.Availability != community.AvailBusy {
		t.Fatalf("normalizar: %+v %v", st, err)
	}
	if _, err := community.CleanStatus(strings.Repeat("a", 81), ""); !community.IsUser(err) {
		t.Errorf("más de 80 caracteres: %v", err)
	}
	if _, err := community.CleanStatus(strings.Repeat("ñ", 80), ""); err != nil {
		t.Errorf("80 letras con acento caben (se cuentan caracteres, no bytes): %v", err)
	}
	if _, err := community.CleanStatus("x", "ausente"); !community.IsUser(err) {
		t.Errorf("disponibilidad desconocida: %v", err)
	}
	if st, err := community.CleanStatus("", ""); err != nil || !st.Empty() {
		t.Errorf("vacío es válido: %+v %v", st, err)
	}
	if community.AvailabilityLabel(community.AvailAway) != "Fuera" || community.AvailabilityLabel("") != "" {
		t.Error("etiquetas de disponibilidad")
	}
}

func TestEnlacesPropiosSoloHttps(t *testing.T) {
	ok, err := community.CleanLink(" Mi   sitio ", "https://ana.example/perfil?x=1")
	if err != nil || ok.Label != "Mi sitio" || ok.URL != "https://ana.example/perfil?x=1" {
		t.Fatalf("válido: %+v %v", ok, err)
	}
	if l, err := community.CleanLink("Sitio", "HTTPS://Ana.Example/"); err != nil || !strings.HasPrefix(l.URL, "https://") {
		t.Errorf("el esquema se normaliza: %+v %v", l, err)
	}
	for _, bad := range []string{
		"javascript:alert(1)", "JaVaScRiPt:alert(1)", "data:text/html,<script>alert(1)</script>", "http://ana.example", "ftp://ana.example",
		"//ana.example", "ana.example", "https:ana.example", "https://", "https:///ruta", "https://user:clave@ana.example/",
		"https://ana.example/con espacio", "https://ana.example/\x00", "https://ana.example/\\x", "https://" + strings.Repeat("a", 300) + ".example",
		"https://.example",
	} {
		if _, err := community.CleanLink("x", bad); !community.IsUser(err) {
			t.Errorf("%q no debería aceptarse: %v", bad, err)
		}
	}
	if _, err := community.CleanLink("", "https://ana.example"); !community.IsUser(err) {
		t.Errorf("sin etiqueta: %v", err)
	}
	if _, err := community.CleanLink(strings.Repeat("e", 41), "https://ana.example"); !community.IsUser(err) {
		t.Errorf("etiqueta larga: %v", err)
	}

	// La lista: los pares vacíos se saltan y son hasta 5.
	got, err := community.CleanLinks([]string{"A", "", "B"}, []string{"https://a.example", "", "https://b.example"})
	if err != nil || len(got) != 2 || got[1].Label != "B" {
		t.Fatalf("pares vacíos: %+v %v", got, err)
	}
	six := []string{"1", "2", "3", "4", "5", "6"}
	urls := make([]string, 6)
	for i := range urls {
		urls[i] = "https://s" + six[i] + ".example"
	}
	if _, err := community.CleanLinks(six, urls); !community.IsUser(err) {
		t.Errorf("seis enlaces: %v", err)
	}
	if _, err := community.CleanLinks([]string{"A"}, []string{""}); !community.IsUser(err) {
		t.Errorf("etiqueta sin dirección: %v", err)
	}
}

func TestDireccionDeLista(t *testing.T) {
	for in, want := range map[string]string{
		"Para estudiar": "para-estudiar",
		"Nueva":         "lista",
		"!!":            "lista",
		"Colección":     "coleccion",
	} {
		if got := community.ListSlug(in); got != want || !community.ValidListSlug(got) {
			t.Errorf("ListSlug(%q) = %q, quería %q", in, got, want)
		}
	}
	if _, _, err := community.CleanList("  ", ""); !community.IsUser(err) {
		t.Error("una lista sin nombre")
	}
	if _, _, err := community.CleanList(strings.Repeat("a", 61), ""); !community.IsUser(err) {
		t.Error("nombre largo")
	}
	if _, _, err := community.CleanList("ok", strings.Repeat("a", 281)); !community.IsUser(err) {
		t.Error("descripción larga")
	}
}

func TestEstadoYEnlacesSeGuardan(t *testing.T) {
	e := newEnv(t)
	if st, _ := e.svc.StatusOf(e.ctx, e.ana.ID); !st.Empty() {
		t.Fatalf("sin estado al empezar: %+v", st)
	}
	if err := e.svc.SetStatus(e.ctx, e.ana.ID, community.Status{Message: "en el tronco", Availability: community.AvailAvailable}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetStatus(e.ctx, e.bot.ID, community.Status{Availability: community.AvailAway}); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.StatusByHandles(e.ctx, []string{"ana", "robot-ana", "beto"})
	if err != nil || len(got) != 2 || got["ana"].Message != "en el tronco" || got["robot-ana"].Availability != community.AvailAway {
		t.Fatalf("estados por usuario: %+v %v", got, err)
	}
	// Un estado vacío borra la fila.
	if err := e.svc.SetStatus(e.ctx, e.ana.ID, community.Status{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.StatusByHandles(e.ctx, []string{"ana"}); len(got) != 0 {
		t.Errorf("borrar el estado: %+v", got)
	}

	links := []community.Link{{Label: "Sitio", URL: "https://ana.example"}, {Label: "Código", URL: "https://git.example/ana"}}
	if err := e.svc.SetLinks(e.ctx, e.ana.ID, links); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.LinksOf(e.ctx, e.ana.ID); len(got) != 2 || got[0].Label != "Sitio" || got[1].URL != "https://git.example/ana" {
		t.Errorf("enlaces en orden: %+v", got)
	}
	if err := e.svc.SetLinks(e.ctx, e.ana.ID, links[:1]); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.LinksOf(e.ctx, e.ana.ID); len(got) != 1 {
		t.Errorf("reemplazar: %+v", got)
	}
	if err := e.svc.SetLinks(e.ctx, e.ana.ID, make([]community.Link, 6)); !community.IsUser(err) {
		t.Errorf("más de cinco: %v", err)
	}
	// La base también rechaza un enlace que no sea https, aunque llegue sin pasar por CleanLink.
	if err := e.svc.SetLinks(e.ctx, e.ana.ID, []community.Link{{Label: "x", URL: "javascript:alert(1)"}}); err == nil {
		t.Error("la restricción de la tabla debe rechazar javascript:")
	}
}

func TestListasDeProyectosDestacados(t *testing.T) {
	e := newEnv(t)
	other, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}

	l, err := e.svc.CreateList(e.ctx, community.UserOwner(e.ana.ID), "Para estudiar", "Lo que leo", true)
	if err != nil || l.Slug != "para-estudiar" || !l.Public {
		t.Fatalf("crear: %+v %v", l, err)
	}
	// Mismo nombre: otra dirección, no un error.
	l2, err := e.svc.CreateList(e.ctx, community.UserOwner(e.ana.ID), "Para estudiar", "", false)
	if err != nil || l2.Slug != "para-estudiar-2" || l2.Public {
		t.Fatalf("dirección repetida: %+v %v", l2, err)
	}
	// Las de otra cuenta no chocan.
	if l3, err := e.svc.CreateList(e.ctx, community.UserOwner(e.beto.ID), "Para estudiar", "", true); err != nil || l3.Slug != "para-estudiar" {
		t.Fatalf("otra cuenta: %+v %v", l3, err)
	}

	// Solo se añade lo que la cuenta ya destacó.
	if err := e.svc.AddToList(e.ctx, l, e.proj.ID); !community.IsUser(err) {
		t.Fatalf("sin destacar no se añade: %v", err)
	}
	if err := e.star(e.ana, e.proj); err != nil {
		t.Fatal(err)
	}
	if err := e.star(e.ana, other); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // añadir dos veces no duplica
		if err := e.svc.AddToList(e.ctx, l, e.proj.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.AddToList(e.ctx, l, other.ID); err != nil {
		t.Fatal(err)
	}
	if ids, _ := e.svc.ListItems(e.ctx, l.ID); len(ids) != 2 {
		t.Fatalf("elementos: %v", ids)
	}
	if got, _ := e.svc.ListBySlug(e.ctx, community.UserOwner(e.ana.ID), "para-estudiar"); got.N != 2 {
		t.Errorf("N: %+v", got)
	}
	// Quitar el destacado no borra el elemento (se filtra al leer por visibilidad, no por estrella), pero quitar de la lista sí.
	if err := e.svc.RemoveFromList(e.ctx, l, other.ID); err != nil {
		t.Fatal(err)
	}
	if ids, _ := e.svc.ListItems(e.ctx, l.ID); len(ids) != 1 || ids[0] != e.proj.ID {
		t.Errorf("tras quitar: %v", ids)
	}

	// Públicas y privadas.
	if got, _ := e.svc.ListsOf(e.ctx, community.UserOwner(e.ana.ID), false); len(got) != 1 || got[0].Slug != "para-estudiar" {
		t.Errorf("solo públicas: %+v", got)
	}
	if got, _ := e.svc.ListsOf(e.ctx, community.UserOwner(e.ana.ID), true); len(got) != 2 {
		t.Errorf("con privadas: %+v", got)
	}
	if err := e.svc.UpdateList(e.ctx, l, "Leer", "otra", false); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.ListBySlug(e.ctx, community.UserOwner(e.ana.ID), "para-estudiar"); got.Name != "Leer" || got.Public || got.Description != "otra" {
		t.Errorf("editar conserva la dirección y cambia lo demás: %+v", got)
	}
	if _, err := e.svc.ListBySlug(e.ctx, community.UserOwner(e.beto.ID), "no-existe"); !community.IsUser(err) {
		t.Errorf("inexistente: %v", err)
	}

	// Tope de diez listas por cuenta.
	for i := 0; i < community.MaxProjectLists-2; i++ {
		if _, err := e.svc.CreateList(e.ctx, community.UserOwner(e.ana.ID), "lista "+strings.Repeat("x", i+1), "", true); err != nil {
			t.Fatalf("lista %d: %v", i+3, err)
		}
	}
	if _, err := e.svc.CreateList(e.ctx, community.UserOwner(e.ana.ID), "una más", "", true); !community.IsUser(err) {
		t.Errorf("la lista 11: %v", err)
	}

	// Borrar la lista se lleva sus elementos y no toca el destacado.
	if err := e.svc.DeleteList(e.ctx, l); err != nil {
		t.Fatal(err)
	}
	if ids, _ := e.svc.ListItems(e.ctx, l.ID); len(ids) != 0 {
		t.Errorf("elementos tras borrar: %v", ids)
	}
	if ids, _ := e.svc.StarredIDs(e.ctx, e.ana.ID, 10); len(ids) != 2 {
		t.Errorf("los destacados siguen: %v", ids)
	}
}

func TestDatosDelFeedSoloDeProyectosDados(t *testing.T) {
	e := newEnv(t)
	priv, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "privado", Name: "privado", JigdProject: "privado", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.star(e.ana, e.proj); err != nil {
		t.Fatal(err)
	}
	if err := e.star(e.ana, priv); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET created_by = $1 WHERE id = ANY($2)`, e.ana.ID, []uuid.UUID{e.proj.ID, priv.ID}); err != nil {
		t.Fatal(err)
	}
	public := []uuid.UUID{e.proj.ID} // lo que ve un anónimo
	stars, err := e.svc.StarsOf(e.ctx, e.ana.ID, public, 10)
	if err != nil || len(stars) != 1 || stars[0].ProjectID != e.proj.ID || time.Since(stars[0].At) > time.Minute {
		t.Fatalf("destacados públicos: %+v %v", stars, err)
	}
	made, err := e.svc.CreatedBy(e.ctx, e.ana.ID, public, 10)
	if err != nil || len(made) != 1 || made[0].ProjectID != e.proj.ID {
		t.Fatalf("proyectos creados: %+v %v", made, err)
	}
	if got, _ := e.svc.StarsOf(e.ctx, e.ana.ID, nil, 10); len(got) != 0 {
		t.Errorf("sin proyectos visibles no hay nada: %+v", got)
	}
}

func TestMoverEnUnaLista(t *testing.T) {
	a, b, c, d := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	ids := []uuid.UUID{a, b, c, d}
	visible := func(id uuid.UUID) bool { return id != b }
	got, ok := community.MoveID(ids, c, true, visible)
	if !ok || got[0] != c || got[1] != b || got[2] != a || got[3] != d {
		t.Errorf("subir salta lo oculto: %v %v", got, ok)
	}
	if ids[0] != a || ids[2] != c {
		t.Error("MoveID no toca la entrada")
	}
	if _, ok := community.MoveID(ids, a, true, visible); ok {
		t.Error("el primero no sube")
	}
	if _, ok := community.MoveID(ids, d, false, nil); ok {
		t.Error("el último no baja")
	}
	if _, ok := community.MoveID(ids, uuid.New(), false, nil); ok {
		t.Error("lo que no está no se mueve")
	}
}

func TestVencimientoDelEstado(t *testing.T) {
	// Lunes 21 de diciembre de 2026 a las 15:30 UTC.
	now := time.Date(2026, 12, 21, 15, 30, 0, 0, time.UTC)
	for choice, want := range map[string]time.Time{
		"":                    {},
		community.ExpiryNever: {},
		community.ExpiryHour:  now.Add(time.Hour),
		community.ExpiryToday: time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC),
		community.ExpiryWeek:  time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC),
		community.KeepExpiry(now.Add(2 * time.Hour)): now.Add(2 * time.Hour),
		"2026-12-21": time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC),
		"2027-01-05": time.Date(2027, 1, 6, 0, 0, 0, 0, time.UTC),
	} {
		got, err := community.StatusExpiry(choice, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("%q: %v %v, se esperaba %v", choice, got, err, want)
		}
	}
	sunday := time.Date(2026, 12, 27, 23, 0, 0, 0, time.UTC)
	if got, _ := community.StatusExpiry(community.ExpiryWeek, sunday); !got.Equal(time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("un domingo la semana acaba esa medianoche: %v", got)
	}
	for _, bad := range []string{"siempre", "hasta-x", community.KeepExpiry(now.AddDate(2, 0, 0)), "2026-12-20", "2029-01-01", "2026-13-01"} {
		if _, err := community.StatusExpiry(bad, now); !community.IsUser(err) {
			t.Errorf("%q no debería aceptarse: %v", bad, err)
		}
	}
}

func TestEstadoVencidoNoSeLee(t *testing.T) {
	e := newEnv(t)
	past := community.Status{Message: "ayer", ExpiresAt: time.Now().Add(-time.Minute)}
	if err := e.svc.SetStatus(e.ctx, e.ana.ID, past); err != nil {
		t.Fatal(err)
	}
	if st, err := e.svc.StatusOf(e.ctx, e.ana.ID); err != nil || !st.Empty() {
		t.Errorf("vencido: %+v %v", st, err)
	}
	if got, _ := e.svc.StatusByHandles(e.ctx, []string{"ana"}); len(got) != 0 {
		t.Errorf("vencido en tarjetas: %v", got)
	}
	live := community.Status{Message: "hoy", ExpiresAt: time.Now().Add(time.Hour)}
	if err := e.svc.SetStatus(e.ctx, e.ana.ID, live); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.svc.StatusOf(e.ctx, e.ana.ID); st.Message != "hoy" || st.ExpiresAt.IsZero() {
		t.Errorf("vigente: %+v", st)
	}
}

// Las listas son de lo destacado: quitar la estrella saca el proyecto de las propias, sin borrarlas ni tocar las de otra cuenta.
func TestQuitarLaEstrellaSacaElProyectoDeLasListas(t *testing.T) {
	e := newEnv(t)
	listas := func(u store.User, nombres ...string) (out []community.ProjectList) {
		t.Helper()
		if err := e.star(u, e.proj); err != nil {
			t.Fatal(err)
		}
		for i, n := range nombres {
			l, err := e.svc.CreateList(e.ctx, community.Owner{User: &u.ID}, n, "", i == 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := e.svc.AddToList(e.ctx, l, e.proj.ID); err != nil {
				t.Fatal(err)
			}
			out = append(out, l)
		}
		return out
	}
	deAna, deBeto := listas(e.ana, "Publica", "Privada"), listas(e.beto, "De Beto")
	antes, err := e.svc.StarredLists(e.ctx, e.ana.ID, e.proj.ID)
	if err != nil || len(antes) != 2 {
		t.Fatalf("las listas con el proyecto: %v %v", antes, err)
	}
	salio, err := e.svc.Unstar(e.ctx, e.ana, e.proj)
	if err != nil || len(salio) != 2 {
		t.Fatalf("de dónde salió: %v %v", salio, err)
	}
	for _, l := range deAna {
		if ids, err := e.svc.ListItems(e.ctx, l.ID); err != nil || len(ids) != 0 {
			t.Errorf("la lista %s: %v %v", l.Name, ids, err)
		}
	}
	if quedan, err := e.svc.ListsOf(e.ctx, community.Owner{User: &e.ana.ID}, true); err != nil || len(quedan) != 2 {
		t.Errorf("las listas no se borran: %v %v", quedan, err)
	}
	if ids, err := e.svc.ListItems(e.ctx, deBeto[0].ID); err != nil || len(ids) != 1 {
		t.Errorf("la lista de otra cuenta: %v %v", ids, err)
	}
	if otra, err := e.svc.Unstar(e.ctx, e.ana, e.proj); err != nil || len(otra) != 0 {
		t.Errorf("repetir: %v %v", otra, err)
	}
}
