package accounts

import (
	"slices"
	"testing"
	"time"

	"jighub/internal/authz"
)

// Las reglas de qué queda al dar, aceptar y fechar, sin base de por medio.
func TestLoQueQuedaConFechas(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	d1, d2 := now.AddDate(0, 1, 0), now.AddDate(0, 2, 0)
	var never time.Time
	r := func(role authz.Role, until time.Time) grant { return grant{role: role, until: until} }
	reader, contrib, maint := authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer
	for _, c := range []struct {
		name string
		had  []grant
		rule func(time.Time, []grant) []grant
		want []grant
	}{
		{"mayor con fecha sobre uno sin fecha", []grant{r(reader, never)}, granted(contrib, &d1), []grant{r(contrib, d1), r(reader, never)}},
		{"dos temporales encima de uno fijo", []grant{r(contrib, d2), r(reader, never)}, granted(maint, &d1), []grant{r(maint, d1), r(contrib, d2), r(reader, never)}},
		{"uno temporal que dura menos no sobra", []grant{r(contrib, d1)}, granted(maint, &d2), []grant{r(maint, d2)}},
		{"mismo rol con fecha: se fecha", []grant{r(contrib, never)}, granted(contrib, &d1), []grant{r(contrib, d1)}},
		{"sin fecha sobre uno fijo: cambia el rol", []grant{r(maint, never)}, granted(reader, nil), []grant{r(reader, never)}},
		{"sin fecha, mayor: conserva la fecha y lo de debajo", []grant{r(contrib, d1), r(reader, never)}, granted(maint, nil), []grant{r(maint, d1), r(reader, never)}},
		{"sin fecha, el que ya tenía fijo: queda fijo", []grant{r(maint, d1), r(contrib, never)}, granted(contrib, nil), []grant{r(contrib, never)}},
		{"aceptar uno menor sin fecha no baja", []grant{r(maint, d1)}, accepted(r(reader, never)), []grant{r(maint, d1), r(reader, never)}},
		{"aceptar uno temporal no quita el fijo igual o mayor", []grant{r(contrib, never)}, accepted(r(contrib, d1)), []grant{r(contrib, never)}},
		{"aceptar algo ya vencido no deja nada", nil, accepted(r(reader, now.Add(-time.Second))), nil},
		{"quitar la fecha deja el rol fijo y sin a qué volver", []grant{r(contrib, d1), r(reader, d2)}, redated(nil), []grant{r(contrib, never)}},
		{"cambiar la fecha", []grant{r(contrib, d1), r(reader, never)}, redated(&d2), []grant{r(contrib, d2), r(reader, never)}},
	} {
		if got := c.rule(now, slices.Clone(c.had)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %+v, quería %+v", c.name, got, c.want)
		}
	}
}
