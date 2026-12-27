package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// Un CODEOWNERS que pasa del tope de lectura no puede salir como si no existiera.
func TestCodeownersTooBigIsNotSilent(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.mu.Lock()
	lastJigd.files = map[string]string{"CODEOWNERS": "*" + strings.Repeat(" @p", 100_000) + "\n"}
	lastJigd.mu.Unlock()
	b := body(e.get(t, "/equipo/jig/cambio/2"))
	if !strings.Contains(b, "pesa más de 256 KB (se pasa en la línea 1)") || strings.Contains(b, "no tiene un archivo <code>CODEOWNERS</code>") {
		t.Fatal("el recorte del CODEOWNERS tiene que decirse en la página")
	}
}

// Un CODEOWNERS inflado, con la regla que importa al final: no se sugiere a los dueños de antes, se dice la línea y la zona
// delicada (que sale de jig.toml) sigue marcada.
func TestInflatedCodeownersFailsClosed(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	inflated := strings.Repeat("*.go @robot-x\n", 500) + "*.go @ana\n"
	lastJigd.mu.Lock()
	lastJigd.files = map[string]string{"CODEOWNERS": inflated}
	lastJigd.mu.Unlock()
	b := body(e.get(t, "/equipo/jig/cambio/2"))
	for _, want := range []string{"No se sugieren revisores", "hay más de 500 reglas (se pasa en la línea 501)", "administración del proyecto", "zona nucleo", "1 ruta en zona delicada"} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %q", want)
		}
	}
	notContain(t, "cortado", b, `class="solic-duenos"`, "no tiene responsable", "Ninguna ruta de este cambio")
}

// El cambio que agranda el archivo lo dice en su página, aunque la punta ya esté arreglada.
func TestChangeThatInflatesCodeownersSaysSo(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.mu.Lock()
	lastJigd.extra = "CODEOWNERS"
	lastJigd.files = map[string]string{"CODEOWNERS": "* @ana\n"}
	lastJigd.at = map[string]string{"jig:2:CODEOWNERS": strings.Repeat("a @x\n", 501)}
	lastJigd.mu.Unlock()
	mustContain(t, "cambio", body(e.get(t, "/equipo/jig/cambio/2")), "Este cambio deja", "hay más de 500 reglas (se pasa en la línea 501)")
}

func TestReviewRequestsAndCodeowners(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	base := "/equipo/jig/cambio/2"
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	proj, err := e.q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}

	bea, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bea.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO users (handle, display_name, kind, responsible_user_id) VALUES ('robot-x', 'Robot X', 'agent', $1)`, bea.ID); err != nil {
		t.Fatal(err)
	}

	// Alguien de fuera de la organización con acceso al proyecto también puede revisar.
	ext, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "externa", DisplayName: "Externa"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: proj.ID, UserID: &ext.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "selector", body(e.get(t, base)), `<option value="externa">`)

	// Revisores sugeridos: @2 toca a.go, que el CODEOWNERS del juguete da a robot-x y a bea, y el .go es zona delicada.
	b := body(e.get(t, base))
	for _, want := range []string{"Revisores sugeridos", "robot-x", "agente de bea", "a.go", "zona nucleo", "1 ruta en zona delicada", "Pedir revisión"} {
		if !strings.Contains(b, want) {
			t.Fatalf("la página del cambio no dice %q", want)
		}
	}
	if strings.Contains(body(e.get(t, base)), "Pendiente de") {
		t.Fatal("sin solicitudes no hay «Pendiente de»")
	}

	// Pedir revisión a una persona: queda pendiente, aviso en «Avisos» y evento en la línea de tiempo.
	if w := e.post(t, base+"/solicitudes", url.Values{"quien": {"bea"}, "nota": {"mira las pruebas"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("pedir: %d", w.Code)
	}
	b = body(e.get(t, base))
	if !strings.Contains(b, "Pendiente de") || !strings.Contains(b, "pidió revisión a bea") || !strings.Contains(b, "mira las pruebas") {
		t.Fatalf("tras pedir: falta lo pendiente o el evento")
	}
	notices, _ := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &bea.ID, Limit: 10})
	if len(notices) != 1 || notices[0].Kind != "review_request" || notices[0].SubjectKey != "2" || notices[0].Excerpt != "mira las pruebas" || notices[0].FromName != "ana" {
		t.Fatalf("aviso de bea: %+v", notices)
	}
	// Pedirlo otra vez no duplica nada.
	e.post(t, base+"/solicitudes", url.Values{"quien": {"@bea"}}, nil)
	if n := dbtest.SinLeer(t, e.q, bea.ID); n != 1 {
		t.Fatalf("avisos sin leer de bea: %d", n)
	}
	// Bea ya no aparece en el selector ni en las sugerencias como «Pedir»; robot-x sí.
	b = body(e.get(t, base))
	if strings.Contains(b, `<option value="bea">`) || !strings.Contains(b, `<option value="robot-x">robot-x (agente de bea)</option>`) {
		t.Fatal("el selector debe ofrecer a robot-x y no a bea (pendiente)")
	}
	if !strings.Contains(b, "Pedida") {
		t.Fatal("el revisor sugerido ya pedido se marca «Pedida»")
	}

	// Errores: a uno mismo, a quien no es del proyecto, nota larga.
	for _, form := range []url.Values{{"quien": {"ana"}}, {"quien": {"nadie"}}, {"quien": {"robot-x"}, "nota": {strings.Repeat("x", 501)}}} {
		if w := e.post(t, base+"/solicitudes", form, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("%v: %d", form, w.Code)
		}
	}
	reqs, _ := e.q.ListReviewRequests(ctx, store.ListReviewRequestsParams{ProjectID: proj.ID, Tx: 2})
	if len(reqs) != 1 {
		t.Fatalf("solicitudes tras los errores: %d", len(reqs))
	}
	if w := e.post(t, "/equipo/jig/cambio/99/solicitudes", url.Values{"quien": {"bea"}}, nil); w.Code != http.StatusNotFound {
		t.Fatalf("un cambio que no existe: %d", w.Code)
	}
	if w := e.post(t, base+"/solicitudes", url.Values{"quien": {"bea"}}, map[string]string{"anon": "1"}); w.Code == http.StatusSeeOther && !strings.Contains(w.Header().Get("Location"), "entrar") {
		t.Fatalf("sin sesión no se pide: %d %s", w.Code, w.Header().Get("Location"))
	}

	// Un agente con cuenta: su responsable lo ve en «Avisos» y el agente lo recibe por su nombre.
	e.post(t, base+"/solicitudes", url.Values{"quien": {"robot-x"}}, nil)
	notices, _ = e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &bea.ID, Limit: 10})
	if len(notices) != 2 || !strings.HasPrefix(notices[0].Excerpt, "Para robot-x") {
		t.Fatalf("avisos de bea tras pedir a su agente: %+v", notices)
	}
	agent := "robot-x"
	if an := dbtest.AvisosDeAgente(t, e.pool(t), proj.ID, agent); len(an) != 1 || an[0].Kind != "review_request" {
		t.Fatalf("aviso del agente: %+v", an)
	}

	// Retirar la solicitud al agente.
	reqs, _ = e.q.ListReviewRequests(ctx, store.ListReviewRequestsParams{ProjectID: proj.ID, Tx: 2})
	var robotReq string
	for _, r := range reqs {
		if r.RequestedName == "robot-x" {
			robotReq = r.ID.String()
		}
	}
	if w := e.post(t, base+"/solicitudes/"+robotReq+"/retirar", url.Values{}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("retirar: %d", w.Code)
	}
	b = body(e.get(t, base))
	if !strings.Contains(b, "retiró la solicitud de revisión a robot-x") {
		t.Fatal("el retiro queda en la línea de tiempo")
	}
	if strings.Contains(b, "pedida por ana") && strings.Count(b, "pedida por ana") != 1 {
		t.Fatal("solo bea sigue pendiente")
	}
	if n := dbtest.SinLeer(t, e.q, bea.ID); n != 1 {
		t.Fatalf("al retirar, el aviso del agente sale de «Avisos» de bea: %d", n)
	}
	if w := e.post(t, base+"/solicitudes/"+robotReq+"/retirar", url.Values{}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("retirar dos veces: %d", w.Code)
	}

	// Bea ve el cambio en Inicio y no repetido en «Avisos»; al dejar su revisión la solicitud se cierra sola y su aviso queda leído.
	bb := &env{srv: e.srv, h: e.h, q: e.q, service: e.service, pl: e.pl}
	bb.sessionFor(t, bea.ID)
	if in := body(bb.get(t, "/")); !strings.Contains(in, "te pide revisar @2") {
		t.Fatalf("Inicio de bea: %s", in[:min(len(in), 400)])
	}
	if pm := body(bb.get(t, "/avisos")); strings.Contains(pm, "Te pidieron revisar") {
		t.Fatal("lo que espera no se repite en «Avisos»")
	}
	if w := bb.post(t, base+"/revision", url.Values{"estado": {"ok"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("revisar: %d", w.Code)
	}
	reqs, _ = e.q.ListReviewRequests(ctx, store.ListReviewRequestsParams{ProjectID: proj.ID, Tx: 2})
	states := map[string]string{}
	for _, r := range reqs {
		states[r.RequestedName] = r.State
	}
	if states["bea"] != "done" || states["robot-x"] != "withdrawn" {
		t.Fatalf("estados: %v", states)
	}
	if n := dbtest.SinLeer(t, e.q, bea.ID); n != 0 {
		t.Fatalf("avisos sin leer de bea tras revisar: %d", n)
	}
	b = body(e.get(t, base))
	if strings.Contains(b, "Pendiente de") {
		t.Fatal("ya nadie tiene pendiente la revisión")
	}
	if !strings.Contains(b, "Ya revisó") {
		t.Fatal("el revisor sugerido que ya revisó se marca")
	}
	// Se puede volver a pedir tras cerrarse.
	e.post(t, base+"/solicitudes", url.Values{"quien": {"bea"}}, nil)
	if reqs, _ = e.q.ListReviewRequests(ctx, store.ListReviewRequestsParams{ProjectID: proj.ID, Tx: 2}); len(reqs) != 3 {
		t.Fatalf("solicitudes: %d", len(reqs))
	}
}
