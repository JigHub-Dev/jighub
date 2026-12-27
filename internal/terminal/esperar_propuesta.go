package terminal

// «jh esperar propuesta»: aguarda a que la propuesta se pueda unir o entre, o a que pase algo que pide volver a mirarla: la
// cierran, suben otra versión, piden cambios, algo la bloquea, ya no puede avanzar sola o llega un comentario o una revisión.
// Qué falta lo dice la misma lista que «propuesta falta» (GET …/proposals/{n}/missing) y cuándo deja de servir esperar,
// internal/espera: aquí no hay reglas propias. Con --json va además «wait»: en qué quedó y por qué.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/espera"
	"jighub/internal/terminalid"
)

// pasoPropuesta: cada vistazo son tres peticiones.
const pasoPropuesta = 30 * time.Second

type opinionEsperada struct {
	ID       string `json:"id"`
	Reviewer struct {
		Handle string `json:"handle"`
	} `json:"reviewer"`
	Version int    `json:"version"`
	Verdict string `json:"verdict"`
	Counts  bool   `json:"counts"`
}

// conEspera añade «wait» a lo que contestó el servidor: outcome es done, failed o pending, y reason, uno de internal/espera.
func conEspera(datos []byte, outcome, reason, message string) []byte {
	var x map[string]json.RawMessage
	if json.Unmarshal(datos, &x) != nil || x == nil {
		return datos
	}
	wait, err := json.Marshal(map[string]string{"outcome": outcome, "reason": reason, "message": message})
	if err != nil {
		return datos
	}
	x["wait"] = wait
	junto, err := json.Marshal(x)
	if err != nil {
		return datos
	}
	return junto
}

var loQueOpina = map[string]string{"approve": "da el visto bueno", "request_changes": "pide cambios", "comment": "deja una revisión"}

func (p *peticion) esperarPropuesta() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	soloNuevo, soloDeps, soloPruebas := p.marcas["comentario"], p.marcas["dependencias"], p.marcas["pruebas"]
	if soloNuevo && (soloDeps || soloPruebas) || soloDeps && soloPruebas {
		return uso("--comentario, --dependencias y --pruebas van de una en una.")
	}
	version, comentarios := 0, 0
	var vistas map[string]bool // las revisiones que ya había al empezar
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, ruta, nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x struct {
			propuesta
			Comments int `json:"comments"`
		}
		if json.Unmarshal(datos, &x) != nil || x.Number == 0 {
			return vistazo{}, noSeEntiende()
		}
		var fallan, pendientes []string
		for _, k := range x.Checks {
			switch k.State {
			case "fail":
				fallan = append(fallan, linea(k.Name))
			case "pending":
				pendientes = append(pendientes, linea(k.Name))
			}
		}
		var extra []string // lo que se cuenta además de las comprobaciones
		v := vistazo{datos: datos, paso: pasoPropuesta, pinta: func() {
			p.di("Propuesta #%d, versión %d.", x.Number, x.Version)
			for _, k := range x.Checks {
				p.di("%s", partes(p.enClaro(k.State), linea(k.Name), linea(k.Detail)))
			}
			for _, l := range extra {
				p.di("%s", l)
			}
			p.di("%s", linea(x.URL))
		}}
		acaba := func(motivo string, err error) (vistazo, error) {
			outcome, dicho := "done", ""
			if err != nil {
				outcome, dicho = "failed", err.Error()
			}
			v.acabo, v.err, v.datos = true, err, conEspera(datos, outcome, motivo, dicho)
			return v, nil
		}
		sigue := func() (vistazo, error) {
			v.datos = conEspera(datos, "pending", espera.MotivoPendiente, v.falta)
			return v, nil
		}
		// Las esperas sueltas: su resultado y el motivo que lo acompaña.
		suelta := func(r espera.Resultado, motivo string) (vistazo, error) {
			switch {
			case r.Hecho != "":
				extra = append(extra, frase(r.Hecho))
				return acaba(motivo, nil)
			case r.Imposible != "":
				return acaba(motivo, fallo(salidaRechazo, frase(r.Imposible)))
			}
			v.falta = r.Falta
			return sigue()
		}
		// Quien espera va a unir la versión que miró: una nueva no se da por comprobada en su nombre.
		if !soloDeps && !soloPruebas && version != 0 && x.Version != version {
			return acaba(espera.MotivoVersionNueva, fallo(salidaChoque, fmt.Sprintf("Subieron la versión %d mientras esperabas: vuelve a mirar la propuesta y repite.", x.Version)))
		}
		version = x.Version
		switch x.State {
		case "merged":
			extra = append(extra, fmt.Sprintf(p.tr("Entró al tronco como @%d."), x.MergedTx))
			return acaba(espera.MotivoUnida, nil)
		case "closed":
			return acaba(espera.MotivoCerrada, fallo(salidaChoque, "La propuesta se cerró sin unir."))
		}
		switch {
		case soloPruebas:
			return suelta(espera.Pruebas(x.AwaitsRunApproval))
		case soloDeps:
			crudo, err := p.api(http.MethodGet, ruta+"/dependencies", nil, nil)
			if err != nil {
				return vistazo{}, err
			}
			var d struct {
				DependsOn []espera.Dependencia `json:"depends_on"`
			}
			if json.Unmarshal(crudo, &d) != nil || d.DependsOn == nil {
				return vistazo{}, noSeEntiende()
			}
			return suelta(espera.Dependencias(d.DependsOn))
		}

		crudo, err := p.api(http.MethodGet, ruta+"/missing", nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		var lista struct {
			Items []struct {
				Key      string `json:"key"`
				State    string `json:"state"`
				Title    string `json:"title"`
				Action   string `json:"action"`
				Optional bool   `json:"optional"`
			} `json:"items"`
		}
		if json.Unmarshal(crudo, &lista) != nil || len(lista.Items) == 0 {
			return vistazo{}, noSeEntiende()
		}
		crudo, err = p.api(http.MethodGet, ruta+"/verdicts", nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		var revisiones struct {
			Verdicts []opinionEsperada `json:"verdicts"`
		}
		if json.Unmarshal(crudo, &revisiones) != nil {
			return vistazo{}, noSeEntiende()
		}

		primera := vistas == nil
		if primera {
			vistas, comentarios = map[string]bool{}, x.Comments
		}
		var piden, nuevo, claves []string
		for _, r := range revisiones.Verdicts {
			llega := !primera && !vistas[r.ID]
			if primera {
				vistas[r.ID] = true
			}
			quien := arroba(linea(r.Reviewer.Handle))
			// Uno de una versión anterior que ya estaba al empezar no corta la espera: falta que vuelvan a opinar.
			if r.Verdict == "request_changes" && (llega || r.Counts && r.Version == x.Version) {
				piden = append(piden, quien)
			}
			if llega {
				nuevo = append(nuevo, quien+" "+p.tr(loQueOpina[r.Verdict]))
			}
		}
		if n := x.Comments - comentarios; n > 0 {
			nuevo = append(nuevo, fmt.Sprintf(p.tr("%d comentario(s) nuevo(s): «propuesta comentarios» los enseña"), n))
		}
		extra = append(extra, nuevo...)

		var bloquea, falta []string
		for _, n := range lista.Items {
			// «merger» es quién la une: que la tenga que unir otra persona no impide que se pueda unir.
			if n.State == "done" || n.Optional || n.Key == "merger" {
				continue
			}
			falta = append(falta, linea(n.Title))
			// Los cambios pedidos se miran arriba; un tronco congelado u horario se abre solo.
			if n.State == "blocked" && n.Key != "changes" && n.Key != "frozen" {
				bloquea = append(bloquea, strings.TrimSpace(linea(n.Title)+". "+linea(n.Action)))
				claves = append(claves, n.Key)
			}
		}
		for _, l := range falta {
			extra = append(extra, fmt.Sprintf(p.tr("Falta: %s"), l))
		}
		// A quien la propuso desde un derivado, con qué orden sube lo corregido.
		if o := x.Source; o != nil && o.NewVersion != "" && len(piden)+len(fallan)+len(bloquea) > 0 {
			extra = append(extra, fmt.Sprintf(p.tr(otraVersionDesdeDerivado), linea(o.NewVersion)))
		}
		switch {
		case len(piden) > 0:
			return acaba(espera.MotivoPidenCambios, fallo(salidaRechazo, "Piden cambios: "+strings.Join(piden, ", ")+". Lo que piden: «"+
				terminalid.Nombre+" propuesta comentarios "+linea(p.args[0])+" "+strconv.Itoa(x.Number)+"»."))
		case len(fallan) > 0:
			return acaba(espera.MotivoFalla, fallo(salidaRechazo, "Fallan comprobaciones: "+strings.Join(fallan, ", ")+"."))
		case len(bloquea) > 0:
			return acaba(espera.Bloqueo(claves), fallo(salidaRechazo, "Está bloqueada: "+strings.Join(bloquea, " ")))
		}
		if soloNuevo {
			v.falta = p.tr("un comentario o una revisión")
			if len(nuevo) > 0 {
				return acaba(espera.MotivoNovedades, nil)
			}
			return sigue()
		}
		v.falta = strings.Join(slices.Compact(append(pendientes, falta...)), ", ")
		// Sin ninguna comprobación no hay nada en verde: el servidor no las pudo leer.
		if len(x.Checks) > 0 && v.falta == "" {
			if x.AwaitsRunApproval {
				extra = append(extra, p.tr("Sus pruebas no se han aprobado ni corrido: unirla las aprueba."))
			}
			return acaba(espera.MotivoLista, nil)
		}
		motivo, por := espera.SinAvance(espera.Abierta{Borrador: x.State == "draft", SinAprobar: x.AwaitsRunApproval,
			CadenaFallida: x.Chain != nil && x.Chain.Failed != "", Pendientes: pendientes, Faltan: len(falta)})
		switch {
		case motivo != "":
			if motivo == espera.MotivoPruebasSinAprobar {
				por += p.tr(" Con --pruebas aguarda esa aprobación.")
			}
			return acaba(motivo, fallo(salidaRechazo, frase(por)))
		case len(nuevo) > 0:
			return acaba(espera.MotivoNovedades, fallo(salidaChoque, "Hay novedades ("+strings.Join(nuevo, "; ")+"): mira la propuesta y repite."))
		case v.falta == "":
			v.falta = p.tr("las comprobaciones")
		}
		return sigue()
	})
}
