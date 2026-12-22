package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// La baja funciona sin sesión, el GET no cambia nada (lo abren los filtros de correo), una firma tocada no vale y el POST de
// un clic, sin cookie ni Origin, apaga solo esa categoría.
func TestBajaDelCorreoSinSesion(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	key := []byte("clave de prueba")
	e.srv.SetUnsubscribe(key)
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "dani", DisplayName: "Dani"})
	if err != nil {
		t.Fatal(err)
	}
	path := notify.UnsubscribePath + "?t=" + notify.UnsubscribeToken(key, u.ID, notify.CatReply)
	post := func(p string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+p, strings.NewReader("List-Unsubscribe=One-Click"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	off := func() []string {
		pr, err := e.q.GetPrefs(ctx, u.ID)
		if err != nil {
			return nil
		}
		return pr.EmailOffKinds
	}

	w := e.get(t, path)
	if got := body(w); w.Code != http.StatusOK || !strings.Contains(got, "Dejar de recibirlo") || !strings.Contains(got, "@dani") {
		t.Fatalf("GET: %d %s", w.Code, got)
	}
	if got := off(); len(got) != 0 {
		t.Fatalf("el GET no cambia nada: %v", got)
	}
	// Firma de este enlace con la categoría de otro: no vale, ni para ver ni para aplicar.
	head, _, _ := strings.Cut(notify.UnsubscribeToken(key, u.ID, notify.CatAll), ".")
	_, mac, _ := strings.Cut(path, ".")
	forged := notify.UnsubscribePath + "?t=" + head + "." + mac
	for _, bad := range []string{forged, path + "x", notify.UnsubscribePath} {
		if w := e.get(t, bad); w.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d", bad, w.Code)
		}
		if w := post(bad); w.Code != http.StatusNotFound {
			t.Errorf("POST %s: %d", bad, w.Code)
		}
	}
	if got := off(); len(got) != 0 {
		t.Fatalf("una firma tocada no apaga nada: %v", got)
	}
	if w := post(path); w.Code != http.StatusOK {
		t.Fatalf("POST de un clic: %d %s", w.Code, body(w))
	}
	if got := off(); len(got) != 1 || got[0] != notify.CatReply {
		t.Fatalf("apaga solo las respuestas: %v", got)
	}
	if w := e.get(t, "/ajustes/avisos"); w.Code == http.StatusOK {
		t.Error("el enlace de baja no abre sesión")
	}
}

// Ataque: alguien que leía un proyecto privado deja de poder. Lo que ya tenía guardado no se le enseña y lo que se comenta
// después no le llega, ni en «Para mirar» ni en «Avisos».
func TestAvisosDeUnProyectoQueYaNoLee(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "secreto", Name: "Secreto", JigdProject: "secreto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, u.ID)
	hub := notify.New(e.q, nil, nil)
	comment := func(key, text string) {
		t.Helper()
		if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{u.ID}, Actor: "bea",
			Subject: "propuesta #" + key, Title: "@bea comentó en tu propuesta #" + key, Body: text, Key: "c:" + key, Mail: notify.CatReply}); err != nil {
			t.Fatal(err)
		}
	}
	comment("1", "extracto-guardado")
	if err := e.q.InsertNotice(ctx, store.InsertNoticeParams{RecipientUserID: &u.ID, ProjectID: p.ID, Kind: "mention",
		SubjectKind: "issue", SubjectKey: "7", FromName: "Bea", Excerpt: "mencion-guardada"}); err != nil {
		t.Fatal(err)
	}
	seen := func(path string, want ...string) {
		t.Helper()
		got := body(e.get(t, path))
		for _, s := range []string{"extracto-guardado", "mencion-guardada", "extracto-nuevo"} {
			if visible := strings.Contains(got, s); visible != slices.Contains(want, s) {
				t.Errorf("%s: %q visible=%v", path, s, visible)
			}
		}
	}
	// El contador de la cabecera cuenta lo mismo que la lista.
	counter := func() string { return body(e.get(t, "/para-mirar/contadores")) }
	if got := counter(); !strings.Contains(got, "pendientes") {
		t.Errorf("con acceso, el contador suma: %s", got)
	}
	// La lista solo da títulos: el extracto se ve en la vista previa del aviso elegido (de entrada, el más reciente, la mención).
	var id int64
	if err := e.pool(t).QueryRow(ctx, "SELECT id FROM notifications WHERE user_id = $1 AND body = 'extracto-guardado'", u.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	chosen := "/para-mirar?n=a" + strconv.FormatInt(id, 10) // también la pide quien guardó la dirección
	const title = "comentó en tu propuesta #1"
	listed := func() bool { return strings.Contains(body(e.get(t, "/para-mirar")), title) }
	seen("/para-mirar", "mencion-guardada")
	seen(chosen, "extracto-guardado")
	if !listed() {
		t.Error("con acceso, la lista enseña el aviso de la propuesta")
	}
	seen("/avisos", "mencion-guardada")

	if _, err := e.pool(t).Exec(ctx, "DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2", p.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.RemoveOrgMember(ctx, store.RemoveOrgMemberParams{OrgID: org.ID, UserID: u.ID}); err != nil {
		t.Fatal(err)
	}
	comment("2", "extracto-nuevo")
	if got := counter(); strings.Contains(got, "pendientes") {
		t.Errorf("sin acceso, el contador no suma lo que la lista no enseña: %s", got)
	}
	seen("/para-mirar")
	seen(chosen)
	if listed() {
		t.Error("sin acceso, la lista no enseña ni el título")
	}
	seen("/avisos")
}
