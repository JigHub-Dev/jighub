package web

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/tokens"
)

// La pantalla de un runner dice por qué no recibe el trabajo de un proyecto asignado: jig todavía no sabe que es de su mismo
// dueño, o el proyecto cambió de organización. Sin motivo no dice nada.
func TestPorQueUnRunnerNoRecibeTrabajo(t *testing.T) {
	org, other := uuid.New(), uuid.New()
	group := tokens.JigGroup("https://hub.example.com", "org:"+org.String())
	old := tokens.JigGroup("https://hub.example.com", "org:"+other.String())
	for name, c := range map[string]struct {
		ProjectV store.Project `json:"-"`
		want     string
	}{
		"confirmado":        {store.Project{OrgID: org, JigOrg: &group}, ""},
		"sin decir a jig":   {store.Project{OrgID: org}, "falta confirmar"},
		"dicho el de antes": {store.Project{OrgID: org, JigOrg: &old}, "falta confirmar"},
		"de otra":           {store.Project{OrgID: other, JigOrg: &old}, "otra organización"},
	} {
		got := runnerWaits(c.ProjectV, org, group)
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}
