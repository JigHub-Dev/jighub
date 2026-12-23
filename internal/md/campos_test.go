package md_test

import (
	"testing"

	"jighub/internal/campoerr"
	"jighub/internal/md"
)

// Una referencia automática que no vale dice si es el prefijo o la dirección.
func TestElNoDeUnaReferenciaDiceElCampo(t *testing.T) {
	for campo, par := range map[string][2]string{
		"prefix":       {"1", "https://ejemplo.org/<num>"},
		"url_template": {"JIRA-", "https://ejemplo.org/"},
	} {
		if d, ok := campoerr.De(md.CheckAutolink(par[0], par[1])); !ok || d.Field != campo {
			t.Errorf("%v: %+v %v, quería %s", par, d, ok, campo)
		}
	}
	if err := md.CheckAutolink("JIRA-", "https://ejemplo.org/<num>"); err != nil {
		t.Errorf("una buena no falla: %v", err)
	}
}
