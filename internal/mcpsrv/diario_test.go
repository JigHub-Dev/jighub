package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

// Lo que piden las herramientas de diario.go, para la tabla de permisos_test.go.
func init() {
	read := herramientas["list_collections"]
	read.args = []map[string]any{{}, {"project": "a/b"}}
	herramientas["list_queue"] = read
	read.args = []map[string]any{{}}
	herramientas["my_limits"] = read
	read.args = []map[string]any{{}, {"projects": true, "level": "todo"}}
	herramientas["list_subscriptions"] = read

	d := herramientas["react_release"]
	d.args = []map[string]any{{"project": "a/b", "change": 3, "body": "x"}}
	d.escribe = []string{"PUT /api/v1/projects/a/b/changes/3/description"}
	herramientas["describe_change"] = d
	l := herramientas["react_release"]
	l.args = []map[string]any{{"project": "a/b", "change": 3, "add": []string{"bug"}, "remove": []string{"idea"}}}
	l.escribe = []string{"DELETE /api/v1/projects/a/b/changes/3/labels/idea", "PUT /api/v1/projects/a/b/changes/3/labels/bug"}
	herramientas["set_change_labels"] = l
}

func TestListarLaColaDiceQuienLaTiene(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"data":[{"number":4,"title":"Arreglar","priority":"alta","agent":"bot","expires_at":"2026-12-23T10:00:00Z"},{"number":5,"title":"Otro","priority":"baja","waiting":"sin intentos"}]}`, &seen)
	got, err := s.listQueue(ctx, listQueueInput{Project: "a/b"})
	if err != nil || !strings.Contains(got, "lo tiene bot") || !strings.Contains(got, "no se reparte: sin intentos") {
		t.Fatalf("%v %q", err, got)
	}
	if want := "GET /api/v1/projects/a/b/queue?limit=50"; seen != want {
		t.Errorf("pidió %q", seen)
	}
}

// Los topes dicen también el horario del propio agente.
func TestMisTopesDicenElHorario(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/user/limits":      `{"per_hour":4,"max_files":0,"last_hour":1,"stopped":false}`,
		"GET /api/v1/user":             `{"handle":"bot","kind":"agent"}`,
		"GET /api/v1/agents/bot/hours": `{"agent":"bot","timezone":"America/Bogota","days":["monday"],"from":"08:00","to":"18:00","can_work_now":false,"until":"2026-12-28T13:00:00Z"}`,
	}, &seen)
	got, err := s.myLimits(ctx, myLimitsInput{})
	if err != nil || !strings.Contains(got, "de 08:00 a 18:00") || !strings.Contains(got, "fuera del horario; vuelves a poder el 2026-12-28T13:00:00Z") {
		t.Fatalf("%v %q", err, got)
	}
}
