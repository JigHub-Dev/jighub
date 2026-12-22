package issues_test

import (
	"strings"
	"testing"

	"jighub/internal/issues"
)

// Nombres de tipo que vienen de fuera: se limpian, se acotan y solo corresponden a tipos que ya hay.
func TestNombresDeTipoDeFuera(t *testing.T) {
	factory := []issues.Type{{Name: "Error"}, {Name: "Función"}, {Name: "Tarea"}}
	for said, want := range map[string]string{
		"bug": "Error", "Feature": "Función", "New Feature": "Función", "TASK": "Tarea", " error ": "Error",
		"Ta\u200brea": "Tarea", "Story": "", "": "",
	} {
		got, ok := issues.MatchType(factory, said)
		if got.Name != want || ok != (want != "") {
			t.Errorf("%q = %q %v, quería %q", said, got.Name, ok, want)
		}
	}
	// Uno con el nombre tal cual gana al equivalente.
	if got, _ := issues.MatchType(append(factory, issues.Type{Name: "Bug"}), "bug"); got.Name != "Bug" {
		t.Errorf("bug = %q", got.Name)
	}
	long := issues.CleanTypeName("a\nb\u202e" + strings.Repeat("x", 500))
	if !strings.HasPrefix(long, "a bxx") || len([]rune(long)) != issues.MaxTypeName+1 || issues.CleanTypeName(long) != long {
		t.Errorf("recorte = %q", long)
	}
}
