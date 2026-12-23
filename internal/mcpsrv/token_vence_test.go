package mcpsrv

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMiTrabajoAvisaDeQueElTokenVence(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/user": `{"handle":"bot","kind":"agent","responsible":{"handle":"ana"}}`,
	}, &seen)
	s.c.pr.Actor.Kind = "agent"
	s.c.pr.Token.ExpiresAt.Valid = true
	work := func() string {
		out, err := s.myWork(ctx, myWorkInput{})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	s.c.pr.Token.ExpiresAt.Time = time.Now().Add(3*24*time.Hour + time.Hour)
	if out := work(); !strings.Contains(out, "tu token vence en 3 días") || !strings.Contains(out, "tu responsable (@ana)") {
		t.Errorf("falta el aviso:\n%s", out)
	}
	s.c.pr.Token.ExpiresAt.Time = time.Now().Add(20 * 24 * time.Hour)
	if out := work(); strings.Contains(out, "tu token vence") {
		t.Errorf("avisa con 20 días:\n%s", out)
	}
	// El de una aplicación se renueva solo.
	s.c.pr.Token.ExpiresAt.Time, s.c.pr.App = time.Now().Add(time.Hour), uuid.New()
	if out := work(); strings.Contains(out, "tu token vence") {
		t.Errorf("avisa de un token de aplicación:\n%s", out)
	}
}
