package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

// parcheJig es un tronco en @5 con un solo archivo, README.md. Anota en sent cada `land`.
func parcheJig(t *testing.T, sent *[]map[string]any) *jigd.Client {
	return fakeJigd(t, func(op string, args map[string]any) (any, string) {
		path, _ := args["path"].(string)
		switch op {
		case "project_info":
			return map[string]any{"scan": conReglas}, ""
		case "ping":
			return map[string]any{"capabilities": []string{jigd.CapLandFilesBase}}, ""
		case "log":
			return map[string]any{"tip": 5}, ""
		case "tree":
			if path != "" {
				return nil, "NotFound"
			}
			return map[string]any{"tx": args["tx"], "path": "", "entries": []any{map[string]any{"name": "README.md", "path": "README.md",
				"kind": "file", "size": 5, "mode": "100644", "hash": "abc", "last_tx": 4}}}, ""
		case "cat":
			if path != "README.md" {
				return nil, "NotFound"
			}
			return map[string]any{"tx": args["tx"], "path": path, "kind": "file", "mode": "100644", "size": 5, "eof": true,
				"encoding": "utf8", "content": "hola\n"}, ""
		case "land":
			*sent = append(*sent, args)
			return map[string]any{"landed": true, "tx": 6}, ""
		}
		return nil, "InvalidArgument"
	})
}

// conParches monta las dos cosas que usa `patch`: el jigd y las propuestas, que son quienes aplican el parche.
func conParches(t *testing.T, f *fixture, sent *[]map[string]any) {
	jd := parcheJig(t, sent)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, jd, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs, JD: jd})
	f.a.SetProposals(api.ProposalTools{Props: svc})
}

func parcheBody(t *testing.T, fields map[string]any) string {
	t.Helper()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCommitsAplicaUnParche(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	conParches(t, f, &sent)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)
	const patch = "--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-hola\n+adiós\n"

	code, body := f.commit(tok, "", parcheBody(t, map[string]any{"patch": patch, "dry_run": true}))
	if code != http.StatusOK || !strings.Contains(body, `"dry_run":true`) || !strings.Contains(body, `"via":"land"`) || !strings.Contains(body, `"base_tx":5`) {
		t.Fatalf("ensayo: %d %s", code, body)
	}
	if len(sent) != 0 {
		t.Fatalf("un ensayo no escribe: %v", sent)
	}
	if code, body = f.commit(tok, "", parcheBody(t, map[string]any{"patch": patch, "base_tx": 5, "motive": "despide"})); code != http.StatusCreated || len(sent) != 1 {
		t.Fatalf("aplicar: %d %s", code, body)
	}
	for name, bad := range map[string]map[string]any{
		"no encaja":   {"patch": "--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-otra\n+x\n", "motive": "x"},
		"ruta fuera":  {"patch": "--- /dev/null\n+++ b/../x\n@@ -0,0 +1 @@\n+x\n", "motive": "x"},
		"carpeta jig": {"patch": "--- /dev/null\n+++ b/.jig/x\n@@ -0,0 +1 @@\n+x\n", "motive": "x"},
		"jig.toml":    {"patch": "--- /dev/null\n+++ b/jig.toml\n@@ -0,0 +1 @@\n+x\n", "motive": "x"},
		"con files":   {"patch": patch, "motive": "x", "files": []any{map[string]any{"path": "a", "delete": true}}},
		"sin patch":   {"dry_run": true, "motive": "x", "base_tx": 5, "files": []any{map[string]any{"path": "a", "delete": true}}},
	} {
		if code, body = f.commit(tok, "", parcheBody(t, bad)); code != http.StatusUnprocessableEntity || len(sent) != 1 {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
}

func TestViaClaveAplicarUnParche(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	conParches(t, f, &sent)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)
	patch := "--- /dev/null\n+++ b/conf.txt\n@@ -0,0 +1 @@\n+" + claveDeMentira() + "\n"
	if code, o, _ := f.send("POST", commitsURL, tok, parcheBody(t, map[string]any{"base_tx": 5, "motive": "una clave", "patch": patch})); code != http.StatusUnprocessableEntity || errCode(o) != "possible_secret" {
		t.Fatalf("sin confirmar: %d %v", code, o)
	}
	if len(sent) != 0 {
		t.Fatalf("la clave llegó a jig: %v", sent)
	}
}

func TestParcheAlRevesYPorTramo(t *testing.T) {
	f := setup(t)
	const diff = "--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-hola\n+adiós\n@@ -10 +10 @@\n-diez\n+once\n"
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		if op != "diff" {
			return nil, "InvalidArgument"
		}
		return map[string]any{"files": []any{map[string]any{"path": "README.md", "op": "modify", "added": 2, "removed": 2, "diff": diff}}}, ""
	})})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead)
	get := func(query string) (int, string) {
		req := httptest.NewRequest("GET", "/api/v1/projects/acme/cerrado/changes/2/patch?"+query, nil)
		req.RemoteAddr = "198.51.100.3:5555"
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	code, body := get("path=README.md&reverse=true&line=10")
	if code != http.StatusOK || !strings.Contains(body, "-once\n+diez\n") || strings.Contains(body, "hola") {
		t.Fatalf("tramo al revés: %d %s", code, body)
	}
	if code, body = get("path=README.md&line=5"); code != http.StatusUnprocessableEntity {
		t.Errorf("línea fuera de todo tramo: %d %s", code, body)
	}
	if code, body = get("line=1"); code != http.StatusBadRequest {
		t.Errorf("line sin path: %d %s", code, body)
	}
}
