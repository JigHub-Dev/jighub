package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// Los umbrales de las alertas de atasco los cambia quien tiene los ajustes del proyecto; las alertas se ven en la misma
// pantalla.
func TestAjustesDeLasAlertasDeAtasco(t *testing.T) {
	e := newEnv(t)
	const page = "/equipo/jig/ajustes/alertas"
	ctx := context.Background()
	rows := func() (n int) {
		if err := e.pl.QueryRow(ctx, "SELECT count(*) FROM stall_alert_settings").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	form := url.Values{"sin_entrar": {"45"}, "rojo": {"0"}, "revertidos": {""}, "seguidas": {"5"}}
	if w := e.cpost(t, page, form); w.Code == http.StatusOK || rows() != 0 {
		t.Fatalf("anónimo: %d", w.Code)
	}
	e.login(t)
	org := mustOrg(t, e)
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	e.lectorDeJig(t, beto.ID)
	mine := e.cookie
	e.cookie = e.loginAs(t, "beto")
	if w := e.get(t, page); w.Code != http.StatusForbidden {
		t.Errorf("sin los ajustes, ver: %d", w.Code)
	}
	if w := e.cpost(t, page, form); w.Code != http.StatusSeeOther || rows() != 0 { // vuelve al proyecto con «no puedes»
		t.Errorf("sin los ajustes, guardar: %d", w.Code)
	}
	e.cookie = mine
	if w := e.get(t, page); w.Code != http.StatusOK || !strings.Contains(body(w), `value="120"`) || !strings.Contains(body(w), "No ha habido ninguna.") {
		t.Fatalf("dueña: %d\n%s", w.Code, body(w))
	}
	for _, bad := range []url.Values{{"sin_entrar": {"mucho"}}, {"rojo": {"3"}}, {"revertidos": {"101"}}, {"seguidas": {"1"}}} {
		if w := e.cpost(t, page, bad); w.Code != http.StatusUnprocessableEntity || rows() != 0 {
			t.Fatalf("fuera de margen %v: %d", bad, w.Code)
		}
	}
	if w := e.cpost(t, page, form); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar: %d\n%s", w.Code, body(w))
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.StallAlertOpen(ctx, store.StallAlertOpenParams{ProjectID: p.ID, Kind: "no_land", Title: "No entra nada desde hace 3 h",
		Detail: "Mira la cola.", Path: "/cola", SinceAt: pgtype.Timestamptz{Time: time.Now().Add(-3 * time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	out := body(e.get(t, page))
	// El vacío queda con el de fábrica y el 0 apaga.
	for _, want := range []string{`value="45"`, `value="0"`, `value="30"`, `value="5"`, "No entra nada desde hace 3 h", "Mira la cola."} {
		if !strings.Contains(out, want) {
			t.Errorf("no enseña %s", want)
		}
	}
}
