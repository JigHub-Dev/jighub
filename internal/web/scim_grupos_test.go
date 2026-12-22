package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Los cambios de grupo tal como los mandan Okta (PATCH de las apps del catálogo; PUT del grupo entero en las apps propias) y
// Entra (PATCH, con y sin la marca aadOptscim062020): las bajas quedan aunque otra parte falle y a quien no es miembro se le
// rechaza solo a él.
func TestScimGruposDeOktaYEntra(t *testing.T) {
	e := newEnv(t, registroPorInvitacion)
	e.login(t)
	tok := scimNewToken(t, e, "equipo", "IdP")
	scimVerificarDominio(t, e, "equipo", "equipo.test")
	ctx := context.Background()

	ids := map[string]string{}
	for _, name := range []string{"bea", "carla", "dani"} {
		w := scimDo(t, e, "POST", "/scim/v2/equipo/Users", tok, `{"userName":"`+name+`@equipo.test","active":true}`)
		expect(t, w, 201)
		ids[name] = scimJSON(t, w)["id"].(string)
	}
	ajeno := uuid.NewString() // no es de nadie: ni miembro ni invitado
	v := func(who ...string) string {
		out := make([]string, len(who))
		for i, n := range who {
			id := ids[n]
			if id == "" {
				id = n
			}
			out[i] = `{"$ref":null,"value":"` + id + `","display":"` + n + `"}`
		}
		return "[" + strings.Join(out, ",") + "]"
	}
	group := func(name string, who ...string) string {
		w := scimDo(t, e, "POST", "/scim/v2/equipo/Groups", tok, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"`+name+`","members":`+v(who...)+`}`)
		expect(t, w, 201)
		return scimJSON(t, w)["id"].(string)
	}
	// El alta con un desconocido crea el grupo con los demás: con un error, el proveedor no sabría su id.
	gid := group("Plataforma", "bea", "dani", ajeno)
	group("Otro")
	path := "/scim/v2/equipo/Groups/" + gid

	has := func(step string, want ...string) {
		t.Helper()
		rows, err := e.pool(t).Query(ctx, `SELECT u.id::text FROM team_members m JOIN users u ON u.id = m.user_id WHERE m.team_id = $1`, gid)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			for name, v := range ids {
				if v == id {
					got = append(got, name)
				}
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: miembros %v, se esperaban %v", step, got, want)
		}
	}
	has("alta", "bea", "dani")
	patch := func(ops ...string) *httptest.ResponseRecorder {
		return scimDo(t, e, "PATCH", path, tok, `{"schemas":["`+scimPatchOp+`"],"Operations":[`+strings.Join(ops, ",")+`]}`)
	}
	put := func(name string, who ...string) *httptest.ResponseRecorder {
		return scimDo(t, e, "PUT", path, tok, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"id":"`+gid+`","displayName":"`+name+`","members":`+v(who...)+`}`)
	}
	refused := func(step string, w *httptest.ResponseRecorder, status int, scimType string, mentions ...string) {
		t.Helper()
		expect(t, w, status, mentions...)
		var out struct {
			ScimType string   `json:"scimType"`
			Schemas  []string `json:"schemas"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ScimType != scimType || len(out.Schemas) != 1 || !strings.HasSuffix(out.Schemas[0], ":Error") {
			t.Fatalf("%s: error SCIM: %s", step, w.Body.String())
		}
	}

	// Okta, app del catálogo: quitar por filtro y añadir en la misma petición.
	w := patch(`{"op":"remove","path":"members[value eq \"`+ids["dani"]+`\"]"}`, `{"op":"add","path":"members","value":`+v(ajeno, "carla")+`}`)
	refused("okta patch", w, 400, "invalidValue", ajeno)
	has("okta patch", "bea", "carla")

	// Okta, app propia: PUT del grupo entero.
	refused("okta put", put("Plataforma", "dani", ajeno), 400, "invalidValue", ajeno)
	has("okta put", "dani")

	// Entra sin la marca: op con mayúscula y la lista en value.
	w = patch(`{"op":"Remove","path":"members","value":`+v("dani")+`}`, `{"op":"Add","path":"members","value":`+v(ajeno, "bea", "carla")+`}`)
	refused("entra", w, 400, "invalidValue", ajeno)
	has("entra", "bea", "carla")

	// Entra con la marca, y un valor que ni siquiera es un id: se rechaza solo él.
	w = patch(`{"op":"remove","path":"members[value eq \"`+ids["carla"]+`\"]"}`, `{"op":"add","path":"members","value":`+v("correo@fuera.test", "dani")+`}`)
	refused("entra con marca", w, 400, "invalidValue", "correo@fuera.test")
	has("entra con marca", "bea", "dani")

	// Otra parte de la petición falla: la baja queda y lo demás no se aplica.
	refused("nombre repetido", put("Otro", "bea"), 409, "uniqueness")
	has("put con nombre repetido", "bea")
	expect(t, patch(`{"op":"add","path":"members","value":`+v("carla", "dani")+`}`), 200)
	w = patch(`{"op":"add","path":"members","value":`+v("dani")+`}`, `{"op":"remove","path":"members[display eq \"x\"]"}`, `{"op":"remove","path":"members[value eq \"`+ids["carla"]+`\"]"}`)
	refused("filtro raro", w, 400, "invalidFilter")
	has("filtro raro", "bea", "dani")
	w = patch(`{"op":"borrar","path":"members"}`, `{"op":"remove","path":"members[value eq \"`+ids["dani"]+`\"]"}`)
	refused("operación desconocida", w, 400, "invalidSyntax")
	has("operación desconocida", "bea")

	// If-Match viejo: la petición entera no vale.
	r := httptest.NewRequest(http.MethodPatch, "http://localhost:8080"+path, strings.NewReader(`{"Operations":[{"op":"remove","path":"members"}]}`))
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("If-Match", `W/"viejo"`)
	rw := httptest.NewRecorder()
	e.h.ServeHTTP(rw, r)
	if rw.Code != http.StatusPreconditionFailed {
		t.Fatalf("If-Match viejo: %d", rw.Code)
	}
	has("412", "bea")

	// La administración ve a quién no se pudo poner.
	if n := countRows(t, e, "SELECT count(*) FROM audit_events WHERE action = 'scim.group.member_rejected' AND detail->'rechazados' ? $1", ajeno); n != 4 {
		t.Errorf("rechazos auditados (alta, patch de Okta, put y patch de Entra): %d", n)
	}
	expect(t, e.get(t, "/orgs/equipo/auditoria"), 200, "SCIM no pudo poner a alguien en un equipo")
}

// Vaciar un grupo (PUT con members vacío o PATCH remove sin filtro) olvida también a quien lo esperaba sin haber entrado: al
// aceptar no pasa al equipo.
func TestScimGrupoVaciadoOlvidaALaInvitada(t *testing.T) {
	e := newCloudEnv(t)
	e.login(t)
	ana := e.cookie
	ctx := context.Background()
	admin := mustUser(t, e, "ana")
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: admin.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	tok := scimNewToken(t, e, "equipo", "IdP")
	scimVerificarDominio(t, e, "equipo", "equipo.test")
	beto := e.addUser(t, "beto", "", false)
	email := "beto@equipo.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: beto.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	expect(t, scimDo(t, e, "POST", "/scim/v2/equipo/Users", tok, `{"userName":"`+email+`","active":true}`), 201)
	w := scimDo(t, e, "POST", "/scim/v2/equipo/Groups", tok, `{"displayName":"Plataforma"}`)
	expect(t, w, 201)
	gid := scimJSON(t, w)["id"].(string)
	path := "/scim/v2/equipo/Groups/" + gid
	waiting := func(step string, want int) {
		t.Helper()
		var n int
		if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM scim_team_pending WHERE user_id = $1`, beto.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("%s: pendientes %d, se esperaban %d", step, n, want)
		}
	}
	add := func() {
		t.Helper()
		expect(t, scimDo(t, e, "PATCH", path, tok, `{"Operations":[{"op":"add","path":"members","value":[{"value":"`+beto.ID.String()+`"}]}]}`), 200)
		waiting("alta en el grupo", 1)
	}
	add()
	expect(t, scimDo(t, e, "PUT", path, tok, `{"displayName":"Plataforma","members":[]}`), 200)
	waiting("PUT vacío", 0)
	add()
	expect(t, scimDo(t, e, "PATCH", path, tok, `{"Operations":[{"op":"remove","path":"members"}]}`), 200)
	waiting("PATCH remove sin filtro", 0)

	var id string
	if err := e.pool(t).QueryRow(ctx, `SELECT id FROM org_member_invites WHERE user_id = $1 AND outcome IS NULL`, beto.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, beto.ID)
	expect(t, e.cpost(t, "/orgs/equipo/responder-invitacion", url.Values{"id": {id}, "rol": {"contributor"}, "respuesta": {"aceptar"}}), http.StatusSeeOther)
	if n := countRows(t, e, "SELECT count(*) FROM org_members WHERE user_id = $1", beto.ID); n != 1 {
		t.Fatalf("aceptó: %d", n)
	}
	if n := countRows(t, e, "SELECT count(*) FROM team_members WHERE user_id = $1", beto.ID); n != 0 {
		t.Fatalf("entró en un equipo que se había vaciado: %d", n)
	}
	e.cookie = ana
}
