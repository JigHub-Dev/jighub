package community_test

import (
	"testing"

	"jighub/internal/community"
)

func foundOf(m map[string]string) []community.FoundFile { return community.FindCommunityFiles(m) }

// El archivo propio manda; si falta y es heredable, vale el del proyecto `perfil`; lo que no se hereda no se hereda.
func TestResolverArchivosHeredados(t *testing.T) {
	own := foundOf(map[string]string{"readme.md": "README.md", "security.md": "SECURITY.md"})
	profile := foundOf(map[string]string{
		"code_of_conduct.md": "CODE_OF_CONDUCT.md", "security.md": "perfil/SECURITY.md", "support.md": "SUPPORT.md",
		"license": "LICENSE", "politica-de-agentes.md": "POLITICA-DE-AGENTES.md", "readme.md": "README.md",
	})
	got := map[string]community.ResolvedFile{}
	for _, f := range community.ResolveFiles(own, profile) {
		got[f.Key] = f
	}
	if f := got["seguridad"]; !f.Present || f.Inherited || f.Path != "SECURITY.md" {
		t.Errorf("el archivo propio manda sobre el de perfil: %+v", f)
	}
	if f := got["conducta"]; !f.Present || !f.Inherited || f.Path != "CODE_OF_CONDUCT.md" {
		t.Errorf("la conducta que falta se hereda: %+v", f)
	}
	if f := got["soporte"]; !f.Present || !f.Inherited {
		t.Errorf("el soporte que falta se hereda: %+v", f)
	}
	for _, key := range []string{"licencia", "agentes"} {
		if f := got[key]; f.Present || f.Inherited {
			t.Errorf("%s no se hereda: %+v", key, f)
		}
	}
	if f := got["guia"]; f.Present || f.Inherited {
		t.Errorf("sin guía en ninguno de los dos no hay nada: %+v", f)
	}
	if f := got["readme"]; f.Inherited || f.Path != "README.md" {
		t.Errorf("el Léame es siempre el propio: %+v", f)
	}
	// Sin perfil (no existe, o quien mira no lo ve) nada se hereda y el orden se conserva.
	none := community.ResolveFiles(own, nil)
	if len(none) != len(community.CommunityFiles) {
		t.Fatalf("una entrada por archivo de comunidad: %d", len(none))
	}
	for i, f := range none {
		if f.Inherited || f.Key != community.CommunityFiles[i].Key {
			t.Errorf("sin perfil no se hereda y se conserva el orden: %+v", f)
		}
	}
	if !community.Inheritable("guia") || community.Inheritable("licencia") || community.Inheritable("agentes") {
		t.Error("se heredan guía, conducta, seguridad y soporte, nada más")
	}
}

func standardByKey(list []community.Standard) map[string]community.Standard {
	out := map[string]community.Standard{}
	for _, s := range list {
		out[s.Key] = s
	}
	return out
}

// Cada ítem de los estándares es un hecho comprobable; lo heredado cuenta y lo dice.
func TestEstandaresDeComunidad(t *testing.T) {
	own := foundOf(map[string]string{"readme.md": "README.md", "license": "LICENSE", "contributing.md": "CONTRIBUTING.md"})
	profile := foundOf(map[string]string{"code_of_conduct.md": "CODE_OF_CONDUCT.md", "security.md": "SECURITY.md"})
	in := community.StandardInput{
		Description: "  ", Files: community.ResolveFiles(own, profile), License: "MIT", ProfileName: "equipo/perfil",
		Root: map[string]string{
			".jighub/issue_template/fallo.yml":  ".jighub/ISSUE_TEMPLATE/fallo.yml",
			".jighub/issue_template/config.yml": ".jighub/ISSUE_TEMPLATE/config.yml",
			".github/pull_request_template.md":  ".github/PULL_REQUEST_TEMPLATE.md",
		},
		Topics: nil, DiscussionsOn: true,
	}
	list := community.StandardsOf(in)
	if len(list) != 11 {
		t.Fatalf("11 ítems, hay %d", len(list))
	}
	got := standardByKey(list)
	done := map[string]bool{"readme": true, "licencia": true, "guia": true, "conducta": true, "seguridad": true,
		"plantillas-issue": true, "plantilla-propuesta": true, "discusiones": true}
	for key, s := range got {
		if s.Done != done[key] {
			t.Errorf("%s: hecho = %v, quiero %v", key, s.Done, done[key])
		}
	}
	if n := community.StandardsDone(list); n != len(done) {
		t.Errorf("hechos = %d, quiero %d", n, len(done))
	}
	if s := got["conducta"]; !s.Inherited || s.Detail != "heredado de equipo/perfil" {
		t.Errorf("la conducta viene de perfil y lo dice: %+v", s)
	}
	if s := got["guia"]; s.Inherited || s.Detail != "CONTRIBUTING.md" {
		t.Errorf("la guía es propia: %+v", s)
	}
	if s := got["licencia"]; s.Detail != "MIT" {
		t.Errorf("la licencia detectada sale en el detalle: %+v", s)
	}
	if s := got["plantilla-propuesta"]; s.Detail != ".github/PULL_REQUEST_TEMPLATE.md" {
		t.Errorf("la plantilla de propuesta es la de GitHub aceptada como alias: %+v", s)
	}
	for _, key := range []string{"descripcion", "temas", "discusiones"} {
		if !got[key].Setting {
			t.Errorf("%s se arregla en Presentación", key)
		}
	}
	if got["descripcion"].Done {
		t.Error("una descripción de solo espacios no cuenta")
	}

	// Solo el config.yml no es una plantilla de issue; la licencia desconocida y sin archivo se dicen bien.
	in.Root = map[string]string{".jighub/issue_template/config.yml": ".jighub/ISSUE_TEMPLATE/config.yml", ".jighub/issue_template/lema/x.md": ".jighub/ISSUE_TEMPLATE/lema/x.md"}
	in.License, in.Description, in.Topics, in.DiscussionsOn = community.LicenseOther, "Algo", []string{"jig"}, false
	got = standardByKey(community.StandardsOf(in))
	if got["plantillas-issue"].Done || got["plantilla-propuesta"].Done {
		t.Errorf("sin plantillas válidas no hay nada hecho: %+v %+v", got["plantillas-issue"], got["plantilla-propuesta"])
	}
	if got["licencia"].Detail != "licencia propia o con cambios" || !got["descripcion"].Done || !got["temas"].Done || got["discusiones"].Done {
		t.Errorf("licencia, descripción, temas y discusiones: %+v", got)
	}
	in.Files = community.ResolveFiles(foundOf(nil), nil)
	for _, s := range community.StandardsOf(in) {
		if s.File != "" && s.Done {
			t.Errorf("sin archivos no hay ítem de archivo hecho: %+v", s)
		}
	}
}
