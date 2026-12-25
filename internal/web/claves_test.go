package web_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// La lista de claves no es pública aunque el proyecto lo sea, y marcar es de quien lo mantiene.
func TestClavesSoloLasVeQuienContribuye(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE projects SET visibility = 'public' WHERE id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	row, err := e.q.InsertLeakedSecret(ctx, store.InsertLeakedSecretParams{ProjectID: p.ID, Fingerprint: []byte("huella"), Rule: "github",
		Path: "cmd/main.go", Line: 7, Tx: 2, Agent: "ana", Hint: "ghp_…Q7R8"})
	if err != nil {
		t.Fatal(err)
	}
	page := "/equipo/jig/claves"

	owner := body(e.get(t, page))
	mustContain(t, "quien mantiene", owner, "cmd/main.go, línea 7", "ghp_…Q7R8", "Ya la cambié", "Retener los cambios", "No retiene", "Tampoco mira binarios", `href="/equipo/jig/claves"`,
		"/equipo/jig/archivo/@2/cmd/main.go#L7")

	cookie := e.cookie
	e.cookie = nil
	if w := e.get(t, page); w.Code == http.StatusOK || strings.Contains(body(w), "cmd/main.go") {
		t.Errorf("sin sesión: %d", w.Code)
	}
	other, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, other.ID)
	if w := e.get(t, page); w.Code != http.StatusForbidden || strings.Contains(body(w), "cmd/main.go") {
		t.Errorf("sin rol en un proyecto público: %d", w.Code)
	}
	// Un formulario sin permiso vuelve con el aviso (303); lo que importa es que no cambie nada. Pidiendo JSON, 403.
	mark := page + "/" + row.ID.String()
	e.post(t, mark, url.Values{"estado": {"false_positive"}}, nil)
	e.post(t, page+"/ajustes", url.Values{"retener": {"on"}}, nil)
	if f, err := e.q.GetLeakedSecret(ctx, store.GetLeakedSecretParams{ProjectID: p.ID, ID: row.ID}); err != nil || f.State != "open" {
		t.Errorf("marcar sin rol: %q %v", f.State, err)
	}
	if _, err := e.q.GetSecretSettings(ctx, p.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("ajustar sin rol: %v", err)
	}
	if w := e.post(t, mark, nil, map[string]string{"json": `{}`}); w.Code != http.StatusForbidden {
		t.Errorf("marcar sin rol pidiendo JSON: %d", w.Code)
	}

	e.cookie = cookie
	if w := e.post(t, mark, url.Values{"estado": {"rotated"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("marcar: %d", w.Code)
	}
	mustContain(t, "ya cambiada", body(e.get(t, page)), "Ya cambiada", "Volver a abrir")
	if w := e.post(t, page+"/ajustes", url.Values{"retener": {"on"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("ajustes: %d", w.Code)
	}
	if st, err := e.q.GetSecretSettings(ctx, p.ID); err != nil || !st.Hold || !st.Detect {
		t.Errorf("ajustes guardados: %+v %v", st, err)
	}
}

// La revisión viene apagada: la página lo dice, con qué hace al encenderla, y quien mantiene la enciende con un botón.
func TestLaRevisionDeClavesSeEnciendeConUnBoton(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	page := "/equipo/jig/claves"
	mustContain(t, "de fábrica", body(e.get(t, page)), "La revisión de claves está apagada", "Al encenderla", "Encender la revisión de claves")
	if w := e.post(t, page+"/ajustes", url.Values{"detectar": {"on"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("encender: %d", w.Code)
	}
	if st, err := e.q.GetSecretSettings(ctx, p.ID); err != nil || !st.Detect || st.Hold {
		t.Errorf("encendida sin retener: %+v %v", st, err)
	}
	if got := body(e.get(t, page)); strings.Contains(got, "La revisión de claves está apagada") {
		t.Error("encendida y la sigue dando por apagada")
	}
}

// Quien escribió la clave, habiendo otra persona que mantiene, no tiene botones: se le dice por qué.
func TestClavesSinBotonesParaQuienLaEscribio(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	// ana es la cuenta de la sesión: las dos son suyas
	for i, tx := range []int64{2, 0} {
		if _, err := e.q.InsertLeakedSecret(ctx, store.InsertLeakedSecretParams{ProjectID: p.ID, Fingerprint: []byte{byte(i)}, Rule: "github",
			Path: "cmd/main.go", Line: 7, Tx: tx, Human: "ana", Hint: "ghp_…Q7R8"}); err != nil {
			t.Fatal(err)
		}
	}
	page := "/equipo/jig/claves"
	mustContain(t, "la única que mantiene", body(e.get(t, page)), "Ya la cambié", "Es falsa alarma")

	other, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &other.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	got := body(e.get(t, page))
	mustContain(t, "con otra persona", got, "la marca otra persona que mantenga el proyecto", "cuando la marquen repítelo", "cambios retenidos")
	if strings.Contains(got, `value="rotated"`) || strings.Contains(got, `value="false_positive"`) {
		t.Error("quien la escribió sigue viendo los botones")
	}
}
