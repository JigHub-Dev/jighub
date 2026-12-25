package mcpsrv

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCSVCortadoLoDice(t *testing.T) {
	cut := true
	ctx, s := apiSession(func(w http.ResponseWriter, _ *http.Request) {
		if cut {
			w.Header().Set("X-Jighub-Truncado", "true")
		}
		_, _ = io.WriteString(w, "a,b\n1,2\n")
	})
	got, err := s.projectStatsCSV(ctx, projectStatsInput{Project: "a/b"})
	if err != nil || !strings.Contains(got, "1,2\n") || !strings.Contains(got, "=====\nHay más: el archivo está cortado; pide menos días.") {
		t.Fatalf("%v %q", err, got)
	}
	cut = false
	got, err = s.projectStatsCSV(ctx, projectStatsInput{Project: "a/b"})
	if err != nil || !strings.Contains(got, "a,b\n  1,2\n") || strings.Contains(got, "Hay más") {
		t.Fatalf("%v %q", err, got)
	}
}

func TestListasConTopeFijoDicenQueHayMasPorMCP(t *testing.T) {
	ctx, s := partialSession(map[string]string{
		"GET /api/v1/projects/a/b/former-names": `{"names":[{"tx":9,"from":"b.go"},{"tx":5,"from":"a.go"}],"truncated":true}`,
		"GET /api/v1/instance/jobs":             `{"discarded":[{"id":1,"kind":"k"}],"truncated":true}`,
		"GET /api/v1/projects/a/b/most-changed": `{"days":30,"files":[{"path":"a.go"}],"truncated":true}`,
	})
	got, err := s.formerNames(ctx, formerNamesInput{Project: "a/b", Path: "c.go"})
	if err != nil || !strings.Contains(got, "former_names con ref=4") {
		t.Errorf("nombres: %v %q", err, got)
	}
	got, err = s.instanceJobs(ctx, instanceJobsIn{})
	if err != nil || !strings.Contains(got, "Hay más descartados") {
		t.Errorf("trabajos: %v %q", err, got)
	}
	got, err = s.hotFiles(ctx, hotFilesInput{Project: "a/b"})
	if err != nil || !strings.Contains(got, "Con limit ves hasta 100.") {
		t.Errorf("lo que más cambia: %v %q", err, got)
	}
}

func TestHerramientasLeenLaMarcaDeQueHayMas(t *testing.T) {
	ctx, s := partialSession(map[string]string{
		"GET /api/v1/projects/a/b/forks":                   `{"total":1,"data":[{"project":"x/y"}],"truncated":true}`,
		"GET /api/v1/projects/a/b/issues/1/queue/attempts": `{"data":[{"attempt":1,"agent":"robot","outcome":"failed"}],"next_cursor":"c2"}`,
		"GET /api/v1/projects/a/b/rules/simulate":          `{"looked":100,"matched":7,"changes":[{"tx":3,"files":["a.sql"],"total":6}]}`,
		"GET /api/v1/user/summary-requests":                `{"data":[{"project":"a/b","kind":"issue","number":1}],"next_cursor":"c3"}`,
	})
	got, err := s.listForks(ctx, listForksInput{Project: "a/b"})
	if err != nil || !strings.Contains(got, "Hay más: salen los 1 más nuevos") {
		t.Errorf("derivados: %v %q", err, got)
	}
	got, err = s.queueHistory(ctx, queueHistoryInput{Project: "a/b", Number: 1})
	if err != nil || !strings.Contains(got, `repite con cursor="c2"`) {
		t.Errorf("intentos: %v %q", err, got)
	}
	got, err = s.simulateZone(ctx, simulateZoneInput{Project: "a/b", Paths: []string{"**/*.sql"}})
	if err != nil || !strings.Contains(got, "a.sql y 5 más") || !strings.Contains(got, "de 7.") {
		t.Errorf("zona: %v %q", err, got)
	}
	got, err = s.summaryRequests(ctx, summaryRequestsInput{})
	if err != nil || !strings.Contains(got, `cursor="c3"`) {
		t.Errorf("resúmenes: %v %q", err, got)
	}
}
