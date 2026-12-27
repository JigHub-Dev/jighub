package accounts

import (
	"strings"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/textos"
)

// MemberFilter acota la lista de miembros de una organización: texto en el nombre de usuario o en el nombre, rol y tipo de
// cuenta (person o agent). Lo vacío no filtra. Lo usan la web, la API, jh y /mcp.
type MemberFilter struct{ Text, Role, Kind string }

// Active dice si filtra algo.
func (f MemberFilter) Active() bool { return f != MemberFilter{} }

// Valid rechaza un rol o un tipo que no existen: callar y devolver una lista vacía haría creer que no hay nadie.
func (f MemberFilter) Valid() error {
	if f.Role != "" && !authz.Role(f.Role).Valid() {
		return atField(errFijo(KindInvalid, textos.OrgDFilterRole), badAnyRole)
	}
	if f.Kind != "" && f.Kind != "person" && f.Kind != "agent" {
		return atField(errFijo(KindInvalid, textos.OrgDFilterKind), campoerr.Dato{Field: "kind", Allowed: []string{"person", "agent"}})
	}
	return nil
}

// Matches dice si un miembro pasa el filtro.
func (f MemberFilter) Matches(handle, name, kind, role string) bool {
	if f.Role != "" && role != f.Role || f.Kind != "" && kind != f.Kind {
		return false
	}
	q := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(f.Text), "@"))
	return q == "" || strings.Contains(strings.ToLower(handle), q) || strings.Contains(strings.ToLower(name), q)
}
