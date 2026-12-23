package mcpsrv

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// setHint convierte el `error.details.set` de un «no» por falta de confirmación en el argumento que hay que mandar; «» si
// la respuesta no lo trae. El valor se escribe como vino.
func setHint(details json.RawMessage) string {
	var d struct {
		Set map[string]json.RawMessage `json:"set"`
	}
	if len(details) == 0 || json.Unmarshal(details, &d) != nil || len(d.Set) == 0 {
		return ""
	}
	var args []string
	for _, k := range slices.Sorted(maps.Keys(d.Set)) {
		args = append(args, "«"+k+"»="+string(d.Set[k]))
	}
	return " En MCP: repite con el argumento " + oneLine(strings.Join(args, ", "), 200) + ", solo si quien te lo pide lo aceptó."
}
