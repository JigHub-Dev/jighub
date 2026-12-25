package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// commitJig es un jigd con el tronco en @5: README.md (@2), docs/guia.md (@5) y main.go (@1). En @3 estaba además viejo.txt.
// Anota en sent cada `land`.
func commitJig(t *testing.T, sent *[]map[string]any) *jigd.Client {
	file := func(path, name string, last int) map[string]any {
		return map[string]any{"name": name, "path": path, "kind": "file", "size": 4, "mode": "100644", "hash": "abc", "last_tx": last}
	}
	return fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "project_info":
			return map[string]any{"scan": conReglas}, ""
		case "ping":
			return map[string]any{"capabilities": []string{"land_files_base"}}, ""
		case "log":
			return map[string]any{"tip": 5}, ""
		case "tree":
			dir, _ := args["path"].(string)
			var entries []any
			switch dir {
			case "":
				entries = []any{file("README.md", "README.md", 2), file("main.go", "main.go", 1),
					map[string]any{"name": "docs", "path": "docs", "kind": "dir", "files": 1, "last_tx": 5}}
				if args["tx"] == float64(3) {
					entries = append(entries, file("viejo.txt", "viejo.txt", 3))
				}
			case "docs":
				entries = []any{file("docs/guia.md", "guia.md", 5)}
			default:
				return nil, "NotFound"
			}
			return map[string]any{"tx": args["tx"], "path": dir, "entries": entries}, ""
		case "land":
			*sent = append(*sent, args)
			return map[string]any{"landed": true, "tx": 6}, ""
		}
		return nil, "InvalidArgument"
	})
}

const commitsURL = "/api/v1/projects/acme/cerrado/commits"

func (f *fixture) commit(token, key, body string) (int, string) {
	req := httptest.NewRequest("POST", commitsURL, strings.NewReader(body))
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestCommitsAPI(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	f.a.SetTools(api.Tools{JD: commitJig(t, &sent)})
	const body = `{"base_tx":5,"motive":"pone al día la guía","files":[{"path":"README.md","content":"# Hola\n"},{"path":"docs/nuevo.md","content_base64":"aG9sYQ=="},{"path":"main.go","delete":true}]}`

	if code, _, _ := f.send("POST", commitsURL, "", body); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d", code)
	}
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, o, _ := f.send("POST", commitsURL, reader, body); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("token de solo lectura: %d %v", code, o)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)

	one := func(base, files string) string {
		return `{"base_tx":` + base + `,"motive":"x","files":[` + files + `]}`
	}
	for _, c := range []struct {
		name, body string
		status     int
		code       string
	}{
		{"sin base", `{"motive":"x","files":[{"path":"a","content":"a"}]}`, 422, "base_required"},
		{"sin motivo", `{"base_tx":5,"files":[{"path":"a","content":"a"}]}`, 422, "invalid"},
		{"sin archivos", one("5", ""), 422, "invalid"},
		{"autor ajeno", `{"base_tx":5,"motive":"x","author":"beto","files":[{"path":"a","content":"a"}]}`, 400, "invalid_request"},
		{"campo ajeno en un archivo", one("5", `{"path":"a","content":"a","agent":"beto"}`), 400, "invalid_request"},
		{"texto y base64", one("5", `{"path":"a","content":"a","content_base64":"YQ=="}`), 422, "invalid"},
		{"jig.toml", one("5", `{"path":"jig.toml","content":"a"}`), 422, "invalid_paths"},
		{"borrar jig.toml", one("5", `{"path":"jig.toml","delete":true}`), 422, "invalid_paths"},
		{".jig", one("5", `{"path":".jig/x","content":"a"}`), 422, "invalid_paths"},
		{"borrar en .git", one("5", `{"path":".git/config","delete":true}`), 422, "invalid_paths"},
		{"salirse", one("5", `{"path":"a/../../b","content":"a"}`), 422, "invalid_paths"},
		{"absoluta", one("5", `{"path":"/etc/passwd","content":"a"}`), 422, "invalid_paths"},
		{"node_modules", one("5", `{"path":"node_modules/x.js","content":"a"}`), 422, "invalid_paths"},
		{"dos veces", one("5", `{"path":"a","content":"a"},{"path":"a","delete":true}`), 422, "invalid_paths"},
		{"borrar lo que no está", one("5", `{"path":"no-esta.txt","delete":true}`), 422, "invalid_paths"},
		{"borrar una carpeta", one("5", `{"path":"docs","delete":true}`), 422, "invalid_paths"},
		{"borrar con otras mayúsculas", one("5", `{"path":"readme.md","delete":true}`), 422, "invalid_paths"},
		{"base del futuro", one("9", `{"path":"a","content":"a"}`), 422, "invalid_base"},
		{"cambió después", one("4", `{"path":"docs/guia.md","content":"a"}`), 409, "conflict"},
		{"borrar lo que cambió", one("4", `{"path":"docs/guia.md","delete":true}`), 409, "conflict"},
		{"se borró después", one("3", `{"path":"viejo.txt","content":"a"}`), 409, "conflict"},
		{"uno bien y uno en conflicto", one("4", `{"path":"a","content":"a"},{"path":"docs/guia.md","content":"a"}`), 409, "conflict"},
		{"secreto sin confirmar", one("5", `{"path":"secrets.json","content":"A=1"}`), 422, "possible_secret"},
		{"archivo de claves", one("5", `{"path":".env","content":"A=1"}`), 422, "invalid_paths"},
		{"archivo de claves confirmado", `{"base_tx":5,"motive":"ejemplo","allow_secrets":[".env"],"files":[{"path":".env","content":"A=1"}]}`, 422, "invalid_paths"},
		{"cuerpo de más de 12 MiB", one("5", `{"path":"a","content":"`+strings.Repeat("a", 12<<20)+`"}`), 413, "too_large"},
	} {
		if code, o, _ := f.send("POST", commitsURL, tok, c.body); code != c.status || errCode(o) != c.code {
			t.Errorf("%s: %d %v", c.name, code, o)
		}
	}
	if code, o, _ := f.send("POST", commitsURL+"?trunk=propuesta/1", tok, body); code != 422 {
		t.Errorf("otro tronco: %d %v", code, o)
	}
	if len(sent) != 0 {
		t.Fatalf("nada de lo anterior debía escribir: %v", sent)
	}

	code, o, _ := f.send("POST", commitsURL, tok, body)
	if code != 201 || o["tx"] != float64(6) || o["files"] != float64(3) || o["pending_approval"] != false || o["proposal"] != nil ||
		o["url"] != "https://hub.example.com/acme/cerrado/cambio/6" {
		t.Fatalf("escribir: %d %v", code, o)
	}
	if len(sent) != 1 || sent[0]["base"] != "@5" || sent[0]["if_unchanged_since"] != "@5" || sent[0]["agent"] != "ana" || sent[0]["human"] != "ana" ||
		sent[0]["motive"] != "pone al día la guía" || sent[0]["author"] != nil {
		t.Fatalf("lo mandado a jig: %v", sent)
	}
	files := sent[0]["files"].([]any)
	if len(files) != 3 || files[2].(map[string]any)["path"] != "main.go" || files[2].(map[string]any)["delete"] != true {
		t.Fatalf("archivos: %v", files)
	}
	var audited int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'code.commit' AND token_id IS NOT NULL AND detail->>'deleted' = '1'`).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("auditoría: %d %v", audited, err)
	}

	sent = nil
	if code, o, _ := f.send("POST", commitsURL, tok, `{"base_tx":5,"motive":"ejemplo","allow_secrets":["secrets.json"],"files":[{"path":"secrets.json","content":"A=1"}]}`); code != 201 {
		t.Fatalf("secreto confirmado: %d %v", code, o)
	}
}

// Repetir un envío con la misma Idempotency-Key no escribe dos veces; la misma clave con otro cuerpo no vale.
func TestCommitsAPIIdempotency(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	f.a.SetTools(api.Tools{JD: commitJig(t, &sent)})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	const body = `{"base_tx":5,"motive":"una vez","files":[{"path":"a.txt","content":"a"}]}`

	code, first := f.commit(tok, "envio-1", body)
	if code != 201 {
		t.Fatalf("primera: %d %s", code, first)
	}
	if code, again := f.commit(tok, "envio-1", body); code != 201 || again != first {
		t.Fatalf("repetida: %d %s", code, again)
	}
	if len(sent) != 1 {
		t.Fatalf("debía entrar una vez: %v", sent)
	}
	f.restart() // tampoco después de un reinicio
	f.a.SetTools(api.Tools{JD: commitJig(t, &sent)})
	if code, again := f.commit(tok, "envio-1", body); code != 201 || again != first || len(sent) != 1 {
		t.Fatalf("tras reiniciar: %d %s %v", code, again, sent)
	}
	if code, o := f.commit(tok, "envio-1", `{"base_tx":5,"motive":"otra","files":[{"path":"b.txt","content":"b"}]}`); code != 422 || !strings.Contains(o, "idempotency_key_reused") {
		t.Fatalf("otra cosa con la misma clave: %d %s", code, o)
	}
	// Lo que no escribió nada se puede repetir con la misma clave.
	if code, _ := f.commit(tok, "envio-2", `{"base_tx":5,"motive":"x","files":[]}`); code != 422 {
		t.Fatalf("vacío: %d", code)
	}
	if code, _ := f.commit(tok, "envio-2", `{"base_tx":5,"motive":"x","files":[]}`); code != 422 {
		t.Fatalf("vacío repetido: %d", code)
	}
}

// Sin permiso de entrar en el tronco (el token o las reglas del proyecto), el cambio queda como propuesta; archivado o bloqueado,
// nada.
func TestCommitsAPIPermisos(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var sent []map[string]any
	empty := fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{"land_files_base"}}, ""
		case "log":
			return map[string]any{"tip": 1}, ""
		case "tree":
			return map[string]any{"tx": args["tx"], "entries": []any{}}, ""
		case "land":
			sent = append(sent, args)
			return map[string]any{"landed": true, "tx": 2}, ""
		}
		return nil, "InvalidArgument"
	})
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs, JD: empty})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q)})
	const body = `{"base_tx":1,"motive":"una guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`
	const pub = "/api/v1/projects/acme/abierto/commits"

	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	code, o, _ := f.send("POST", pub, tok, body)
	if code != 201 || o["proposal"] == nil || o["tx"] != nil {
		t.Fatalf("token de propuesta: %d %v", code, o)
	}

	// Las reglas de un proyecto las fija quien es dueño (project.access); ana solo mantiene.
	olga, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "olga", DisplayName: "Olga"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: olga.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := f.acc.SetProjectRules(ctx, f.caller(olga), f.priv, accounts.ProjectRulesInput{RequireReview: true}); err != nil {
		t.Fatal(err)
	}
	owner := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	code, o, _ = f.send("POST", commitsURL, owner, body)
	if code != 201 || o["proposal"] == nil || o["tx"] != nil {
		t.Fatalf("con revisión exigida: %d %v", code, o)
	}
	if len(sent) != 0 {
		t.Fatalf("ninguno de los dos entra en el tronco: %v", sent)
	}

	if err := f.q.SanctionBlock(ctx, store.SanctionBlockParams{ProjectID: f.pub.ID, UserID: f.beto.ID, Reason: "spam", CreatedBy: &f.ana.ID}); err != nil {
		t.Fatal(err)
	}
	for _, perms := range [][]authz.Action{{authz.ProjectRead, authz.ProjectPropose}, {authz.ProjectRead, authz.ProjectLand}} {
		if code, o, _ := f.send("POST", pub, f.token(t, f.beto, f.beto, perms...), body); code != 403 {
			t.Fatalf("bloqueado %v: %d %v", perms, code, o)
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE projects SET archived_at = now() WHERE id = $1`, f.priv.ID); err != nil {
		t.Fatal(err)
	}
	if code, o, _ := f.send("POST", commitsURL, owner, body); code != 403 || errCode(o) != "project_archived" {
		t.Fatalf("archivado: %d %v", code, o)
	}
	if len(sent) != 0 {
		t.Fatalf("no debía escribir: %v", sent)
	}
}
