package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// Las filas de estas herramientas en la tabla de permisos_test.go.
func init() {
	filter := "00000000-0000-0000-0000-000000000001"
	rows := map[string]struct {
		args    []map[string]any
		escribe []string
	}{
		"list_releases": {args: []map[string]any{{"project": "a/b"}}},
		"update_release": {[]map[string]any{{"project": "a/b", "tag": "v1", "title": "t"}, {"project": "a/b", "tag": "v1", "delete": true},
			{"project": "a/b", "tag": "v1", "remove_asset": "x.bin"}, {"project": "a/b", "tag": "v1", "publish_at": "2027-01-02T15:00:00Z"},
			{"project": "a/b", "tag": "v1", "unschedule": true}, {"project": "a/b", "tag": "v1", "withdraw": "falla"}, {"project": "a/b", "tag": "v1", "restore": true}},
			[]string{"PATCH /api/v1/projects/a/b/releases/v1", "DELETE /api/v1/projects/a/b/releases/v1", "DELETE /api/v1/projects/a/b/releases/v1/assets/x.bin",
				"PUT /api/v1/projects/a/b/releases/v1/schedule", "DELETE /api/v1/projects/a/b/releases/v1/schedule",
				"PUT /api/v1/projects/a/b/releases/v1/withdrawn", "DELETE /api/v1/projects/a/b/releases/v1/withdrawn"}},
		"next_release_version": {args: []map[string]any{{"project": "a/b"}, {"project": "a/b", "trunk": "v1", "change": 3}}},
		"release_notes":        {[]map[string]any{{"project": "a/b"}}, []string{"POST /api/v1/projects/a/b/releases/generate-notes"}},
		"issue_filters": {[]map[string]any{{"project": "a/b"}, {"project": "a/b", "action": "create", "name": "n", "query": "is:open"},
			{"project": "a/b", "action": "edit", "id": filter, "pinned": true}, {"project": "a/b", "action": "alert", "id": filter, "alert": true},
			{"project": "a/b", "action": "delete", "id": filter}},
			[]string{"POST /api/v1/projects/a/b/issue-filters", "PATCH /api/v1/projects/a/b/issue-filters/" + filter,
				"PUT /api/v1/projects/a/b/issue-filters/" + filter + "/alert", "DELETE /api/v1/projects/a/b/issue-filters/" + filter}},
		"list_properties": {args: []map[string]any{{"org": "a"}, {"project": "a/b"}, {"org": "a", "match": "x=y"}}},
		"manage_property": {[]map[string]any{{"org": "a", "action": "create", "name": "n"}, {"org": "a", "action": "delete", "name": "n"}},
			[]string{"POST /api/v1/orgs/a/properties", "DELETE /api/v1/orgs/a/properties/n"}},
		"set_project_properties": {[]map[string]any{{"org": "a", "projects": []string{"b"}, "properties": map[string]any{"n": "v"}}},
			[]string{"PATCH /api/v1/orgs/a/property-values"}},
		"set_project_template": {[]map[string]any{{"project": "a/b", "template": true}, {"project": "a/b", "template": false}},
			[]string{"PUT /api/v1/projects/a/b/template", "DELETE /api/v1/projects/a/b/template"}},
		"analysis_reports": {args: []map[string]any{{"project": "a/b"}, {"project": "a/b", "change": 3}}},
		"test_results":     {args: []map[string]any{{"project": "a/b", "change": 3}, {"project": "a/b", "proposal": 2}, {"project": "a/b", "view": "flaky"}, {"project": "a/b", "view": "slow"}}},
		"upload_analysis": {[]map[string]any{{"project": "a/b", "change": 3, "report": "{}"},
			{"project": "a/b", "change": 3, "kind": "coverage", "format": "lcov", "report": "end_of_record"}},
			[]string{"POST /api/v1/projects/a/b/changes/3/analysis/sarif", "POST /api/v1/projects/a/b/changes/3/analysis/coverage"}},
	}
	for name, row := range rows {
		herramientas[name] = row
	}
}

// restoSession es una sesión sobre una API de mentira que apunta lo que le piden y contesta answer.
func restoSession(answer string, seen *[]string) *session {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		line := r.Method + " " + r.URL.RequestURI()
		if len(body) > 0 {
			line += " " + r.Header.Get("Content-Type") + " " + strings.TrimSpace(string(body))
		}
		*seen = append(*seen, line)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	})
	ctx := context.Background()
	return &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
}

func TestUpdateReleaseUnaSolaCosa(t *testing.T) {
	var seen []string
	s := restoSession(`{"tag":"v1","state":"draft","tx":4}`, &seen)
	title := "Otra"
	if _, err := s.updateRelease(context.Background(), releaseUpdateInput{Project: "a/b", Tag: "v1", Title: &title, Delete: true}); err == nil || len(seen) != 0 {
		t.Errorf("dos cosas a la vez: %v %v", err, seen)
	}
	if _, err := s.updateRelease(context.Background(), releaseUpdateInput{Project: "a/b", Tag: "v1", Title: &title}); err != nil {
		t.Fatal(err)
	}
	want := []string{`PATCH /api/v1/projects/a/b/releases/v1 application/json {"title":"Otra"}`}
	if !slices.Equal(seen, want) {
		t.Errorf("pidió %v", seen)
	}
}

func TestEditarPropiedadConservaLoQueNoSeDice(t *testing.T) {
	var seen []string
	s := restoSession(`{"data":[{"name":"Equipo","type":"list","options":["a","b"],"required":true,"default":"a"}]}`, &seen)
	if _, err := s.manageProperty(context.Background(), propertyInput{Org: "acme", Action: "edit", Name: "equipo", NewName: "Grupo"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /api/v1/orgs/acme/properties?limit=100",
		`PUT /api/v1/orgs/acme/properties/equipo application/json {"name":"Grupo","type":"list","options":["a","b"],"required":true,"default":"a"}`}
	if !slices.Equal(seen, want) {
		t.Errorf("pidió %v", seen)
	}
}

func TestEnviarInformeVaTalCual(t *testing.T) {
	var seen []string
	s := restoSession(`{"id":"x","tx":3,"kind":"coverage","tool":"lcov","results":1}`, &seen)
	out, err := s.uploadAnalysis(context.Background(), analysisUploadInput{Project: "a/b", Change: 3, Kind: "coverage", Format: "lcov", Report: "SF:a.go"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /api/v1/projects/a/b/changes/3/analysis/coverage?format=lcov text/plain; charset=utf-8 SF:a.go"}
	if !slices.Equal(seen, want) || !strings.Contains(out, "TEXTO AJENO") {
		t.Errorf("pidió %v; contestó %q", seen, out)
	}
	seen = nil
	if _, err := s.uploadAnalysis(context.Background(), analysisUploadInput{Project: "a/b", Change: 3, Report: strings.Repeat("x", maxUploadedReport+1)}); err == nil || len(seen) != 0 {
		t.Errorf("un informe enorme no se manda: %v", seen)
	}
}

func TestAdjuntoVaTalCual(t *testing.T) {
	var seen []string
	s := restoSession(`{"name":"sumas.txt","size":4,"sha256":"ab"}`, &seen)
	if _, err := s.uploadReleaseFile(context.Background(), releaseFileInput{Project: "a/b", Tag: "v1", Name: "a/b", Content: "x"}); err == nil || len(seen) != 0 {
		t.Errorf("un nombre con carpetas no se manda: %v %v", err, seen)
	}
	out, err := s.uploadReleaseFile(context.Background(), releaseFileInput{Project: "a/b", Tag: "v1", Name: "sumas.txt", Content: "hola"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /api/v1/projects/a/b/releases/v1/assets/sumas.txt application/octet-stream hola"}
	if !slices.Equal(seen, want) || !strings.Contains(out, "Subido sumas.txt") {
		t.Errorf("pidió %v; contestó %q", seen, out)
	}
	seen = nil
	if _, err := s.uploadReleaseFile(context.Background(), releaseFileInput{Project: "a/b", Tag: "v1", Name: "sumas.txt", Content: "hola", Replace: true}); err != nil {
		t.Fatal(err)
	}
	want = []string{"POST /api/v1/projects/a/b/releases/v1/assets/sumas.txt?replace=true application/octet-stream hola"}
	if !slices.Equal(seen, want) {
		t.Errorf("sustituir pidió %v", seen)
	}
}
