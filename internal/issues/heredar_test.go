package issues

import "testing"

// Un proyecto sin carpeta de plantillas usa la del proyecto `perfil`, con su config.yml; con un archivo propio, no.
func TestCatalogoHeredado(t *testing.T) {
	profile := Catalog{Own: true, BlankEnabled: false, Templates: []Template{{Slug: "org"}}, Links: []ContactLink{{Name: "Foro"}}, Warnings: []Warning{{Source: "x"}}}
	got := Inherited(DefaultCatalog(), profile, "acme/perfil")
	if got.From != "acme/perfil" || got.BlankEnabled || len(got.Templates) != 1 || got.Templates[0].Slug != "org" || len(got.Links) != 1 || got.Warnings != nil || got.Own {
		t.Fatalf("heredado: %+v", got)
	}
	if len(profile.Warnings) != 1 || profile.From != "" {
		t.Fatalf("no toca el de origen: %+v", profile)
	}
	own := Catalog{Own: true, BlankEnabled: true, Templates: []Template{{Slug: "mia"}}}
	if got := Inherited(own, profile, "acme/perfil"); got.From != "" || got.Templates[0].Slug != "mia" {
		t.Fatalf("el propio manda: %+v", got)
	}
	if got := Inherited(DefaultCatalog(), DefaultCatalog(), "acme/perfil"); got.From != "" {
		t.Fatalf("sin nada que heredar: %+v", got)
	}
}
