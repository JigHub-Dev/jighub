package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// Lo que escriben las herramientas de código, para la tabla de permisos_test.go. list_files y read_file solo leen.
func init() {
	read := herramientas["list_boards"]
	read.args = []map[string]any{{"project": "a/b", "path": "x.go"}, {"project": "a/b", "path": "x.go", "proposal": 3}}
	herramientas["read_file"] = read
	read.args = []map[string]any{{"project": "a/b"}}
	herramientas["list_files"] = read
	read.args = []map[string]any{{"project": "a/b", "query": "x"}, {"project": "a/b", "query": "*.go", "ref": 3, "limit": 5}}
	herramientas["find_files"] = read
	w := herramientas["react_release"]
	w.args = []map[string]any{{"project": "a/b", "base": 1, "motive": "m", "files": []map[string]any{{"path": "x", "content": ""}}}}
	w.escribe = []string{"POST /api/v1/projects/a/b/commits"}
	herramientas["write_files"] = w
	l := herramientas["react_release"]
	l.args = []map[string]any{{"project": "a/b", "change": 3}, {"project": "a/b", "change": 3, "target": "@1"}, {"project": "a/b", "issue": 1, "remove": 2}}
	l.escribe = []string{"POST /api/v1/projects/a/b/changes/3/links", "DELETE /api/v1/projects/a/b/issues/1/links/2"}
	herramientas["manual_links"] = l
}

// codeSession es una sesión contra una API de mentira que contesta siempre lo mismo y anota lo que le piden.
func codeSession(status int, answer string, seen *string) (context.Context, *session) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := ""
		if r.Body != nil {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
		}
		*seen = strings.TrimSpace(r.Method + " " + r.URL.RequestURI() + " " + body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	})
	ctx := context.Background()
	return ctx, &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
}

func TestWriteFilesDiceQuePaso(t *testing.T) {
	var seen string
	content := ""
	in := writeFilesInput{Project: "a/b", Base: 7, Motive: "m", Files: []writeFileIn{{Path: "x", Content: &content}, {Path: "y", Delete: true}}}
	for answer, want := range map[string]string{
		`{"tx":8}`: "Entró @8.",
		`{"proposal":4,"pending_approval":false}`:     "quedó como propuesta #4",
		`{"pending_approval":true,"approval":"A3"}`:   "retenido por la aprobación A3",
		`{"tx":9,"warnings":["ojo con x"]}`:           "Aviso: ojo con x",
		`{"tx":9,"check_skipped":"sin verificación"}`: "Sin comprobación previa: sin verificación",
		`{"tx":9,"check_skipped":"host_only"}`:        "el servidor de esta instalación no ejecuta código.",
	} {
		ctx, s := codeSession(http.StatusCreated, answer, &seen)
		got, err := s.writeFiles(ctx, in)
		if err != nil || !strings.Contains(got, want) {
			t.Errorf("%s: %v %q", answer, err, got)
		}
	}
	if want := `POST /api/v1/projects/a/b/commits {"base_tx":7,"files":[{"path":"x","content":""},{"path":"y","delete":true}],"motive":"m"}`; seen != want {
		t.Errorf("pidió %q", seen)
	}
}

func TestWriteFilesDicePorQueNoEscribio(t *testing.T) {
	var seen string
	content := "x"
	ctx, s := codeSession(http.StatusConflict, `{"error":{"code":"conflict","message":"Chocan archivos.","details":{"base_tx":7,"tip":12,`+
		`"conflicts":[{"path":"a.go","why":"cambió después","txs":[11]}],"problems":[{"path":"b.go","why":"no existe"}],"paths":["c.env"]}}}`, &seen)
	_, err := s.writeFiles(ctx, writeFilesInput{Project: "a/b", Base: 7, Motive: "m", Files: []writeFileIn{{Path: "a.go", Content: &content}}})
	if err == nil {
		t.Fatal("sin error")
	}
	for _, want := range []string{"Chocan archivos.", "a.go: cambió después (lo cambió @11)", "b.go: no existe", "c.env", "allow_secrets", "base=12"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("falta %q en %q", want, err.Error())
		}
	}
}

func TestWriteFilesSinBaseNombraElParametro(t *testing.T) {
	var seen string
	content := "x"
	ctx, s := codeSession(http.StatusUnprocessableEntity, `{"error":{"code":"base_required","message":"Falta base_tx: GET …/changes?limit=1"}}`, &seen)
	_, err := s.writeFiles(ctx, writeFilesInput{Project: "a/b", Motive: "m", Files: []writeFileIn{{Path: "a.go", Content: &content}}})
	if err == nil {
		t.Fatal("sin error")
	}
	for _, want := range []string{"«base»", "read_file", "list_changes"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("falta %q en %q", want, err.Error())
		}
	}
	if strings.Contains(err.Error(), "base_tx") || strings.Contains(err.Error(), "GET ") {
		t.Errorf("habla de la API: %q", err.Error())
	}
}

func TestReadFileDaElNYSigue(t *testing.T) {
	var seen string
	long := strings.Repeat("a", textHistoryOutput-3)
	ctx, s := codeSession(http.StatusOK, `{"path":"x.go","tx":5,"kind":"file","size":100,"encoding":"utf-8","content":"  uno\n`+long+`\ntres\n"}`, &seen)
	got, err := s.readFile(ctx, readFileInput{Project: "a/b", Path: "x.go", Ref: 5})
	if err != nil || seen != "GET /api/v1/projects/a/b/file?path=x.go&ref=5" {
		t.Fatalf("%v %q", err, seen)
	}
	for _, want := range []string{"base=5", "\n  uno\n", "Líneas 1 a 1 de 3.", "offset=2 y ref=5"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q", want)
		}
	}
	if got, err = s.readFile(ctx, readFileInput{Project: "a/b", Path: "x.go", Offset: 3}); err != nil || !strings.Contains(got, "\ntres\n") || !strings.Contains(got, "Líneas 3 a 3 de 3.") {
		t.Errorf("desde la 3: %v", err)
	}
}

func TestReadFileBinarioSoloTamano(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"path":"x.png","tx":5,"kind":"file","size":3,"encoding":"base64","content":"AAEC"}`, &seen)
	got, err := s.readFile(ctx, readFileInput{Project: "a/b", Path: "x.png"})
	if err != nil || !strings.Contains(got, "3 bytes") || strings.Contains(got, "AAEC") {
		t.Errorf("%v %q", err, got)
	}
}

func TestListFiles(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"tx":9,"path":"src","entries":[{"path":"src/sub","kind":"dir","files":2,"last_tx":3},{"path":"src/a.go","kind":"file","size":10,"last_tx":9}]}`, &seen)
	got, err := s.listFiles(ctx, listFilesInput{Project: "a/b", Path: "/src/"})
	if err != nil || seen != "GET /api/v1/projects/a/b/tree?path=src&limit=1000" {
		t.Fatalf("%v %q", err, seen)
	}
	for _, want := range []string{"@9, 2 entradas", "- src/sub/ (2 archivos, @3)", "- src/a.go (10 bytes, @9)"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
}

func TestListFilesConCambios(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"tx":9,"path":"","entries":[{"path":"a.go","kind":"file","size":10,"last_tx":9,"last_change":{"tx":9,"agent":"robot","human":"ana","motive":"Arregla el login"}}]}`, &seen)
	got, err := s.listFiles(ctx, listFilesInput{Project: "a/b", Ref: 9, Changes: true})
	if err != nil || seen != "GET /api/v1/projects/a/b/tree?ref=9&changes=true&limit=1000" {
		t.Fatalf("%v %q", err, seen)
	}
	for _, want := range []string{"- a.go (10 bytes, @9): ", "robot de ana", "Arregla el login"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
}

// Una carpeta que no cabe en un tramo se sigue por nombre y en el mismo @N.
func TestListFilesPorTramos(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"tx":9,"path":"","total":3000,"next":"b.go","entries":[{"path":"a.go","kind":"file","size":1,"last_tx":9},{"path":"b.go","kind":"file","size":1,"last_tx":9}]}`, &seen)
	got, err := s.listFiles(ctx, listFilesInput{Project: "a/b", After: "A.go"})
	if err != nil || seen != "GET /api/v1/projects/a/b/tree?after=A.go&limit=1000" {
		t.Fatalf("%v %q", err, seen)
	}
	for _, want := range []string{"@9, 3000 entradas", `Sigue con after="b.go" y ref=9.`} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
}

func TestManualLinks(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"links":[{"id":4,"rel":"relates","incoming":true,"ref":"@2","title":"otro"}]}`, &seen)
	got, err := s.manageLinks(ctx, manageLinksInput{Project: "a/b", Issue: 1, Target: "@2"})
	if err != nil || seen != `POST /api/v1/projects/a/b/issues/1/links {"rel":"","target":"@2"}` || !strings.Contains(got, "- [4] relates @2 otro (puesto desde el otro lado") {
		t.Errorf("añadir: %v %q %q", err, seen, got)
	}
	if _, err = s.manageLinks(ctx, manageLinksInput{Project: "a/b", Change: 3, Remove: 4}); err != nil || seen != "DELETE /api/v1/projects/a/b/changes/3/links/4" {
		t.Errorf("quitar: %v %q", err, seen)
	}
	seen = ""
	if _, err = s.manageLinks(ctx, manageLinksInput{Project: "a/b", Change: 3, Issue: 1}); err == nil || seen != "" {
		t.Errorf("dos a la vez: %v %q", err, seen)
	}
	if _, err = s.manageLinks(ctx, manageLinksInput{Project: "a/b", Proposal: 5, Target: "#1", Rel: "fixes"}); err != nil || seen != `POST /api/v1/projects/a/b/proposals/5/links {"rel":"fixes","target":"#1"}` {
		t.Errorf("propuesta: %v %q", err, seen)
	}
}

// Con proposal, read_file pide el archivo como queda con ella y avisa de que no es el tronco.
func TestReadFileConPropuesta(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"number":3,"version":2,"base_tx":7,"path":"x.go","op":"modify","size":8,"encoding":"utf-8","content":"uno\ndos\n"}`, &seen)
	got, err := s.readFile(ctx, readFileInput{Project: "a/b", Path: "x.go", Proposal: 3})
	if err != nil || seen != "GET /api/v1/projects/a/b/proposals/3/file?path=x.go" {
		t.Fatal(seen, err)
	}
	if !strings.Contains(got, "propuesta #3, versión 2, sobre @7") || !strings.Contains(got, "\ndos\n") {
		t.Fatal(got)
	}
	if got, err = s.readFile(ctx, readFileInput{Project: "a/b", Path: "x.go", Proposal: 3, Limit: 1}); err != nil || !strings.Contains(got, "offset=2 y proposal=3") {
		t.Fatal(got, err)
	}
	if _, err := s.readFile(ctx, readFileInput{Project: "a/b", Path: "x.go", Proposal: 3, Ref: 5}); err == nil {
		t.Fatal("proposal con ref debería fallar")
	}
}

func TestWriteFilesAplicaUnParche(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"dry_run":true,"base_tx":7,"via":"land","preview":[{"path":"a.go","op":"modify","added":1,"removed":1,"diff":"@@ -1 +1 @@\n-uno\n+dos\n"}],"zones":["infra"]}`, &seen)
	got, err := s.writeFiles(ctx, writeFilesInput{Project: "a/b", Motive: "m", Patch: "P", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"no se escribió nada", "base=7", "a.go (+1 -1)", "+dos", "infra"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
	if want := `POST /api/v1/projects/a/b/commits {"base_tx":0,"dry_run":true,"motive":"m","patch":"P"}`; seen != want {
		t.Errorf("pidió %q", seen)
	}
	content := ""
	if _, err := s.writeFiles(ctx, writeFilesInput{Project: "a/b", Motive: "m", Patch: "P", Files: []writeFileIn{{Path: "x", Content: &content}}}); err == nil {
		t.Error("patch y files a la vez")
	}
}
