package webhooks

import "testing"

func TestCheckReportedEnChat(t *testing.T) {
	if !KnownType(CheckReported) || TypeLabel(CheckReported) == CheckReported {
		t.Fatal("check.reported es un tipo conocido con etiqueta")
	}
	proj := &ProjectRef{Name: "Web"}
	cases := []struct{ state, sev, title string }{
		{"success", "ok", "ci/build: pasó en @7"},
		{"failure", "warn", "ci/build: falló en @7"},
		{"error", "warn", "ci/build: con error en @7"},
		{"pending", "info", "ci/build: pendiente en @7"},
	}
	for _, c := range cases {
		s := Summarize(Envelope{Type: CheckReported, Project: proj, Data: map[string]any{
			"tx": uint64(7), "name": "ci/build", "state": c.state, "summary": "412 pruebas", "url": "https://ci.example.com/1",
		}})
		if s.Severity != c.sev || s.Title != c.title || s.Detail != "412 pruebas" || s.URL != "https://ci.example.com/1" {
			t.Errorf("%s: %+v", c.state, s)
		}
	}
}

// Dos organizaciones pueden tener un proyecto con el mismo nombre visible: el aviso al chat dice organización/proyecto.
func TestResumenNombraOrganizacionYProyecto(t *testing.T) {
	s := Summarize(Envelope{Type: VerifyRed, Org: "acme", Project: &ProjectRef{Slug: "app", Name: "App"}, Data: map[string]any{"tip": uint64(4)}})
	if s.Title != "acme/app quedó en rojo en @4" {
		t.Fatalf("título: %q", s.Title)
	}
}
