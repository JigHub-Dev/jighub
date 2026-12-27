package terminal

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// completarPropuesta pone al abrirla lo que «gh pr create» pone con --label, --reviewer y --assignee. La API las pone de una
// en una y la propuesta ya existe: si algo falla se dice su número, para no abrirla otra vez.
func (p *peticion) completarPropuesta(base string, creada []byte) error {
	etiquetas, revisores, responsables := porComas(p.valores["etiquetas"]), porComas(p.valores["revisores"]), porComas(p.valores["responsables"])
	if len(etiquetas)+len(revisores)+len(responsables) == 0 {
		return nil
	}
	var x struct {
		Number int `json:"number"`
	}
	if json.Unmarshal(creada, &x) != nil || x.Number < 1 {
		return fallo(salidaServidor, "La propuesta quedó abierta, pero no entendimos su número: mira «propuestas» antes de repetir.")
	}
	ruta := base + "/proposals/" + strconv.Itoa(x.Number)
	paso := func(que, metodo, donde string, cuerpo any) error {
		_, err := p.api(metodo, donde, nil, cuerpo)
		var f *falla
		if errors.As(err, &f) {
			f.msg = fmt.Sprintf(p.tr("La propuesta #%d quedó abierta, pero falló %s: %s"), x.Number, linea(que), f.msg)
			f.json = nil // con --json sale este mensaje y no el del servidor, que no dice que ya existe
		}
		return err
	}
	for _, n := range etiquetas {
		n = strings.TrimSpace(n)
		if err := paso(p.tr("la etiqueta «")+n+"»", http.MethodPut, ruta+"/labels/"+url.PathEscape(n), nil); err != nil {
			return err
		}
	}
	for _, quien := range responsables {
		quien = strings.TrimSpace(quien)
		if err := paso(p.tr("asignar a ")+quien, http.MethodPost, ruta+"/assignees", map[string]any{"user": quien}); err != nil {
			return err
		}
	}
	// Al final: a quien revisa le llega el aviso con la propuesta ya etiquetada.
	for _, quien := range revisores {
		quien = strings.TrimSpace(quien)
		if err := paso(p.tr("pedir revisión a ")+quien, http.MethodPost, ruta+"/reviewers", map[string]any{"user": quien}); err != nil {
			return err
		}
	}
	return nil
}
