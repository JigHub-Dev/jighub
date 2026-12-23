package terminal

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// generarNotas es «version crear --generar-notas» (el --generate-notes de gh): pide el borrador de lo que entró desde --desde,
// o desde la anterior, lo pone detrás de las notas dadas y fija la versión en el @N del que salió, para que digan lo mismo
// aunque entre algo entremedias. ruta es la de las versiones del proyecto.
func (p *peticion) generarNotas(ruta string, in map[string]any) error {
	pide := map[string]any{"previous_tag": p.valores["desde"]}
	for _, k := range []string{"trunk", "tx"} {
		if v, ok := in[k]; ok {
			pide[k] = v
		}
	}
	datos, err := p.api(http.MethodPost, ruta+"/generate-notes", nil, pide)
	if err != nil {
		return err
	}
	var v struct {
		Notes     string `json:"notes"`
		Tx        uint64 `json:"tx"`
		Truncated bool   `json:"truncated"`
	}
	if json.Unmarshal(datos, &v) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	if dadas, _ := in["notes"].(string); dadas != "" && v.Notes != "" {
		in["notes"] = dadas + "\n\n" + v.Notes
	} else if v.Notes != "" {
		in["notes"] = v.Notes
	}
	if v.Tx != 0 {
		in["tx"] = v.Tx
	}
	if v.Truncated {
		fmt.Fprintln(p.err, "No cupo todo: las notas están cortadas.")
	}
	return nil
}
