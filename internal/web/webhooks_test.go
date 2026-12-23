package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

var hookIDRe = regexp.MustCompile(`/ajustes/webhooks/([0-9a-f-]{36})`)

func TestWebhooksDelProyectoDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/ajustes/webhooks"
	expect(t, e.get(t, base), 200, "Todavía no hay webhooks", "Nuevo webhook", "Solo excepciones")

	// Una dirección privada o http se rechaza en una instalación estricta; con https pública se crea y muestra el secreto una vez.
	w := e.cpost(t, base, url.Values{"nombre": {"CI"}, "url": {"http://127.0.0.1/x"}, "formato": {"json"}, "alcance": {"todos"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("una dirección inválida vuelve a la lista con un aviso: %d", w.Code)
	}
	w = e.cpost(t, base, url.Values{"nombre": {"CI"}, "url": {"https://ci.example.com/hook"}, "formato": {"slack"}, "alcance": {"excepciones"}})
	b := expect(t, w, 200, "Secreto de firma", "whsec_", "CI")
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("la página con el secreto no se guarda: %q", w.Header().Get("Cache-Control"))
	}
	id := hookIDRe.FindStringSubmatch(b)[1]
	detail := base + "/" + id
	// La dirección es un secreto: ni el detalle ni la lista la enseñan entera.
	for _, path := range []string{detail, base} {
		if b := expect(t, e.get(t, path), 200, "https://ci.example.com/…"); strings.Contains(b, "ci.example.com/hook") {
			t.Fatalf("%s enseña la dirección", path)
		}
	}
	// Guardar sin dirección conserva la que había.
	if w := e.cpost(t, detail, url.Values{"nombre": {"CI"}, "url": {""}, "formato": {"teams"}, "alcance": {"excepciones"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar sin dirección: %d", w.Code)
	}
	expect(t, e.get(t, detail), 200, "Microsoft Teams", "https://ci.example.com/…")
	// Al volver a abrirlo el secreto ya no está.
	if b := expect(t, e.get(t, detail), 200, "Historial de entregas", "Enviar prueba"); strings.Contains(b, "whsec_") {
		t.Fatal("el secreto no se vuelve a mostrar")
	}
	expect(t, e.get(t, base), 200, "CI", "Microsoft Teams", "Activo")

	// Editar, apagar, probar, rotar y borrar.
	if w := e.cpost(t, detail, url.Values{"nombre": {"CI nuevo"}, "url": {"https://ci.example.com/otro"}, "formato": {"discord"}, "alcance": {"elegir"}, "evento": {"land.created", "issue.closed"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("editar: %d", w.Code)
	}
	expect(t, e.get(t, detail), 200, "CI nuevo", "Discord")
	expect(t, e.get(t, base), 200, "Entró un land, Se cerró un issue")
	if w := e.cpost(t, detail, url.Values{"nombre": {"CI nuevo"}, "url": {"https://ci.example.com/otro"}, "formato": {"discord"}, "alcance": {"elegir"}, "evento": {"land.created", "issue.closed"}, "etiquetas": {"bug, Seguridad"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("editar con etiquetas: %d", w.Code)
	}
	expect(t, e.get(t, detail), 200, `value="bug, Seguridad"`)
	expect(t, e.get(t, base), 200, "solo con etiqueta: bug, Seguridad")
	if w := e.cpost(t, detail+"/activo", url.Values{"activo": {"no"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("apagar: %d", w.Code)
	}
	expect(t, e.get(t, detail), 200, "Apagado", "Encender")
	if w := e.cpost(t, detail+"/prueba", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("prueba: %d", w.Code)
	}
	expect(t, e.get(t, detail), 200, "Prueba", "Reenviar")
	expect(t, e.cpost(t, detail+"/secreto", url.Values{}), 200, "whsec_")
	// Otro proyecto no ve este webhook.
	expect(t, e.get(t, "/equipo/jig/ajustes/webhooks/00000000-0000-0000-0000-000000000000"), 404)
	if w := e.cpost(t, detail+"/borrar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar: %d", w.Code)
	}
	expect(t, e.get(t, base), 200, "Todavía no hay webhooks")
}

func TestWebhooksDeLaOrganizacionSonDelDueno(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.get(t, "/orgs/equipo/webhooks"), 200, "Webhooks", "Todavía no hay webhooks")
	b := expect(t, e.cpost(t, "/orgs/equipo/webhooks", url.Values{"nombre": {"Toda la org"}, "url": {"https://hooks.example.com/x"}, "formato": {"json"}, "alcance": {"todos"}}), 200, "whsec_")
	if !strings.Contains(b, "/orgs/equipo/webhooks/") {
		t.Fatal("el detalle cuelga de la organización")
	}
	// Un miembro que no es dueño no entra.
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, createUser("beto"))
	if err != nil {
		t.Fatal(err)
	}
	org := mustOrg(t, e)
	if err := e.q.AddOrgMember(ctx, addMember(org.ID, u.ID, "maintainer")); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, u.ID)
	expect(t, e.get(t, "/orgs/equipo/webhooks"), 403, "dueños")
}

func TestReferenciaDeLaAPI(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	// Pública, desde la misma especificación.
	b := expect(t, e.anon(t, "/api/"), 200, "Referencia de la API", "Listas y cursores", "Verificar la firma", "/api/v1/projects/{org}/{project}/changes", "land.created", "Jighub-Signature")
	if strings.Contains(b, "<script>alert") {
		t.Fatal("la referencia escapa el texto")
	}
	code, doc := e.api(t, "/api/v1/openapi.json", "")
	if code != 200 || doc["openapi"] != "3.1.0" {
		t.Fatalf("openapi.json: %d", code)
	}
}

func createUser(handle string) store.CreateUserParams {
	return store.CreateUserParams{Handle: handle, DisplayName: strings.ToUpper(handle[:1]) + handle[1:]}
}

func addMember(org, user uuid.UUID, role string) store.AddOrgMemberParams {
	return store.AddOrgMemberParams{OrgID: org, UserID: user, Role: role}
}

// El parte diario se enciende y se apaga en la página de un webhook de chat; en los demás no está.
func TestWebhooksParteDiarioDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/ajustes/webhooks"
	create := func(format string) string {
		t.Helper()
		b := expect(t, e.cpost(t, base, url.Values{"nombre": {format}, "url": {"https://ci.example.com/hook"}, "formato": {format}, "alcance": {"excepciones"}}), 200, "whsec_")
		return base + "/" + hookIDRe.FindStringSubmatch(b)[1]
	}
	chat, own := create("slack"), create("json")
	if b := expect(t, e.get(t, own), 200); strings.Contains(b, "hk-parte-t") {
		t.Fatal("un webhook json no ofrece el parte")
	}
	if b := expect(t, e.get(t, chat), 200, "Enviar el parte diario"); strings.Contains(b, `name="parte" value="si" checked`) {
		t.Fatal("empieza apagado")
	}
	if w := e.cpost(t, chat+"/parte", url.Values{"parte": {"si"}, "hora": {"7"}, "zona": {"America/Bogota"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("encender: %d", w.Code)
	}
	expect(t, e.get(t, chat), 200, `name="parte" value="si" checked`, `value="America/Bogota"`)
	if w := e.cpost(t, chat+"/parte", url.Values{"hora": {"7"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("apagar: %d", w.Code)
	}
	if b := expect(t, e.get(t, chat), 200); strings.Contains(b, `name="parte" value="si" checked`) {
		t.Fatal("sigue encendido")
	}
}
