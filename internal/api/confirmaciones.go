package api

// Los «no» por falta de confirmación dicen qué mandar: el mensaje nombra el campo y el valor, y `error.details.set` lo repite
// para un programa (`jh` pone la marca y /mcp el argumento). Nadie confirma solo: repite quien pidió, si es lo que quiere.

import "encoding/json"

// withSet es details (o nada) con `set`: el campo que hay que mandar y con qué valor.
func withSet(details any, field string, value any) map[string]any {
	out := map[string]any{}
	if details != nil {
		if b, err := json.Marshal(details); err == nil {
			_ = json.Unmarshal(b, &out)
		}
	}
	out["set"] = map[string]any{field: value}
	return out
}
