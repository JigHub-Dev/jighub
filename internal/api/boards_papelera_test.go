package api_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Lo que quita un agente de un tablero se restaura entero; eliminarlo para siempre es de personas, y lo que borra una
// persona no pasa por la papelera.
func TestPapeleraDeTablero(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	iss := issues.New(f.pool, f.q, c, l)
	svc := boards.New(f.pool, f.q, iss, l)
	svc.Hook()
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	all := []authz.Action{authz.OrgRead, authz.OrgProjectCreate, authz.ProjectRead, authz.ProjectComment}
	persona := f.token(t, f.ana, f.ana, all...)
	bot := f.token(t, f.bot, f.ana, all...)
	base := "/api/v1/orgs/acme/boards"

	pide := func(want int, method, path, tok, body string) map[string]any {
		t.Helper()
		code, obj, _ := f.send(method, base+path, tok, body)
		if code != want {
			t.Fatalf("%s %s: %d %v, esperaba %d", method, path, code, obj, want)
		}
		return obj
	}
	pide(201, "POST", "", persona, `{"title":"Camino"}`)
	board, err := svc.Get(ctx, f.org.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	item := pide(201, "POST", "/1/items", persona, `{"draft":{"title":"Notas de Ana"}}`)["id"].(string)
	pide(200, "PATCH", "/1/items/"+item, persona, `{"body":"no perder"}`)
	pide(204, "PUT", "/1/items/"+item+"/values/Estado", persona, `{"value":"En curso"}`)
	pide(204, "PUT", "/1/rules/assigned", persona, `{"field":"Estado","option":"En curso"}`)

	// card devuelve el texto de la tarjeta y cuántos valores tiene puestos.
	card := func() (string, int) {
		t.Helper()
		d, err := svc.Load(ctx, board, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range d.Items {
			if it.ID == uuid.MustParse(item) {
				return it.Body, len(it.Values)
			}
		}
		return "", -1
	}
	papelera := func() []any {
		t.Helper()
		return pide(200, "GET", "/1/removed", bot, "")["data"].([]any)
	}
	// ultima es la entrada más reciente, del tipo esperado.
	ultima := func(kind string) string {
		t.Helper()
		list := papelera()
		if len(list) == 0 {
			t.Fatalf("papelera vacía, esperaba %s", kind)
		}
		e := list[0].(map[string]any)
		if e["kind"] != kind {
			t.Fatalf("papelera: %v, esperaba %s", e, kind)
		}
		return e["id"].(string)
	}
	_, puestos := card()

	// la tarjeta
	pide(204, "DELETE", "/1/items/"+item, bot, "")
	id := ultima("board_item")
	if got := pide(403, "DELETE", "/1/removed/"+id, bot, ""); got["error"].(map[string]any)["code"] != "people_only" {
		t.Fatalf("un agente no elimina para siempre: %v", got)
	}
	pide(200, "POST", "/1/removed/"+id+"/restore", bot, "")
	if body, n := card(); body != "no perder" || n != puestos {
		t.Fatalf("tarjeta restaurada: %q %d, había %d", body, n, puestos)
	}
	pide(404, "POST", "/1/removed/"+id+"/restore", bot, "")

	// la opción y el campo, con sus valores y sus reglas
	for _, caso := range []struct{ path, kind string }{
		{"/1/fields/Estado/options/En%20curso?confirm_values=1", "board_option"},
		{"/1/fields/Estado?confirm_values=1", "board_field"},
	} {
		pide(204, "DELETE", caso.path, bot, "")
		if _, n := card(); n != puestos-1 {
			t.Fatalf("%s: quedan %d valores", caso.kind, n)
		}
		pide(200, "POST", "/1/removed/"+ultima(caso.kind)+"/restore", bot, "")
		if _, n := card(); n != puestos {
			t.Fatalf("%s restaurado: %d valores, había %d", caso.kind, n, puestos)
		}
		d, err := svc.Load(ctx, board, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Rules) == 0 {
			t.Fatalf("%s restaurado sin su regla", caso.kind)
		}
	}

	// iteración
	pide(201, "POST", "/1/fields", bot, `{"name":"Ciclo","kind":"iteration","starts_on":"2027-01-04","days":14,"count":1}`)
	pide(204, "PUT", "/1/items/"+item+"/values/Ciclo", bot, `{"value":"Iteración 1"}`)
	pide(204, "DELETE", "/1/fields/Ciclo/iterations/Iteraci%C3%B3n%201?confirm_values=1", bot, "")
	pide(200, "POST", "/1/removed/"+ultima("board_iteration")+"/restore", persona, "")
	if _, n := card(); n != puestos+1 {
		t.Fatalf("iteración restaurada: %d valores", n)
	}

	// vista
	view := pide(201, "POST", "/1/views", persona, `{"name":"Abiertos","layout":"table","filter":"is:open"}`)["id"].(string)
	pide(204, "DELETE", "/1/views/"+view, bot, "")
	pide(200, "POST", "/1/removed/"+ultima("board_view")+"/restore", bot, "")
	pide(200, "PATCH", "/1/views/"+view, bot, `{"name":"Solo abiertos"}`)

	// si ya hay otra igual no se pisa
	pide(204, "DELETE", "/1/fields/Estado/options/En%20curso?confirm_values=1", bot, "")
	pide(201, "POST", "/1/fields/Estado/options", bot, `{"name":"En curso"}`)
	pide(409, "POST", "/1/removed/"+ultima("board_option")+"/restore", bot, "")

	// solo una persona vacía; lo que borra una persona no se guarda
	id = ultima("board_option")
	pide(403, "DELETE", "/1/removed/"+id, bot, "")
	pide(204, "DELETE", "/1/removed/"+id, persona, "")
	pide(404, "POST", "/1/removed/"+id+"/restore", persona, "")
	pide(204, "DELETE", "/1/items/"+item, persona, "")
	if list := papelera(); len(list) != 0 {
		t.Fatalf("lo que borra una persona no va a la papelera: %v", list)
	}
}
