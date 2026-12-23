package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

func TestBusquedasGuardadasSinPermiso(t *testing.T) {
	f := setup(t)
	f.a.SetCommunity(api.CommunityTools{Pool: f.pool})
	const list = "/api/v1/user/saved-searches"
	const query = `{"query":"consulta-reservada"}`
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserCommunity)
	code, o, _ := f.send("POST", list, ana, query)
	if code != 201 {
		t.Fatalf("guardar: %d %v", code, o)
	}
	one := list + "/" + o["id"].(string)

	// Quien no es la persona, o su token no lo permite, no la ve, no la quita y no guarda.
	for who, c := range map[string]struct {
		token string
		want  int
	}{
		"sin token":               {"", 401},
		"token que solo lee":      {f.token(t, f.ana, f.ana, authz.ProjectRead), 403},
		"agente de otro proyecto": {f.botEnAbierto(t, authz.ProjectRead, authz.UserCommunity), 403},
	} {
		for _, m := range []struct{ method, path, body string }{{"GET", list, ""}, {"POST", list, query}, {"DELETE", one, ""}} {
			if code, o, _ := f.send(m.method, m.path, c.token, m.body); code != c.want {
				t.Errorf("%s, %s %s: %d %v", who, m.method, m.path, code, o)
			}
		}
		if _, raw := f.crudo(list, c.token); strings.Contains(raw, "consulta-reservada") {
			t.Errorf("%s ve la consulta: %s", who, raw)
		}
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.UserCommunity)
	if code, raw := f.crudo(list, beto); code != 200 || strings.Contains(raw, "consulta-reservada") {
		t.Errorf("otra persona: %d %s", code, raw)
	}
	if code, o, _ := f.send("DELETE", one, beto, ""); code != 404 {
		t.Errorf("otra persona la quita: %d %v", code, o)
	}
	bot := f.mcpReal(t, f.botEnAbierto(t, authz.ProjectRead, authz.UserCommunity))
	for tool, args := range map[string]map[string]any{
		"saved_searches":      {},
		"save_search":         {"query": "del-agente"},
		"delete_saved_search": {"id": o["id"]},
	} {
		if out, failed := bot(tool, args); !failed || strings.Contains(out, "consulta-reservada") {
			t.Errorf("MCP %s con un agente: %s", tool, out)
		}
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM code_searches`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("búsquedas: %d %v", n, err)
	}

	// En el privado no cabe: se nombra solo mientras la persona, y su token, lo leen.
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO code_search_state (search_id, project_id, tx, seen, primed, cut)
		SELECT id, $1, 1, '', false, true FROM code_searches`, f.priv.ID); err != nil {
		t.Fatal(err)
	}
	if _, raw := f.crudo(list, ana); !strings.Contains(raw, "acme/cerrado") {
		t.Fatalf("con acceso se nombra: %s", raw)
	}
	raw, _, err := f.tok.Create(context.Background(), f.caller(f.ana), tokensIn(f.ana, f.pub.ID, authz.ProjectRead, authz.UserCommunity))
	if err != nil {
		t.Fatal(err)
	}
	if code, got := f.crudo(list, raw); code != 200 || strings.Contains(got, "cerrado") || strings.Contains(got, "consulta-reservada") {
		t.Errorf("token de otro proyecto: %d %s", code, got)
	}
	call := f.mcpReal(t, ana)
	f.sinRoles(t, f.ana.ID)
	if code, got := f.crudo(list, ana); code != 200 || strings.Contains(got, "cerrado") {
		t.Errorf("tras perder el acceso: %d %s", code, got)
	}
	if code, o, _ := f.send("POST", list, ana, query); code != 201 || o["too_many"] != nil || o["warning"] != nil {
		t.Errorf("volver a guardarla: %d %v", code, o)
	}
	if out, failed := call("saved_searches", map[string]any{}); failed || strings.Contains(out, "cerrado") {
		t.Errorf("MCP tras perder el acceso: %s", out)
	}
}

// Para un token limitado a unos proyectos, las búsquedas que no se ciñen a ellos no existen.
func TestBusquedasGuardadasConTokenAcotado(t *testing.T) {
	f := setup(t)
	f.a.SetCommunity(api.CommunityTools{Pool: f.pool})
	const list = "/api/v1/user/saved-searches"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserCommunity)
	raw, _, err := f.tok.Create(context.Background(), f.caller(f.ana), tokensIn(f.ana, f.pub.ID, authz.ProjectRead, authz.UserCommunity))
	if err != nil {
		t.Fatal(err)
	}
	save := func(token, query string) (int, map[string]any) {
		code, o, _ := f.send("POST", list, token, `{"query":"`+query+`"}`)
		return code, o
	}
	var hidden []string
	for _, q := range []string{"oculta", "org:acme oculta", "proyecto:acme/cerrado oculta"} {
		code, o := save(ana, q)
		if code != 201 {
			t.Fatalf("guardar %s: %d %v", q, code, o)
		}
		hidden = append(hidden, o["id"].(string))
	}
	if code, got := f.crudo(list, raw); code != 200 || strings.Contains(got, "oculta") {
		t.Errorf("la lista enseña las ocultas: %d %s", code, got)
	}
	// El número de petición cambia en cada una: no cuenta al comparar.
	bare := func(o map[string]any) string {
		if e, ok := o["error"].(map[string]any); ok {
			delete(e, "request_id")
		}
		return fmt.Sprint(o)
	}
	_, unknown, _ := f.send("DELETE", list+"/00000000-0000-0000-0000-000000000001", raw, "")
	for _, id := range hidden {
		if code, o, _ := f.send("DELETE", list+"/"+id, raw, ""); code != 404 || bare(o) != bare(unknown) {
			t.Errorf("quitar una oculta: %d %v", code, o)
		}
	}
	for _, q := range []string{"oculta", "nueva", "org:acme oculta", "proyecto:acme/cerrado oculta", "proyecto:acme/noexiste x", "org:otra proyecto:acme/abierto x"} {
		if code, o := save(raw, q); code != 403 {
			t.Errorf("guardar fuera de su alcance %q: %d %v", q, code, o)
		}
	}
	// Con las ocultas llenando la cuenta, el tope no las delata.
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO code_searches (user_id, query, regex, match_case, whole_word)
		SELECT $1, 'oculta ' || n, false, false, false FROM generate_series(1, 17) n`, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	code, first := save(raw, "proyecto:acme/abierto visible")
	if code != 201 {
		t.Fatalf("guardar la suya: %d %v", code, first)
	}
	if code, o := save(raw, "org:acme proyecto:abierto visible 0"); code != 201 {
		t.Errorf("con org: y proyecto:: %d %v", code, o)
	}
	if code, o := save(raw, "proyecto:acme/abierto visible"); code != 201 || o["id"] != first["id"] {
		t.Errorf("repetir la suya: %d %v", code, o)
	}
	for i := 2; i < 20; i++ {
		if code, o := save(raw, fmt.Sprintf("proyecto:acme/abierto visible %d", i)); code != 201 {
			t.Fatalf("la %d suya: %d %v", i+1, code, o)
		}
	}
	if code, o := save(raw, "proyecto:acme/abierto de-mas"); code != 409 {
		t.Errorf("su tope: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", list+"/"+first["id"].(string), raw, ""); code != 204 {
		t.Errorf("quitar la suya: %d %v", code, o)
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM code_searches WHERE id = ANY($1::uuid[])`, hidden).Scan(&n); err != nil || n != len(hidden) {
		t.Errorf("las ocultas: %d %v", n, err)
	}
	// Con 100 en la cuenta no entra otra, aunque el token vea menos de 20, y el error dice el tope, que es público, y nada de las ocultas.
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO code_searches (user_id, query, regex, match_case, whole_word)
		SELECT $1, 'relleno ' || n, false, false, false FROM generate_series(1, 100 - (SELECT count(*) FROM code_searches WHERE user_id = $1)) n`, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	if code, o := save(raw, "proyecto:acme/abierto de-mas"); code != 409 || strings.Contains(bare(o), "oculta") || strings.Contains(bare(o), "relleno") {
		t.Errorf("el tope total: %d %v", code, o)
	}
}

// La evolución tiene la misma puerta que la búsqueda, y de un proyecto que ya no se lee no salen cifras.
func TestEvolucionDeBusquedaPorLaAPI(t *testing.T) {
	f := setup(t)
	f.a.SetCommunity(api.CommunityTools{Pool: f.pool})
	const list = "/api/v1/user/saved-searches"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserCommunity)
	code, o, _ := f.send("POST", list, ana, `{"query":"consulta"}`)
	if code != 201 {
		t.Fatalf("guardar: %d %v", code, o)
	}
	one := list + "/" + o["id"].(string)
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO code_search_counts (search_id, project_id, tx, lines, files)
		SELECT id, $1, 7, 3, 1 FROM code_searches`, f.priv.ID); err != nil {
		t.Fatal(err)
	}
	if code, raw := f.crudo(one+"/evolution", ana); code != 200 || !strings.Contains(raw, "acme/cerrado") {
		t.Fatalf("con acceso: %d %s", code, raw)
	}
	if code, raw := f.crudo(one+"/evolution?format=csv", ana); code != 200 || !strings.Contains(raw, "acme/cerrado,7,") {
		t.Errorf("CSV: %d %s", code, raw)
	}
	for who, c := range map[string]struct {
		token string
		want  int
	}{
		"sin token":          {"", 401},
		"token que solo lee": {f.token(t, f.ana, f.ana, authz.ProjectRead), 403},
		"agente":             {f.botEnAbierto(t, authz.ProjectRead, authz.UserCommunity), 403},
		"otra persona":       {f.token(t, f.beto, f.beto, authz.ProjectRead, authz.UserCommunity), 404},
	} {
		for _, m := range []struct{ method, path, body string }{{"GET", "/evolution", ""}, {"PUT", "/goal", `{"goal":0}`}, {"POST", "/sample", `{}`}} {
			if code, o, _ := f.send(m.method, one+m.path, c.token, m.body); code != c.want {
				t.Errorf("%s, %s %s: %d %v", who, m.method, m.path, code, o)
			}
		}
	}
	if code, o, _ := f.send("PUT", one+"/goal", ana, `{"goal":-1}`); code != 422 {
		t.Errorf("meta negativa: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", one+"/goal", ana, `{"goal":0}`); code != 204 {
		t.Errorf("meta: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", one+"/sample", ana, `{}`); code != 422 {
		t.Errorf("muestra sin proyecto: %d %v", code, o)
	}
	f.sinRoles(t, f.ana.ID)
	for _, path := range []string{"/evolution", "/evolution?format=csv"} {
		if code, raw := f.crudo(one+path, ana); code != 200 || strings.Contains(raw, "cerrado") {
			t.Errorf("%s tras perder el acceso: %d %s", path, code, raw)
		}
	}
}
