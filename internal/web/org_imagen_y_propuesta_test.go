package web_test

import (
	"context"
	"testing"
)

func TestImagenDeOrganizacionEnListas(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO org_images (org_id, hash, content_type, large, small)
		SELECT id, 'huella', 'image/png', 'g', 'p' FROM organizations WHERE slug = 'equipo' `); err != nil {
		t.Fatal(err)
	}
	// En el perfil solo salen las que la persona activó.
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE org_members SET on_profile = true
		WHERE org_id = (SELECT id FROM organizations WHERE slug = 'equipo') AND user_id = (SELECT id FROM users WHERE handle = 'ana')`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/orgs"), 200, "/orgs/equipo/imagen?v=huella")
	expect(t, e.get(t, "/u/ana"), 200, "/orgs/equipo/imagen?v=huella")
}
