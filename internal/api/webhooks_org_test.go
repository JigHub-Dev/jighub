package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

const orgHooks = "/api/v1/orgs/acme/webhooks"

// ownerToken hace dueña a Ana y le da un token personal suyo con esos permisos.
func (f *fixture) ownerToken(t *testing.T, perms ...authz.Action) string {
	t.Helper()
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	return f.token(t, f.ana, f.ana, perms...)
}

// Ni sin el permiso, ni sin ser dueña, ni recortado a proyectos, ni desde fuera: ninguna de las rutas contesta.
func TestWebhooksDeOrganizacionSoloDuenas(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	owner := f.ownerToken(t, authz.OrgWebhooks)
	code, obj, _ := f.send("POST", orgHooks, owner, `{"name":"todo","url":"https://ejemplo.com/ruta-secreta"}`)
	if code != 201 || obj["secret"] == nil {
		t.Fatalf("crear: %d %v", code, obj)
	}
	id := obj["id"].(string)
	routes := []struct{ method, path, body string }{
		{"GET", orgHooks, ""},
		{"POST", orgHooks, `{"name":"x","url":"https://ejemplo.com/x"}`},
		{"POST", orgHooks + "/template-preview", `{"body_template":"{}"}`},
		{"GET", orgHooks + "/" + id, ""},
		{"PATCH", orgHooks + "/" + id, `{"name":"otro"}`},
		{"POST", orgHooks + "/" + id + "/rotate-secret", ""},
		{"POST", orgHooks + "/" + id + "/ping", ""},
		{"GET", orgHooks + "/" + id + "/deliveries", ""},
		{"GET", orgHooks + "/" + id + "/deliveries/" + id, ""},
		{"POST", orgHooks + "/" + id + "/deliveries/" + id + "/redeliver", ""},
		{"DELETE", orgHooks + "/" + id, ""},
	}
	refused := func(who, tok string, want int) {
		t.Helper()
		for _, r := range routes {
			if code, _, _ := f.send(r.method, r.path, tok, r.body); code != want {
				t.Errorf("%s: %s %s contestó %d, se esperaba %d", who, r.method, r.path, code, want)
			}
		}
	}
	// Una dueña con todos los permisos que puede llevar cualquier token, menos org.webhooks.
	refused("dueña sin org.webhooks", f.token(t, f.ana, f.ana, authz.TokenGrantable...), 403)
	// Beto es miembro pero no dueño, aunque su token lleve el permiso.
	refused("miembro sin ser dueño", f.token(t, f.beto, f.beto, authz.OrgWebhooks), 403)
	outsider, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	refused("de fuera", f.token(t, outsider, outsider, authz.OrgWebhooks), 404)
	bounded, _, err := f.tok.Create(context.Background(), f.caller(f.ana), tokensIn(f.ana, f.pub.ID, authz.OrgWebhooks))
	if err != nil {
		t.Fatal(err)
	}
	refused("token recortado a un proyecto", bounded, 403)
	refused("sin token", "", 401)

	// Otra organización: ni siendo dueña de las dos se alcanza el webhook de una desde la dirección de la otra.
	other, err := f.q.CreateOrg(context.Background(), store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: other.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	for _, r := range routes {
		if !strings.Contains(r.path, id) {
			continue
		}
		path := strings.Replace(r.path, "/orgs/acme/", "/orgs/otra/", 1)
		if code, _, _ := f.send(r.method, path, owner, r.body); code != 404 {
			t.Errorf("de otra organización: %s %s contestó %d", r.method, path, code)
		}
	}
	if code, obj, _ := f.send("GET", orgHooks+"/"+id, owner, ""); code != 200 || obj["name"] != "todo" {
		t.Fatalf("los rechazos no cambian nada: %d %v", code, obj)
	}
}

// Un agente maneja los webhooks de la organización solo con la marca, contribuyendo en ella y con su responsable dueño.
func TestOrgWebhooksConTokenDeAgente(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	ctx := context.Background()
	if authz.IsTokenGrantable(authz.OrgWebhooks) || !authz.IsTokenMarked(authz.OrgWebhooks) {
		t.Fatal("org.webhooks no puede salir a aplicaciones OAuth")
	}
	f.ownerToken(t, authz.ProjectRead)
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	// Para crear tiene que ver todos los proyectos (webhooks_org_agentes_test.go).
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	const body = `{"name":"x","url":"https://ejemplo.com/x"}`
	sin := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if code, _, _ := f.send("POST", orgHooks, sin, body); code != 403 {
		t.Fatalf("sin la marca: %d", code)
	}
	bot := f.token(t, f.bot, f.ana, authz.OrgWebhooks)
	if code, obj, _ := f.send("POST", orgHooks, bot, body); code != 201 {
		t.Fatalf("con la marca: %d %v", code, obj)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("GET", orgHooks, bot, ""); code != 403 {
		t.Fatalf("con el responsable sin ser dueño: %d", code)
	}
}

// Las operaciones de proyecto, en la organización y con todos los formatos; la dirección y el token no vuelven.
func TestWebhooksDeOrganizacionFormatos(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	owner := f.ownerToken(t, authz.OrgWebhooks)
	rcv := newRecv() // la prueba y el reenvío van a un receptor local
	defer rcv.srv.Close()
	const key = "AAAAbbbbCCCCddddEEEEffff_gggg-hhh"
	check := func(what string, v any) {
		t.Helper()
		if raw, _ := json.Marshal(v); strings.Contains(string(raw), key) || strings.Contains(string(raw), "ruta-secreta") {
			t.Fatalf("%s devuelve un secreto: %s", what, raw)
		}
	}
	var ids []string
	for _, body := range []string{
		`{"name":"j","url":"` + rcv.srv.URL + `/ruta-secreta","body_template":"{\"t\":\"{{type}}\"}"}`,
		`{"name":"s","format":"slack","url":"https://ejemplo.com/ruta-secreta"}`,
		`{"name":"d","format":"discord","url":"https://ejemplo.com/ruta-secreta"}`,
		`{"name":"m","format":"teams","url":"https://ejemplo.com/ruta-secreta"}`,
		`{"name":"tg","format":"telegram","token":"123456:` + key + `","chat_id":"-100123"}`,
	} {
		code, obj, _ := f.send("POST", orgHooks, owner, body)
		if code != 201 {
			t.Fatalf("crear %s: %d %v", body, code, obj)
		}
		check("crear", obj)
		ids = append(ids, obj["id"].(string))
	}
	code, obj, arr := f.send("GET", orgHooks, owner, "")
	if code != 200 || len(arr) != len(ids) {
		t.Fatalf("listar: %d %v", code, obj)
	}
	check("listar", obj)
	for _, id := range ids {
		code, obj, _ := f.send("PATCH", orgHooks+"/"+id, owner, `{"name":"nuevo"}`)
		if code != 200 || obj["name"] != "nuevo" {
			t.Fatalf("editar: %d %v", code, obj)
		}
		check("editar", obj)
		code, obj, _ = f.send("GET", orgHooks+"/"+id, owner, "")
		if code != 200 {
			t.Fatalf("ver: %d %v", code, obj)
		}
		check("ver", obj)
	}
	// Los de la organización no salen en los de un proyecto, ni se alcanzan desde él.
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if code, _, arr := f.send("GET", "/api/v1/projects/acme/abierto/webhooks", maint, ""); code != 200 || len(arr) != 0 {
		t.Fatalf("el proyecto no lista los de la organización: %d %v", code, arr)
	}
	if code, _, _ := f.send("DELETE", "/api/v1/projects/acme/abierto/webhooks/"+ids[0], maint, ""); code != 404 {
		t.Fatalf("borrar desde un proyecto: %d", code)
	}
	code, obj, _ = f.send("POST", orgHooks+"/template-preview", owner, `{"body_template":"{\"t\":\"{{type}}\"}"}`)
	if code != 200 || obj["event"] != "land.created" {
		t.Fatalf("vista previa: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", orgHooks+"/"+ids[0]+"/ping", owner, "")
	if code != 202 {
		t.Fatalf("probar: %d %v", code, obj)
	}
	delivery := obj["id"].(string)
	if code, _, arr := f.send("GET", orgHooks+"/"+ids[0]+"/deliveries", owner, ""); code != 200 || len(arr) != 1 {
		t.Fatalf("entregas: %d %v", code, arr)
	}
	if code, obj, _ := f.send("GET", orgHooks+"/"+ids[0]+"/deliveries/"+delivery, owner, ""); code != 200 || obj["payload"] == nil {
		t.Fatalf("una entrega: %d %v", code, obj)
	}
	// La entrega de un webhook no se alcanza desde otro.
	if code, _, _ := f.send("GET", orgHooks+"/"+ids[1]+"/deliveries/"+delivery, owner, ""); code != 404 {
		t.Fatalf("entrega de otro: %d", code)
	}
	if code, obj, _ := f.send("POST", orgHooks+"/"+ids[0]+"/deliveries/"+delivery+"/redeliver", owner, ""); code != 202 {
		t.Fatalf("reenviar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", orgHooks+"/"+ids[0]+"/rotate-secret", owner, ""); code != 200 || obj["secret"] == nil {
		t.Fatalf("rotar: %d %v", code, obj)
	}
	for _, id := range ids {
		if code, _, _ := f.send("DELETE", orgHooks+"/"+id, owner, ""); code != 204 {
			t.Fatalf("borrar: %d", code)
		}
	}
	if code, _, arr := f.send("GET", orgHooks, owner, ""); code != 200 || len(arr) != 0 {
		t.Fatalf("tras borrar: %d %v", code, arr)
	}
}

// Caduca siempre: 90 días como mucho al crearlo y al rotarlo, y rotar no alarga el viejo.
func TestOrgWebhooksCaducaSiempre(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	in := tokensIn(f.ana, uuidNil, authz.OrgWebhooks)
	in.TTL = 91 * 24 * time.Hour
	if _, _, err := f.tok.Create(ctx, f.caller(f.ana), in); err == nil {
		t.Fatal("91 días no vale")
	}
	in.TTL = -time.Hour
	if _, _, err := f.tok.Create(ctx, f.caller(f.ana), in); err == nil {
		t.Fatal("un vencimiento negativo no vale")
	}
	in.TTL = 0 // sin decir nada no queda sin caducidad
	_, row, err := f.tok.Create(ctx, f.caller(f.ana), in)
	if err != nil || !row.ExpiresAt.Valid || row.ExpiresAt.Time.After(time.Now().Add(31*24*time.Hour)) {
		t.Fatalf("por omisión: %v %v", row.ExpiresAt, err)
	}
	in.TTL = 90 * 24 * time.Hour
	_, row, err = f.tok.Create(ctx, f.caller(f.ana), in)
	if err != nil {
		t.Fatal(err)
	}
	limit := time.Now().Add(90*24*time.Hour + time.Minute)
	_, next, err := f.tok.Rotate(ctx, f.caller(f.ana), row.ID, 365*24*time.Hour)
	if err != nil || !next.ExpiresAt.Valid || next.ExpiresAt.Time.After(limit) {
		t.Fatalf("rotado: %v %v", next.ExpiresAt, err)
	}
	old, err := f.q.GetToken(ctx, row.ID)
	if err != nil || old.ExpiresAt.Time.After(row.ExpiresAt.Time) {
		t.Fatalf("el viejo no se alarga: %v %v", old.ExpiresAt, err)
	}
}

// Crear, cambiar, rotar y borrar avisan a las demás dueñas, no a quien lo hace, y solo con la máquina de destino.
func TestWebhooksDeOrganizacionAvisanALasDemasDuenas(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	ctx := context.Background()
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	owner := f.ownerToken(t, authz.OrgWebhooks)
	const key = "AAAAbbbbCCCCddddEEEEffff_gggg-hhh"
	code, obj, _ := f.send("POST", orgHooks, owner, `{"name":"nombre libre","url":"https://ejemplo.com/ruta-secreta?clave=consulta-secreta"}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	id := obj["id"].(string)
	if code, obj, _ = f.send("PATCH", orgHooks+"/"+id, owner, `{"url":"https://otro.ejemplo.com/ruta-secreta"}`); code != 200 {
		t.Fatalf("cambiar: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", orgHooks+"/"+id+"/rotate-secret", owner, ""); code != 200 {
		t.Fatalf("rotar: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", orgHooks, owner, `{"name":"tg","format":"telegram","token":"123456:`+key+`","chat_id":"-100987"}`); code != 201 {
		t.Fatalf("telegram: %d %v", code, obj)
	}
	f.send("POST", orgHooks, f.token(t, f.ana, f.ana, authz.ProjectRead), `{"name":"no","url":"https://ejemplo.com/x"}`) // rechazado: no avisa
	if code, obj, _ = f.send("DELETE", orgHooks+"/"+id, owner, ""); code != 204 {
		t.Fatalf("borrar: %d %v", code, obj)
	}

	rows, err := f.pool.Query(ctx, `SELECT resource_id, detail::text FROM audit_events WHERE action = $1 ORDER BY id`, audit.OrgWebhookNotice)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var hosts []string
	for rows.Next() {
		var to, raw string
		if err := rows.Scan(&to, &raw); err != nil {
			t.Fatal(err)
		}
		if to != "beto" {
			t.Errorf("aviso a %s", to)
		}
		var detail map[string]any
		if err := json.Unmarshal([]byte(raw), &detail); err != nil {
			t.Fatal(err)
		}
		title, body, href := notify.SecurityText(ctx, audit.OrgWebhookNotice, to, "203.0.113.7", detail)
		if title == "" || href != "/orgs/acme/webhooks" {
			t.Errorf("aviso: %q %q", title, href)
		}
		for _, secret := range []string{"ruta-secreta", "consulta-secreta", key, "-100987", "nombre libre"} {
			if strings.Contains(raw, secret) || strings.Contains(title+body, secret) {
				t.Errorf("el aviso lleva %q: %s / %s", secret, raw, body)
			}
		}
		host, _ := detail["host_destino"].(string)
		if !strings.Contains(body, host) {
			t.Errorf("el aviso no dice el destino: %s", body)
		}
		hosts = append(hosts, host)
	}
	if got := strings.Join(hosts, " "); got != "ejemplo.com otro.ejemplo.com otro.ejemplo.com api.telegram.org otro.ejemplo.com" {
		t.Fatalf("avisos: %q", got)
	}
	var audited int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE org_id = $1 AND resource_kind = 'webhook' AND detail->>'host_destino' IS NOT NULL`, f.org.ID).Scan(&audited); err != nil || audited != 4 {
		t.Fatalf("auditoría con destino: %d %v", audited, err)
	}
}

// El rol se mira en cada petición: al dejar de ser dueña el mismo token ya no sirve.
func TestOrgWebhooksSeVaConElRol(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	ctx := context.Background()
	owner := f.ownerToken(t, authz.OrgWebhooks)
	if code, obj, _ := f.send("GET", orgHooks, owner, ""); code != 200 {
		t.Fatalf("de dueña: %d %v", code, obj)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("GET", orgHooks, owner, ""); code != 403 {
		t.Fatalf("sin ser dueña, listar: %d", code)
	}
	if code, _, _ := f.send("POST", orgHooks, owner, `{"name":"x","url":"https://ejemplo.com/x"}`); code != 403 {
		t.Fatalf("sin ser dueña, crear: %d", code)
	}
	if _, err := f.q.RemoveOrgMember(ctx, store.RemoveOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("GET", orgHooks, owner, ""); code != 404 {
		t.Fatalf("fuera de la organización: %d", code)
	}
}
