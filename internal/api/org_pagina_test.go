package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/community"
)

// La página de la organización por la API: lo mismo que la web, sin quien ocultó su perfil.
func TestAPIPaginaDeOrganizacion(t *testing.T) {
	f := setup(t)
	svc := f.withCommunity()
	ctx := context.Background()
	about, err := community.CleanOrgAbout("Hacemos  jig.", "https://example.org", []string{"Guía"}, []string{"https://example.org/guia"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetOrgAbout(ctx, f.org.ID, about); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET profile_hidden = true WHERE id = $1`, f.beto.ID); err != nil {
		t.Fatal(err)
	}

	code, obj, _, _ := f.get("/api/v1/orgs/acme/profile", "")
	if code != 200 || obj["description"] != "Hacemos jig." || obj["website"] != "https://example.org" {
		t.Fatalf("qué hace: %d %v", code, obj)
	}
	raw, _ := json.Marshal(obj)
	for _, want := range []string{`"label":"Guía"`, `"handle":"ana"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("falta %s en %s", want, raw)
		}
	}
	for _, hidden := range []string{`"handle":"beto"`, `"handle":"claude-ana"`} {
		if strings.Contains(string(raw), hidden) {
			t.Errorf("%s no se muestra: %s", hidden, raw)
		}
	}
}

// La lista de proyectos de una organización se busca con `q`, y sin coincidencias sale vacía.
func TestAPIBuscaProyectosDeOrganizacion(t *testing.T) {
	f := setup(t)
	code, obj, _, _ := f.get("/api/v1/orgs/acme/projects?q=no-hay-nada-asi", "")
	if code != 200 && code != 404 {
		t.Fatalf("búsqueda: %d %v", code, obj)
	}
	raw, _ := json.Marshal(obj)
	if strings.Contains(string(raw), `"slug"`) {
		t.Errorf("sin coincidencias no sale ningún proyecto: %s", raw)
	}
}

// Sin ser miembro, la API no enseña el texto para miembros.
func TestAPITextoParaMiembros(t *testing.T) {
	f := setup(t)
	svc := f.withCommunity()
	if err := svc.SetMemberReadme(context.Background(), f.org.ID, "solo de dentro"); err != nil {
		t.Fatal(err)
	}
	code, obj, _, _ := f.get("/api/v1/orgs/acme/profile", "")
	raw, _ := json.Marshal(obj)
	if code != 200 || strings.Contains(string(raw), "solo de dentro") {
		t.Fatalf("anónimo: %d %s", code, raw)
	}
}

// Sin token no se cambia quién sale.
func TestAPISalirEnOrganizacionPideToken(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	code, obj, _, _ := f.get("/api/v1/orgs/acme/membership", "")
	if code != 401 {
		t.Fatalf("anónimo: %d %v", code, obj)
	}
}
