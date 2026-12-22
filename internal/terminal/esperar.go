package terminal

// Aguardar a que acaben las comprobaciones de una propuesta (el `gh pr checks --watch`): para saber desde un guion, o desde un
// agente, si ya se puede unir. Solo lee.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	pasoEspera      = 20 * time.Second // unas 3 peticiones por minuto
	plazoEspera     = 30               // minutos, sin --plazo
	fallosSeguidos  = 3                // del servidor o de la red, antes de rendirse
	maxPlazoMinutos = 24 * 60
)

func (p *peticion) propuestaEsperar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	minutos := uint64(plazoEspera)
	if v, hay := p.valores["plazo"]; hay {
		if minutos, err = numero(v, "--plazo"); err != nil || minutos > maxPlazoMinutos {
			return uso(fmt.Sprintf("--plazo son minutos, de 1 a %d.", maxPlazoMinutos))
		}
	}
	hasta := p.e.Ahora().Add(time.Duration(minutos) * time.Minute)
	version, fallos, dicho := 0, 0, ""
	for {
		datos, err := p.api(http.MethodGet, ruta, nil, nil)
		if err != nil {
			var f *falla
			if fallos++; !errors.As(err, &f) || f.salida != salidaServidor || fallos >= fallosSeguidos {
				return err
			}
		} else {
			fallos = 0
			var x propuesta
			if json.Unmarshal(datos, &x) != nil || x.Number == 0 {
				return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
			}
			// Quien espera va a unir la versión que miró: una nueva no se da por comprobada en su nombre.
			if version != 0 && x.Version != version {
				return fallo(salidaChoque, fmt.Sprintf("Subieron la versión %d mientras esperabas: vuelve a mirar la propuesta y repite.", x.Version))
			}
			version = x.Version
			var fallan, faltan []string
			for _, k := range x.Checks {
				switch k.State {
				case "fail":
					fallan = append(fallan, linea(k.Name))
				case "pending":
					faltan = append(faltan, linea(k.Name))
				}
			}
			fin := func(err error) error {
				if p.json() {
					if e := escribeJSON(p.e.Salida, p.ocultos, datos); e != nil {
						return fallo(salidaServidor, e.Error())
					}
					return err
				}
				p.di("Propuesta #%d, versión %d.", x.Number, x.Version)
				for _, k := range x.Checks {
					p.di("%s", partes(linea(k.State), linea(k.Name), linea(k.Detail)))
				}
				return err
			}
			switch {
			case x.State == "merged":
				return fin(nil)
			case x.State == "closed":
				return fin(fallo(salidaChoque, "La propuesta se cerró sin unir."))
			case len(fallan) > 0:
				return fin(fallo(salidaRechazo, "Fallan comprobaciones: "+strings.Join(fallan, ", ")+"."))
			// Sin ninguna comprobación no hay nada en verde: el servidor no las pudo leer.
			case len(x.Checks) > 0 && len(faltan) == 0:
				return fin(nil)
			}
			if ahora := strings.Join(slices.Compact(faltan), ", "); ahora != dicho {
				dicho = ahora
				fmt.Fprintf(p.err, "Esperando: %s.\n", ahora)
			}
		}
		if !p.e.Ahora().Before(hasta) {
			que := dicho
			if que == "" {
				que = "las comprobaciones"
			}
			return fallo(salidaOtro, fmt.Sprintf("Pasaron %d minutos y sigue pendiente: %s.", minutos, que))
		}
		if err := p.e.Dormir(p.ctx, pasoEspera); err != nil {
			return err
		}
	}
}
