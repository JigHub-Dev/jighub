package community

import "testing"

func TestSaludDeLaOrganizacion(t *testing.T) {
	ok := NewProjectHealth("acme/bien", []Standard{{Key: "conducta", Done: true}, {Key: "readme", Done: true}})
	bad := NewProjectHealth("acme/mal", []Standard{{Key: "conducta", Label: "Código de conducta"}, {Key: "readme", Label: "Léame"}})
	half := NewProjectHealth("acme/medio", []Standard{{Key: "conducta", Label: "Código de conducta"}, {Key: "readme", Done: true}})
	got := SumOrgHealth([]ProjectHealth{ok, half, bad}, true)
	if !got.More || len(got.Projects) != 3 || got.Projects[0].Project != "acme/mal" || got.Projects[2].Project != "acme/bien" || got.Projects[2].Met != 2 {
		t.Fatalf("orden: %+v", got.Projects)
	}
	if len(got.Missing) != 2 || got.Missing[0].Key != "conducta" || got.Missing[0].Projects != 2 || !got.Missing[0].Shared || got.Missing[1].Shared {
		t.Fatalf("lo que falta: %+v", got.Missing)
	}
}
