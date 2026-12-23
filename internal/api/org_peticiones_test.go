package api_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"jighub/internal/authz"
)

func init() {
	const path = "/api/v1/orgs/{org}/access-requests"
	escrituras["POST "+path] = struct{ api, web string }{"user.community", "una persona, para sí, en una organización que ve"}
	escrituras["DELETE "+path] = struct{ api, web string }{"user.community", "la propia petición"}
}

// Se pide lo que se ve y para sí. Una organización privada ajena contesta como la que no existe, con cualquier método.
func TestAPIPedirEntrarEnUnaOrganizacion(t *testing.T) {
	m := withAccounts(t)
	const path = "/api/v1/orgs/acme/access-requests"
	fuera := m.token(t, m.out, m.out, authz.UserCommunity)

	if code, _, _ := m.send("POST", path, m.token(t, m.bot, m.ana, authz.UserCommunity), `{}`); code != 403 {
		t.Errorf("un agente: %d", code)
	}
	if code, _, _ := m.send("POST", path, fuera, `{"note":"hola"}`); code != 204 {
		t.Errorf("pedir: %d", code)
	}
	olga := m.token(t, m.olga, m.olga, authz.OrgInvites)
	// Esta lista llega entera y sin envolver, así que se lee del cuerpo.
	get := httptest.NewRequest("GET", path, nil)
	get.Header.Set("Authorization", "Bearer "+olga)
	w := httptest.NewRecorder()
	m.h.ServeHTTP(w, get)
	var list []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &list); w.Code != 200 || err != nil || len(list) != 1 || list[0]["account"] != m.out.Handle {
		t.Errorf("lista de la dueña: %d %s", w.Code, w.Body)
	}
	if code, _, _ := m.send("GET", path, fuera, ""); code != 403 {
		t.Errorf("lista de quien pide: %d", code)
	}
	if code, _, _ := m.send("DELETE", path, fuera, ""); code != 204 {
		t.Errorf("retirar: %d", code)
	}

	if _, err := m.pool.Exec(context.Background(), `UPDATE organizations SET private = true WHERE id = $1`, m.org.ID); err != nil {
		t.Fatal(err)
	}
	const nadie = "/api/v1/orgs/noexiste/access-requests"
	for _, method := range []string{"GET", "POST", "DELETE"} {
		body := ""
		if method == "POST" {
			body = `{}`
		}
		code, got, _ := m.send(method, path, fuera, body)
		other, want, _ := m.send(method, nadie, fuera, body)
		for _, x := range []map[string]any{got, want} { // el id de la petición es distinto en cada una
			if e, ok := x["error"].(map[string]any); ok {
				delete(e, "request_id")
			}
		}
		if code != 404 || other != 404 || toJSON(got["error"]) != toJSON(want["error"]) {
			t.Errorf("%s: la privada contesta %d %v y la inexistente %d %v", method, code, got, other, want)
		}
	}
}
