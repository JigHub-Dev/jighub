package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func pngBase64(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 640, 360))); err != nil {
		t.Fatal(err)
	}
	return `{"content_base64":"` + base64.StdEncoding.EncodeToString(b.Bytes()) + `"}`
}

// rol pone a una cuenta en el proyecto privado de la prueba.
func (f *fixture) rol(t *testing.T, u store.User, role string) {
	t.Helper()
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &u.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
}

func TestImagenDeProyectoPideLaMarcaYQueElResponsablePueda(t *testing.T) {
	f := setup(t)
	f.rol(t, f.bot, "contributor")
	const route = "/api/v1/projects/acme/cerrado/image"
	body := pngBase64(t)

	// Sin la marca no, ni la persona ni su agente.
	for name, tok := range map[string]string{
		"persona": f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings),
		"agente":  f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings),
	} {
		if code, _, _ := f.send("PUT", route, tok, body); code != 403 {
			t.Errorf("%s sin project.image: %d", name, code)
		}
	}
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectImage)
	if code, obj, _ := f.send("PUT", route, bot, body); code != 200 || obj["version"] == nil {
		t.Fatalf("agente con la marca: %d %v", code, obj)
	}
	if _, err := f.q.GetProjectCover(context.Background(), f.priv.ID); err != nil {
		t.Fatal(err)
	}
	// Quien responde por él ya no puede: el mismo token deja de servir.
	f.rol(t, f.ana, "contributor")
	if code, _, _ := f.send("PUT", route, bot, body); code != 403 {
		t.Errorf("responsable sin derecho: %d", code)
	}
	if code, _, _ := f.send("DELETE", route, bot, ""); code != 403 {
		t.Errorf("quitar sin derecho del responsable: %d", code)
	}
	f.rol(t, f.ana, "maintainer")
	if code, _, _ := f.send("DELETE", route, bot, ""); code != 204 {
		t.Errorf("quitar: %d", code)
	}
}
