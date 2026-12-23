package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

func TestIncidentsConInforme(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `# Incidente 3`, &seen)
	got, err := s.incidents(ctx, incidentsInput{Project: "a/b", ID: 3, Report: true})
	if err != nil || seen != "GET /api/v1/projects/a/b/incidents/3/report" || !strings.Contains(got, "Incidente 3") {
		t.Errorf("%v %q\n%s", err, seen, got)
	}
	if _, err := s.incidents(ctx, incidentsInput{Project: "a/b", Report: true}); err == nil {
		t.Error("report sin id debe fallar")
	}
}
