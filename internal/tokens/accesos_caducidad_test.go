package tokens_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/authz"
)

// jigd no pregunta por cada uso: el token no puede vivir más que el acceso que caduca antes.
func TestElTokenNoViveMasQueElAcceso(t *testing.T) {
	x := newXEnv(t)
	until := time.Now().Add(90 * time.Second)
	if _, err := x.pool.Exec(context.Background(), "UPDATE project_roles SET expires_at = $1 WHERE project_id = $2 AND user_id = $3", until, x.priv.ID, x.person.ID); err != nil {
		t.Fatal(err)
	}
	resp, oe := x.exchange(x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead}), nil)
	if oe != nil {
		t.Fatal(oe)
	}
	c := x.verify(t, resp.AccessToken)
	if c.Exp > until.Unix() || resp.ExpiresIn > 90 || resp.ExpiresIn != int(c.Exp-c.Iat) {
		t.Fatalf("vive más que el acceso: exp %d, fecha %d, respuesta %+v", c.Exp, until.Unix(), resp)
	}
}
