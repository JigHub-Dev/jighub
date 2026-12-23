package api_test

import (
	"context"
	"encoding/json"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Lo que anuncia el detalle del tablero se puede devolver tal cual en `sort`, `group` y `columns`; lo demás es 422 con la lista.
func TestBoardViewKeysAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := boards.New(f.pool, f.q, issues.New(f.pool, f.q, c, l), l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgProjectCreate)
	base := "/api/v1/orgs/acme/boards"
	if code, _, _ := f.send("POST", base, tok, `{"title":"Plan"}`); code != 201 {
		t.Fatalf("tablero: %d", code)
	}
	code, board, _ := f.send("GET", base+"/1", tok, "")
	if code != 200 {
		t.Fatalf("leer: %d", code)
	}
	estado := board["fields"].([]any)[0].(map[string]any)["id"].(string)

	for _, mine := range []string{"/1/views", "/1/my-views"} {
		for _, n := range board["builtin_fields"].([]any) {
			name := n.(string)
			body := map[string]any{"name": name, "layout": "table", "sort": name, "columns": []string{name}}
			if name != "title" {
				body["group"] = name
			}
			raw, _ := json.Marshal(body)
			code, v, _ := f.send("POST", base+mine, tok, string(raw))
			if code != 201 || v["sort"] != name || v["columns"].([]any)[0] != name || name != "title" && v["group"] != name {
				t.Fatalf("%s %s: %d %v", mine, name, code, v)
			}
			if code, _, _ := f.send("GET", base+"/1/items?sort="+name, tok, ""); code != 200 {
				t.Fatalf("ítems por %s: %d", name, code)
			}
			if mine == "/1/my-views" { // el tope de vistas propias
				f.send("DELETE", base+mine+"/"+v["id"].(string), tok, "")
			}
		}
		// Un campo vale por nombre o por id y sale como id.
		code, v, _ := f.send("POST", base+mine, tok, `{"name":"campo","layout":"table","sort":"Estado","group":"`+estado+`"}`)
		if code != 201 || v["sort"] != estado || v["group"] != estado {
			t.Fatalf("%s campo: %d %v", mine, code, v)
		}
		one := base + mine + "/" + v["id"].(string)
		for field, body := range map[string]string{"sort": `{"sort":"titulo"}`, "group": `{"group":"title"}`} {
			for _, call := range [][2]string{{"PATCH", one}, {"POST", base + mine}} {
				b := body
				if call[0] == "POST" {
					b = `{"name":"mal","layout":"table",` + body[1:]
				}
				code, obj, _ := f.send(call[0], call[1], tok, b)
				e, _ := obj["error"].(map[string]any)
				d, _ := e["details"].(map[string]any)
				if allowed, _ := d["allowed"].([]any); code != 422 || d["field"] != field || len(allowed) == 0 {
					t.Fatalf("%s %s: %d %v", call[0], b, code, obj)
				}
			}
		}
	}

	// Una vista guardada con valores que hoy no se reconocen se lee, y devolverlos tal cual no falla.
	if _, err := f.pool.Exec(ctx, `UPDATE board_views SET config = '{"sort":"nada","group":"titulo"}'::jsonb WHERE name = 'campo'`); err != nil {
		t.Fatal(err)
	}
	code, board, _ = f.send("GET", base+"/1", tok, "")
	if code != 200 {
		t.Fatalf("leer con valores raros: %d %v", code, board)
	}
	for _, x := range board["views"].([]any) {
		v := x.(map[string]any)
		if v["name"] != "campo" || v["mine"] == true {
			continue
		}
		if v["sort"] != "nada" || v["group"] != "title" {
			t.Fatalf("salen como están: %v", v)
		}
		if code, obj, _ := f.send("PATCH", base+"/1/views/"+v["id"].(string), tok, `{"sort":"nada","group":"title"}`); code != 200 {
			t.Fatalf("devolverlos: %d %v", code, obj)
		}
	}
}
