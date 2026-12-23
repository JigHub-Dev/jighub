package authz

import "testing"

// La lista de lo que un rol propio puede sumar no lleva nada del dueño ni de solo personas, y cada uno suma a alguna base.
func TestRolPropioListaCerrada(t *testing.T) {
	for _, a := range CustomGrantable {
		if !IsCustomGrantable(a) {
			t.Errorf("%s está en la lista pero no pasa las reglas", a)
		}
		if !AddsTo(RoleReader, a) || AddsTo(RoleMaintainer, a) || AddsTo(RoleOwner, a) {
			t.Errorf("%s: suma a lector y a nadie desde mantenedor", a)
		}
		if a == ProjectSettings || a == ProjectSite {
			t.Errorf("%s no va en un rol propio (docs/diseno/roles-propios.md)", a)
		}
	}
	for a, rule := range projectMin {
		if (rule.humanOnly || rule.orgOwner || rule.role == RoleOwner || IsPersonalOnly(a)) && IsCustomGrantable(a) {
			t.Errorf("%s no puede ir en un rol propio", a)
		}
	}
	for a := range orgMin {
		if IsCustomGrantable(a) {
			t.Errorf("%s es de la organización", a)
		}
	}
}
