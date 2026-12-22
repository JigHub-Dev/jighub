package fragmentos

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestClean(t *testing.T) {
	in, err := Clean(Input{Files: []File{{Content: "a"}}})
	if err != nil || in.Visibility != Secret || in.Files[0].Name != "fragmento1.txt" {
		t.Fatalf("por defecto: %+v %v", in, err)
	}
	for name, files := range map[string][]File{
		"sin archivos": nil,
		"ruta":         {{Name: "../a", Content: "x"}},
		"barra":        {{Name: `a\b`, Content: "x"}},
		"invisible":    {{Name: "a\u202etxt.exe", Content: "x"}},
		"repetido":     {{Name: "A", Content: "x"}, {Name: "a", Content: "y"}},
		"vacío":        {{Name: "a"}},
		"binario":      {{Name: "a", Content: "\x00"}},
		"grande":       {{Name: "a", Content: strings.Repeat("x", MaxFileBytes+1)}},
		"total":        {{Name: "a", Content: strings.Repeat("x", MaxFileBytes)}, {Name: "b", Content: strings.Repeat("x", MaxFileBytes)}, {Name: "c", Content: "x"}},
		"muchos":       make([]File, MaxFiles+1),
	} {
		if _, err := Clean(Input{Files: files}); err == nil {
			t.Errorf("%s: debería rechazarse", name)
		}
	}
}

func TestPermisos(t *testing.T) {
	ana, beto, bot := uuid.New(), uuid.New(), uuid.New()
	owner := Who{Person: ana, Account: ana}
	agent := Who{Person: ana, Account: bot, Agent: true}
	stranger := Who{Person: beto, Account: beto}
	for _, c := range []struct {
		name       string
		f          Fragment
		w          Who
		see, write bool
	}{
		{"secreto sin sesión", Fragment{Owner: ana, Visibility: Secret}, Who{}, true, false},
		{"privado sin sesión", Fragment{Owner: ana, Visibility: Private}, Who{}, false, false},
		{"privado ajeno", Fragment{Owner: ana, Visibility: Private}, stranger, false, false},
		{"privado y administración sin denuncia", Fragment{Owner: ana, Visibility: Private}, Who{Person: beto, Account: beto, Admin: true}, false, false},
		{"privado y administración con denuncia", Fragment{Owner: ana, Visibility: Private, Reported: true}, Who{Person: beto, Account: beto, Admin: true}, true, false},
		{"privado propio", Fragment{Owner: ana, Visibility: Private}, owner, true, true},
		{"agente y lo de su responsable", Fragment{Owner: ana, Visibility: Private, CreatedBy: &ana}, agent, false, false},
		{"agente y lo suyo", Fragment{Owner: ana, Visibility: Private, CreatedBy: &bot}, agent, true, true},
		{"agente y lo suyo ya público", Fragment{Owner: ana, Visibility: Public, CreatedBy: &bot}, agent, true, false},
		{"oculto ajeno", Fragment{Owner: ana, Visibility: Public, Hidden: true}, stranger, false, false},
		{"oculto propio", Fragment{Owner: ana, Visibility: Public, Hidden: true}, owner, true, true},
		{"cuenta suspendida", Fragment{Owner: ana, Visibility: Public, OwnerOff: true}, Who{}, false, false},
		{"borrado", Fragment{Owner: ana, Visibility: Public, Deleted: true}, owner, false, false},
	} {
		if got := Visible(c.f, c.w); got != c.see {
			t.Errorf("%s: se ve = %v", c.name, got)
		}
		if got := Visible(c.f, c.w) && CanEdit(c.f, c.w); got != c.write {
			t.Errorf("%s: se cambia = %v", c.name, got)
		}
	}
}
