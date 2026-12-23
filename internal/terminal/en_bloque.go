package terminal

// Operaciones sobre varios a la vez: la respuesta es 200 aunque alguno no salga. jh la enseña igual y no sale con 0.

import (
	"encoding/json"
	"fmt"
	"net/url"
)

// enBloque es hecho para una operación sobre varios. Con --json la respuesta sale entera y el código sigue diciendo si
// quedó algo sin hacer.
func enBloque[T any](p *peticion, metodo, ruta string, q url.Values, cuerpo any, pintar func(T)) error {
	datos, err := p.api(metodo, ruta, q, cuerpo)
	if err != nil {
		return err
	}
	if err := pintarRespuesta(p, datos, pintar); err != nil {
		return err
	}
	if n := sinHacer(datos); n > 0 {
		return fallo(salidaOtro, fmt.Sprintf("Quedaron sin hacer: %d. La respuesta dice cuáles y por qué.", n))
	}
	return nil
}

// sinHacer cuenta lo que la respuesta da por no hecho: «failed» (lista o número) y, si se aplicó, cada resultado con
// error, con fallos o con done=false. Un ensayo («applied»: false o «dry_run»: true) no cuenta.
func sinHacer(datos []byte) int {
	var x struct {
		Failed  json.RawMessage `json:"failed"`
		Applied bool            `json:"applied"`
		DryRun  bool            `json:"dry_run"`
		Results []struct {
			Error  string   `json:"error"`
			Failed []string `json:"failed"`
			Done   *bool    `json:"done"`
		} `json:"results"`
	}
	if json.Unmarshal(datos, &x) != nil || x.DryRun {
		return 0
	}
	n := 0
	var lista []json.RawMessage
	if json.Unmarshal(x.Failed, &lista) == nil {
		n = len(lista)
	} else if json.Unmarshal(x.Failed, &n) != nil {
		n = 0
	}
	if x.Applied {
		for _, r := range x.Results {
			if r.Error != "" || len(r.Failed) > 0 || r.Done != nil && !*r.Done {
				n++
			}
		}
	}
	return n
}
