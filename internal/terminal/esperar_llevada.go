package terminal

// «jh esperar llevada»: aguarda a que lo que se pidió llevar de una propuesta a troncos de versión entre o falle. Cuándo, lo
// dice internal/espera, como en wait_for. Con --json va además «wait», como en «esperar propuesta».

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"jighub/internal/espera"
)

func (p *peticion) esperarLlevada() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	tronco := p.valores["tronco"]
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, ruta+"/backports", nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x espera.Llevada
		if json.Unmarshal(datos, &x) != nil || x.Proposal == 0 {
			return vistazo{}, noSeEntiende()
		}
		var pr espera.PropuestaAbierta
		if x.MergedTx == 0 { // cerrada sin unir o atascada, lo pedido se quedaría esperando
			crudo, err := p.api(http.MethodGet, ruta, nil, nil)
			if err != nil {
				return vistazo{}, err
			}
			if json.Unmarshal(crudo, &pr) != nil || pr.Number == 0 {
				return vistazo{}, noSeEntiende()
			}
		}
		r, motivo := espera.Llevado(x, tronco, pr.State == "closed")
		if r.Falta != "" && x.MergedTx == 0 {
			var lista struct {
				Items []espera.Punto `json:"items"`
			}
			var revisiones struct {
				Verdicts []espera.Opinion `json:"verdicts"`
			}
			for sub, en := range map[string]any{"/missing": &lista, "/verdicts": &revisiones} {
				crudo, err := p.api(http.MethodGet, ruta+sub, nil, nil)
				if err != nil {
					return vistazo{}, err
				}
				if json.Unmarshal(crudo, en) != nil {
					return vistazo{}, noSeEntiende()
				}
			}
			if atasco := espera.Atasco(pr, lista.Items, revisiones.Verdicts); atasco.Imposible != "" {
				r, motivo = atasco, atasco.Motivo
			}
		}
		v := p.vistazoDe(r, datos, nil)
		if r.Falta != "" && (x.MergedTx == 0 || r.Ajeno != "") {
			v.paso = time.Minute
		}
		outcome, dicho := "pending", v.falta
		switch {
		case r.Hecho != "":
			outcome, dicho = "done", r.Hecho
		case r.Imposible != "":
			outcome, dicho = "failed", strings.TrimSpace(r.Imposible+" "+linea(r.Ajeno))
		}
		v.datos = conEspera(datos, outcome, motivo, dicho)
		return v, nil
	})
}
