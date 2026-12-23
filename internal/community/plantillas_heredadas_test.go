package community

import "testing"

// Un proyecto sin plantillas usa las del proyecto `perfil`; con una propia, no.
func TestPlantillasHeredadas(t *testing.T) {
	root := rootOf(".jighub/PROPUESTA.md", ".jighub/PROPUESTA_TEMPLATE/fallo.md")
	if !HasProposalTemplates(root) || !HasProposalTemplates(rootOf(".github/PULL_REQUEST_TEMPLATE/docs.md")) || HasProposalTemplates(rootOf("README.md")) {
		t.Fatal("qué cuenta como traer plantillas")
	}
	own := ProposalTemplates(root, func(string) (string, bool) { return "texto", true })
	got := InheritedTemplates(own, "acme/perfil")
	if len(got) != 2 || got[0].From != "acme/perfil" || got[0].Name != "La de la organización" || got[1].From != "acme/perfil" || got[1].Name != own[1].Name {
		t.Fatalf("%+v", got)
	}
	if own[0].From != "" || own[0].Name != "La del proyecto" {
		t.Fatalf("no toca las de origen: %+v", own[0])
	}

	standard := func(in StandardInput) Standard {
		for _, s := range StandardsOf(in) {
			if s.Key == "plantilla-propuesta" {
				return s
			}
		}
		t.Fatal("sin el estándar")
		return Standard{}
	}
	s := standard(StandardInput{Root: rootOf("README.md"), ProfileRoot: root, ProfileName: "acme/perfil"})
	if !s.Done || !s.Inherited || s.InheritedPath != ".jighub/PROPUESTA.md" || s.Detail != "heredado de acme/perfil" {
		t.Fatalf("heredado: %+v", s)
	}
	if s := standard(StandardInput{Root: rootOf(".jighub/PROPUESTA.md"), ProfileRoot: root}); !s.Done || s.Inherited {
		t.Fatalf("la propia manda: %+v", s)
	}
}
