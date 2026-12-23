package api_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

func TestBoardsAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	iss := issues.New(f.pool, f.q, c, l)
	svc := boards.New(f.pool, f.q, iss, l)
	svc.Hook()
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	// ana mantiene la organización; beto solo contribuye.
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	cp := func(p store.Project) conv.Project {
		return conv.Project{ID: p.ID, OrgID: f.org.ID, OrgSlug: "acme", Slug: p.Slug}
	}
	actor := conv.User(f.ana.ID, "ana")
	pubIssue, err := iss.Create(ctx, cp(f.pub), actor, issues.CreateInput{Title: "El login falla"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := iss.Create(ctx, cp(f.priv), actor, issues.CreateInput{Title: "Secreto del proyecto privado"}); err != nil {
		t.Fatal(err)
	}

	maint := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgProjectCreate, authz.ProjectRead)
	reader := f.token(t, f.beto, f.beto, authz.OrgRead, authz.ProjectRead)
	base := "/api/v1/orgs/acme/boards"

	if code, _, _ := f.send("POST", base, "", `{"title":"x"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, _, _ := f.send("POST", base, reader, `{"title":"x"}`); code != 403 {
		t.Fatalf("un contribuidor no crea tableros: %d", code)
	}
	code, obj, _ := f.send("POST", base, maint, `{"title":"Camino a v1","visibility":"internal"}`)
	if code != 201 || obj["number"].(float64) != 1 || obj["visibility"] != "internal" || !strings.HasSuffix(obj["url"].(string), "/acme/tableros/1") {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, _, _ := f.send("POST", base, maint, `{"title":" "}`); code != 422 {
		t.Fatalf("título vacío: %d", code)
	}
	if code, _, _ := f.send("POST", base, maint, `{"titulo":"x"}`); code != 400 {
		t.Fatalf("campo desconocido: %d", code)
	}

	// campos: selección con opciones, iteración con progreso
	code, obj, _ = f.send("POST", base+"/1/fields", maint, `{"name":"Prioridad","kind":"select","options":["Alta","Baja"]}`)
	if code != 201 || len(obj["options"].([]any)) != 2 {
		t.Fatalf("campo: %d %v", code, obj)
	}
	if code, _, _ := f.send("POST", base+"/1/fields", maint, `{"name":"Prioridad","kind":"text"}`); code != 409 {
		t.Fatalf("campo repetido: %d", code)
	}
	if code, obj, _ := f.send("POST", base+"/1/fields", maint, `{"name":"Sprint","kind":"iteration","starts_on":"2027-01-04","days":14,"count":2}`); code != 201 || len(obj["iterations"].([]any)) != 2 {
		t.Fatalf("iteración: %d %v", code, obj)
	}
	if code, _, _ := f.send("POST", base+"/1/fields", maint, `{"name":"Mal","kind":"iteration","days":0}`); code != 422 {
		t.Fatalf("duración inválida: %d", code)
	}

	// ítems: un issue público, el privado y un borrador
	code, obj, _ = f.send("POST", base+"/1/items", maint, `{"issue":"abierto#`+strconv.Itoa(pubIssue.Number)+`"}`)
	if code != 201 || obj["type"] != "issue" || obj["title"] != "El login falla" {
		t.Fatalf("añadir issue: %d %v", code, obj)
	}
	itemID := obj["id"].(string)
	if code, _, _ := f.send("POST", base+"/1/items", maint, `{"issue":"abierto#1"}`); code != 409 {
		t.Fatalf("duplicado: %d", code)
	}
	if code, _, _ := f.send("POST", base+"/1/items", maint, `{"issue":"abierto#99"}`); code != 422 {
		t.Fatalf("issue inexistente: %d", code)
	}
	if code, _, _ := f.send("POST", base+"/1/items", maint, `{"issue":"cerrado#1"}`); code != 201 {
		t.Fatalf("añadir issue del privado: %d", code)
	}
	if code, obj, _ := f.send("POST", base+"/1/items", maint, `{"draft":{"title":"Pensar la migración"}}`); code != 201 || obj["type"] != "draft" {
		t.Fatalf("borrador: %d %v", code, obj)
	}

	// valores
	if code, _, _ := f.send("PUT", base+"/1/items/"+itemID+"/values/Prioridad", maint, `{"value":"Alta"}`); code != 204 {
		t.Fatalf("poner valor: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/1/items/"+itemID+"/values/Prioridad", maint, `{"value":"Urgente"}`); code != 422 {
		t.Fatalf("opción inexistente: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/1/items/"+itemID+"/values/Sprint", maint, `{"value":"Iteración 1"}`); code != 204 {
		t.Fatalf("iteración: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/1/items/"+itemID+"/values/Nada", maint, `{"value":"x"}`); code != 404 {
		t.Fatalf("campo inexistente: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/1/items/"+itemID+"/values/Prioridad", reader, `{"value":"Baja"}`); code != 403 {
		t.Fatalf("un lector no cambia valores: %d", code)
	}

	// lectura: ana ve 3 ítems; beto (no ve el proyecto privado) ve 2 y se le dice que hay 1 oculto
	code, _, arr := f.send("GET", base+"/1/items", maint, "")
	if code != 200 || len(arr) != 3 {
		t.Fatalf("ítems de ana: %d %d", code, len(arr))
	}
	code, _, arr = f.send("GET", base+"/1/items?q="+"Prioridad:alta", maint, "")
	if code != 200 || len(arr) != 1 {
		t.Fatalf("filtro por campo: %d %d", code, len(arr))
	}
	if v := arr[0].(map[string]any)["values"].(map[string]any)["Prioridad"].(map[string]any); v["value"] != "Alta" || v["kind"] != "select" {
		t.Fatalf("valor = %v", v)
	}
	code, _, arr = f.send("GET", base+"/1/items", reader, "")
	if code != 200 || len(arr) != 2 {
		t.Fatalf("ítems de beto: %d %d", code, len(arr))
	}
	code, obj, _ = f.send("GET", base+"/1", reader, "")
	if code != 200 || obj["hidden_items"].(float64) != 1 || obj["total_items"].(float64) != 2 {
		t.Fatalf("detalle de beto: %d %v", code, obj)
	}
	// progreso: cerrar el issue público lo cuenta y la regla lo pasa a Hecho (campo Estado)
	if err := iss.Close(ctx, cp(f.pub), pubIssue.Number, actor, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	code, obj, _ = f.send("GET", base+"/1", maint, "")
	if code != 200 || obj["closed_items"].(float64) != 1 || obj["total_items"].(float64) != 3 {
		t.Fatalf("detalle: %d %v", code, obj)
	}
	var sprint map[string]any
	for _, fl := range obj["fields"].([]any) {
		if m := fl.(map[string]any); m["name"] == "Sprint" {
			sprint = m
		}
	}
	prog := sprint["progress"].([]any)
	if first := prog[0].(map[string]any); first["title"] != "Iteración 1" || first["total"].(float64) != 1 || first["closed"].(float64) != 1 || first["percent"].(float64) != 100 {
		t.Fatalf("progreso = %v", prog)
	}
	_, _, arr = f.send("GET", base+"/1/items?q=Estado:Hecho", maint, "")
	if len(arr) != 1 {
		t.Fatalf("la automatización puso Hecho: %d", len(arr))
	}

	// orden manual: se pide con un ítem de referencia, no con un número
	_, _, arr = f.send("GET", base+"/1/items", maint, "")
	var firstID, draftID string
	for i, a := range arr {
		m := a.(map[string]any)
		if i == 0 {
			firstID = m["id"].(string)
		}
		if m["type"] == "draft" {
			draftID = m["id"].(string)
		}
	}
	if draftID == "" || firstID == "" || draftID == firstID {
		t.Fatalf("ítems para ordenar: %v %v", firstID, draftID)
	}
	if code, _, _ := f.send("PUT", base+"/1/items/"+draftID+"/position", maint, `{"before":"`+firstID+`"}`); code != 204 {
		t.Fatalf("colocar antes: %d", code)
	}
	if _, _, arr = f.send("GET", base+"/1/items", maint, ""); arr[0].(map[string]any)["id"] != draftID {
		t.Fatalf("el borrador debía quedar primero: %v", arr[0])
	}
	if code, _, _ := f.send("PUT", base+"/1/items/"+draftID+"/position", maint, `{"after":"`+firstID+`"}`); code != 204 {
		t.Fatalf("colocar después: %d", code)
	}
	if _, _, arr = f.send("GET", base+"/1/items", maint, ""); arr[0].(map[string]any)["id"] != firstID {
		t.Fatalf("el primero vuelve a ser el primero: %v", arr[0])
	}
	if code, _, _ := f.send("PUT", base+"/1/items/"+draftID+"/position", maint, `{}`); code != 422 {
		t.Fatalf("sin referencia: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/1/items/"+draftID+"/position", maint, `{"before":"zzz"}`); code != 422 {
		t.Fatalf("referencia mal escrita: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/1/items/"+draftID+"/position", maint, `{"before":"`+draftID+`"}`); code != 422 {
		t.Fatalf("referencia igual al ítem: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/1/items/"+draftID+"/position", reader, `{"before":"`+firstID+`"}`); code != 403 {
		t.Fatalf("un lector no reordena: %d", code)
	}

	// ajustes, cierre y anónimos
	// Publicar pide project.visibility en el token (boards_publicar_test.go): sin él, un no, sin cambiar nada más.
	if code, obj, _ := f.send("PATCH", base+"/1", maint, `{"title":"Otro","visibility":"public"}`); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("publicar por la API: %d %v", code, obj)
	}
	if _, err := f.pool.Exec(context.Background(), `UPDATE boards SET visibility = 'public'`); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("PATCH", base+"/1", maint, `{"title":"Camino a la v1"}`); code != 200 || obj["visibility"] != "public" {
		t.Fatalf("patch: %d %v", code, obj)
	}
	code, _, arr = f.send("GET", base+"/1/items", "", "")
	if code != 200 || len(arr) != 2 {
		t.Fatalf("un anónimo ve el tablero público con lo del proyecto público y los borradores, no lo del privado: %d %d", code, len(arr))
	}
	if code, _, _ := f.send("PATCH", base+"/1", maint, `{"closed":true}`); code != 200 {
		t.Fatalf("cerrar: %d", code)
	}
	if code, _, _ := f.send("POST", base+"/1/items", maint, `{"draft":{"title":"x"}}`); code != 409 {
		t.Fatalf("un tablero cerrado no cambia: %d", code)
	}
	if code, _, _ := f.send("DELETE", base+"/1/items/"+itemID, maint, ""); code != 409 {
		t.Fatalf("quitar en cerrado: %d", code)
	}
	if code, _, _ := f.send("GET", base+"/9", maint, ""); code != 404 {
		t.Fatalf("inexistente: %d", code)
	}
}
