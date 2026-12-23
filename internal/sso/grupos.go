package sso

import (
	"encoding/json"
	"strings"
)

// Grupos que manda el proveedor. Sirven solo para las reglas de la conexión (rol y equipo dentro de su organización).

const (
	maxGroups    = 500
	maxGroupSize = 256
)

// groupAttrs son los atributos SAML que se prueban si la conexión no nombra otro.
var groupAttrs = []string{"groups", "http://schemas.microsoft.com/ws/2008/06/identity/claims/groups", "memberOf", "urn:oid:1.3.6.1.4.1.5923.1.5.1.1"}

// oidcGroups lee el claim de los grupos (`groups` si no se nombra otro): una lista de textos, o uno solo.
func oidcGroups(claims map[string]json.RawMessage, name string) []string {
	if name == "" {
		name = "groups"
	}
	raw, ok := claims[name]
	if !ok {
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		var one string
		if json.Unmarshal(raw, &one) != nil {
			return nil
		}
		list = []string{one}
	}
	return cleanGroups(list)
}

// samlGroups saca los grupos del índice de atributos de la aserción.
func samlGroups(idx map[string][]string, chosen string) []string {
	cands := groupAttrs
	if chosen != "" {
		cands = []string{chosen}
	}
	for _, n := range cands {
		if v := idx[strings.ToLower(n)]; len(v) > 0 {
			return cleanGroups(v)
		}
	}
	return nil
}

func cleanGroups(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, g := range in {
		g = strings.TrimSpace(g)
		if g == "" || len(g) > maxGroupSize || seen[g] {
			continue
		}
		seen[g] = true
		if out = append(out, g); len(out) == maxGroups {
			break
		}
	}
	return out
}
