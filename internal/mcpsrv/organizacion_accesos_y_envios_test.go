package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

func TestListMembersAccesosDirectosYNombresSinVincular(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"data":[{"kind":"team","handle":"nucleo","role":"maintainer","name":"agente-x","changes":3,"projects":["a/b"]}]}`, &seen)
	got, err := s.listMembers(ctx, membersInput{Project: "a/b"})
	if err != nil || seen != "GET /api/v1/projects/a/b/access" || !strings.Contains(got, "nucleo equipo") {
		t.Fatalf("%v %q\n%s", err, seen, got)
	}
	got, err = s.listMembers(ctx, membersInput{Org: "a", UnlinkedNames: true})
	if err != nil || seen != "GET /api/v1/orgs/a/unlinked-names" || !strings.Contains(got, "agente-x · cambios: 3") {
		t.Errorf("%v %q\n%s", err, seen, got)
	}
}

func TestAuditLogConStreams(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"data":[{"name":"siem","kind":"https","host":"x.ejemplo.com","state":"ok","pending":4}]}`, &seen)
	got, err := s.auditLog(ctx, auditLogInput{Org: "a", Streams: true})
	if err != nil || seen != "GET /api/v1/orgs/a/audit-streams" || !strings.Contains(got, "pendientes 4") {
		t.Errorf("%v %q\n%s", err, seen, got)
	}
}
