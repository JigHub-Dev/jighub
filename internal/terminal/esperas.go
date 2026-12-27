package terminal

// «jh esperar»: que un agente (o un guion) aguarde con una sola orden a que acaben unas comprobaciones, llegue una revisión o
// una respuesta, o se pueda entrar. Solo lee. El servidor no retiene peticiones: el programa pregunta cada cierto tiempo, y
// cada pregunta pasa por los permisos de siempre, así que a quien le retiran el acceso se le acaba la espera con un no.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"jighub/internal/espera"
)

const (
	pasoEspera       = 20 * time.Second // unas 3 peticiones por minuto
	pasoTurno        = time.Minute
	plazoEspera      = 30 * time.Minute // sin --max
	maxEspera        = 24 * time.Hour
	fallosSeguidos   = 3  // del servidor o de la red, antes de rendirse
	maxPaginasEspera = 10 // de 100: con más no se puede decir que todo esté bien
)

const ayudaSalidaEspera = "\nSale con 0 si pasó, 7 si falló, 6 si llega un recado para ti y 9 si se acaba el tiempo (--max 90s, 30m, 2h; 30m sin él, 24h como mucho).\nCon --json, «wait» dice en qué quedó y por qué."

func ordenesEsperar() []orden {
	conMax := []string{"max"}
	return []orden{
		{ruta: "esperar propuesta", args: "<org/proyecto> <número>", opts: "[--max T] [--comentario] [--dependencias] [--pruebas]", n: 2, valores: conMax, marcas: []string{"comentario", "dependencias", "pruebas"}, hacer: (*peticion).esperarPropuesta,
			ayuda: "Aguarda a que una propuesta se pueda unir o entre. Falla si piden cambios, algo la bloquea o ya no puede avanzar sola (borrador,\ncadena sin ponerse al día, pruebas de fuera sin aprobar). Sale con 6 si la cierran, suben otra versión o llega un comentario o una\nrevisión; con --comentario aguarda justo eso. Con --dependencias aguarda a que entre aquello de lo que depende y con --pruebas, a que\nuna persona apruebe correr sus pruebas." + ayudaSalidaEspera},
		{ruta: "esperar llevada", args: "<org/proyecto> <número>", opts: "[--tronco T] [--max T]", n: 2, valores: []string{"max", "tronco"}, hacer: (*peticion).esperarLlevada,
			ayuda: "Aguarda a que una propuesta llegue a los troncos de versión que se pidieron con «propuesta llevar» (con --tronco, solo a ese).\nFalla si alguno no entra, si nadie lo pidió, si se cierra sin unir o si sin unir se atasca (como en «esperar propuesta»)." + ayudaSalidaEspera},
		{ruta: "esperar marcador", args: "<org/proyecto> <nombre>", opts: "[--desde @N] [--tronco T] [--max T]", n: 2, valores: []string{"max", "desde", "tronco"}, hacer: (*peticion).esperarMarcador,
			ayuda: "Aguarda a que un marcador se mueva de donde está (con --desde, de ese @N). Falla si es fijo o no existe." + ayudaSalidaEspera},
		{ruta: "esperar version", args: "<org/proyecto> <etiqueta>", opts: "[--max T]", n: 2, valores: conMax, hacer: (*peticion).esperarVersion,
			ayuda: "Aguarda a que una versión esté publicada con sus archivos, también la programada. Falla si es un borrador sin hora, si la\nprogramada no salió, si la retiran o si sus archivos fallan." + ayudaSalidaEspera},
		{ruta: "esperar cambio", args: "<org/proyecto> <@N>", opts: "[--max T]", n: 2, valores: conMax, hacer: (*peticion).esperarCambio,
			ayuda: "Aguarda las comprobaciones publicadas en un cambio («checks»): sin ninguna, sigue esperando." + ayudaSalidaEspera},
		{ruta: "esperar revision", args: "<org/proyecto> <@N>", opts: "[--max T] [--de-persona]", n: 2, valores: conMax, marcas: []string{"de-persona"}, hacer: (*peticion).esperarRevision,
			ayuda: "Aguarda a que alguien revise un cambio: falla si queda algún reparo abierto y pasa si hay un visto bueno (con --de-persona, el de un agente no cuenta).\nFalla también si el proyecto está archivado." + ayudaSalidaEspera},
		{ruta: "esperar despliegue", args: "<org/proyecto> <id>", opts: "[--max T] [--fin]", n: 2, valores: conMax, marcas: []string{"fin"}, hacer: (*peticion).esperarDespliegue,
			ayuda: "Aguarda a que un despliegue pueda empezar (visto bueno dado y sin esperas); con --fin, a que termine bien. Falla si lo\nrechazan, cancelan o falla, y sin --fin si ya está en curso o hecho." + ayudaSalidaEspera},
		{ruta: "esperar respuesta", args: "<org/proyecto> <id>", opts: "[--max T]", n: 2, valores: conMax, hacer: (*peticion).esperarRespuesta,
			ayuda: "Aguarda la respuesta a una pregunta de un agente (su id lo enseña «preguntas»). Falla si se retira o caduca." + ayudaSalidaEspera},
		{ruta: "esperar discusion", args: "<org/proyecto> <número>", opts: "[--max T] [--comentario]", n: 2, valores: conMax, marcas: []string{"comentario"}, hacer: (*peticion).esperarDiscusion,
			ayuda: "Aguarda a que una pregunta tenga respuesta aceptada; en otra discusión, o con --comentario, a que llegue un comentario nuevo. Falla si se cierra antes." + ayudaSalidaEspera},
		{ruta: "esperar evento", args: "<org/proyecto>", opts: "[--tipo T,T] [--ruta R,R] [--desde C] [--max T]", n: 1, valores: []string{"max", "tipo", "desde", "ruta"}, hacer: (*peticion).esperarEvento,
			ayuda: "Aguarda a que pase algo en el proyecto, como wiki.edited, conversation.locked, contributor.new o release.published; --tipo\nadmite varios y «conversation.*». Sin --desde empieza ahora; al terminar dice con cuál seguir." + ayudaSalidaEspera},
		{ruta: "esperar turno", args: "<org/proyecto>", opts: "[--max T]", n: 1, valores: conMax, hacer: (*peticion).esperarTurno,
			ayuda: "Aguarda a que puedas entrar cambios («puedo-entrar»). Falla enseguida si esperar no lo arregla (permisos, archivado)." + ayudaSalidaEspera},
	}
}

// vistazo es lo que se vio en una pregunta al servidor.
type vistazo struct {
	datos []byte        // lo que contestó, para --json
	pinta func()        // sin --json
	acabo bool          // ya no hay que esperar
	err   error         // con acabo: nil si pasó
	falta string        // sin acabo: qué se espera
	paso  time.Duration // cuándo volver a preguntar; 0: pasoEspera
	// Lo que dice «wait» en --json: el motivo (internal/espera) y, si pasó, la frase.
	motivo, hecho string
}

// noEnArchivado son las esperas de algo que en un proyecto archivado ya no puede pasar.
var noEnArchivado = []string{"esperar revision", "esperar ruta", "esperar cola", "esperar issue", "esperar plan", "esperar discusion"}

// aguardar repite mira hasta que decida o hasta que pase --max.
func (p *peticion) aguardar(mira func() (vistazo, error)) error {
	plazo, dado, opcion := plazoEspera, "30m", "--max"
	if v, hay := p.valores["plazo"]; hay { // vigilar (cambios_debajo.go), que ya lo comprobó
		d, err := time.ParseDuration(v)
		if err == nil {
			plazo, dado, opcion = d, v, "--plazo"
		}
	} else if v, hay := p.valores["max"]; hay {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 || d > maxEspera {
			return uso("--max es un tiempo como 90s, 30m o 2h, de 24h como mucho.")
		}
		plazo, dado = d, v
	}
	p.ctx = sinReintentos(p.ctx) // aquí ya se vuelve a preguntar: sin repeticiones dentro de otras
	p.decirAvance()
	hasta := p.e.Ahora().Add(plazo)
	fallos, dicho := 0, ""
	mirado := false // si el proyecto está archivado: una vez y solo si hay que esperar
	var visto vistazo
	for {
		v, err := mira()
		if err != nil {
			var f *falla
			if fallos++; !errors.As(err, &f) || f.salida != salidaServidor || fallos >= fallosSeguidos {
				return err
			}
		} else {
			fallos, visto = 0, v
			if !v.acabo && !mirado {
				mirado = true
				if p.yaNoPuedePasar() {
					r := espera.Archivado()
					v.acabo, v.err, v.motivo = true, fallo(salidaRechazo, frase(r.Imposible)), r.Motivo
					v.datos = conEspera(v.datos, "failed", r.Motivo, r.Imposible)
				}
			}
			if v.acabo {
				return p.acabarEspera(v, v.err)
			}
			if p.recadosNuevos() != 0 {
				return fallo(salidaChoque, "Llegó un recado: atiéndelo y, si sigues esperando, vuelve a pedir la espera.")
			}
			if v.falta != dicho {
				dicho = v.falta
				fmt.Fprintf(p.err, "Esperando: %s.\n", dicho)
			}
		}
		queda := hasta.Sub(p.e.Ahora())
		if queda <= 0 {
			que := dicho
			if que == "" {
				que = p.tr("lo que pediste")
			}
			return p.acabarEspera(visto, fallo(salidaPlazo, fmt.Sprintf("Se acabó el tiempo (%s %s) y sigue pendiente: %s.", opcion, dado, que)))
		}
		paso := visto.paso
		if paso <= 0 {
			paso = pasoEspera
		}
		if err := p.e.Dormir(p.ctx, min(paso, queda)); err != nil {
			return err
		}
	}
}

func (p *peticion) acabarEspera(v vistazo, err error) error {
	if v.datos == nil {
		return err
	}
	if p.json() {
		if e := escribeJSON(p.e.Salida, p.ocultos, p.conDesenlace(v, err)); e != nil {
			return fallo(salidaServidor, e.Error())
		}
		return err
	}
	v.pinta()
	return err
}

// yaNoPuedePasar mira si el proyecto de la espera está archivado, cuando eso decide. No poder leerlo no corta la espera.
func (p *peticion) yaNoPuedePasar() bool {
	if !slices.Contains(noEnArchivado, p.orden) {
		return false
	}
	base, err := p.proyecto(0)
	if err != nil {
		return false
	}
	datos, err := p.api(http.MethodGet, base+"/what-can-i-do", nil, nil)
	var x struct {
		Archived bool `json:"archived"`
	}
	return err == nil && json.Unmarshal(datos, &x) == nil && x.Archived
}

// conDesenlace añade «wait» a lo que contesta una espera que no lo puso ya: lo demás queda igual.
func (p *peticion) conDesenlace(v vistazo, err error) []byte {
	var x map[string]json.RawMessage
	if !strings.HasPrefix(p.orden, "esperar ") || json.Unmarshal(v.datos, &x) != nil || x == nil || x["wait"] != nil {
		return v.datos
	}
	outcome, motivo, dicho := "done", v.motivo, v.hecho
	switch {
	case !v.acabo:
		outcome, motivo, dicho = "pending", espera.MotivoPendiente, v.falta
	case err != nil:
		outcome, dicho = "failed", err.Error()
	}
	return conEspera(v.datos, outcome, cmp.Or(motivo, outcome), dicho)
}

func noSeEntiende() error {
	return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
}

// enteras trae todas las páginas de una lista y los datos juntos, como una sola página.
func enteras[T any](p *peticion, ruta string) ([]T, []byte, error) {
	return enterasCon[T](p, ruta, url.Values{})
}

// enterasCon es enteras con parámetros propios.
func enterasCon[T any](p *peticion, ruta string, propios url.Values) ([]T, []byte, error) {
	q := maps.Clone(propios) // el cursor de una vuelta no pasa a la siguiente
	q.Set("limit", "100")
	todo := []T{}
	for range maxPaginasEspera {
		datos, err := p.api(http.MethodGet, ruta, q, nil)
		if err != nil {
			return nil, nil, err
		}
		var pg pagina[T]
		if json.Unmarshal(datos, &pg) != nil {
			return nil, nil, noSeEntiende()
		}
		todo = append(todo, pg.Data...)
		if pg.NextCursor == nil || *pg.NextCursor == "" {
			junto, err := json.Marshal(pagina[T]{Data: todo})
			return todo, junto, err
		}
		q.Set("cursor", *pg.NextCursor)
	}
	return nil, nil, fallo(salidaOtro, fmt.Sprintf("Hay más de %d, que es lo que se mira de una vez: míralo en la web.", maxPaginasEspera*100))
}

func (p *peticion) esperarCambio() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	type check struct {
		Name    string `json:"name"`
		State   string `json:"state"`
		Summary string `json:"summary"`
		URL     string `json:"url,omitempty"`
	}
	return p.aguardar(func() (vistazo, error) {
		todos, datos, err := enteras[check](p, ruta+"/checks")
		if err != nil {
			return vistazo{}, err
		}
		var fallan, faltan []string
		for _, k := range todos {
			switch k.State {
			case "success":
			case "pending":
				faltan = append(faltan, linea(k.Name))
			default: // failure, error
				fallan = append(fallan, linea(k.Name))
			}
		}
		v := vistazo{datos: datos, falta: strings.Join(faltan, ", "), pinta: func() {
			for _, k := range todos {
				p.di("%s", partes(p.enClaro(k.State), linea(k.Name), linea(k.Summary), linea(k.URL)))
			}
		}}
		switch {
		case len(fallan) > 0:
			v.acabo, v.err, v.motivo = true, fallo(salidaRechazo, "Fallan comprobaciones: "+strings.Join(fallan, ", ")+"."), espera.MotivoFalla
		case len(todos) > 0 && len(faltan) == 0:
			v.acabo, v.motivo = true, espera.MotivoComprobado
		case len(todos) == 0:
			v.falta = p.tr("que se publique alguna comprobación")
		}
		return v, nil
	})
}

func (p *peticion) esperarRevision() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	type revision struct {
		ID          string `json:"id"`
		State       string `json:"state"`
		Reviewer    string `json:"reviewer"`
		Kind        string `json:"kind"`
		Responsible string `json:"responsible"`
		Body        string `json:"body"`
		Open        bool   `json:"open"`
		WithdrawnAt string `json:"withdrawn_at"`
	}
	return p.aguardar(func() (vistazo, error) {
		todas, datos, err := enteras[revision](p, ruta+"/reviews")
		if err != nil {
			return vistazo{}, err
		}
		var reparan []string
		bueno := false
		for _, r := range todas {
			switch {
			case r.State == "ok" && r.WithdrawnAt == "" && (r.Kind != "agent" || !p.marcas["de-persona"]):
				bueno = true
			case r.State == "concern" && r.Open:
				reparan = append(reparan, arroba(r.Reviewer))
			}
		}
		v := vistazo{datos: datos, falta: p.tr("una revisión"), pinta: func() {
			for _, r := range todas {
				retirado := ""
				if r.WithdrawnAt != "" {
					retirado = "retirado, no cuenta"
				}
				p.di("%s", partes(p.enClaraF(r.State), arroba(r.Reviewer), p.deAgente(r.Kind, r.Responsible), retirado, linea(r.ID)))
				p.cuerpo(r.Body)
			}
		}}
		switch {
		case len(reparan) > 0:
			v.acabo, v.err, v.motivo = true, fallo(salidaRechazo, "Hay reparos abiertos: "+strings.Join(reparan, ", ")+"."), espera.MotivoReparos
		case bueno:
			v.acabo, v.motivo = true, espera.MotivoAprobado
		}
		return v, nil
	})
}

func (p *peticion) esperarRespuesta() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, base+"/questions/"+id, nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x struct {
			preguntaDeAgente
			RetryAfter int `json:"retry_after_seconds"`
		}
		if json.Unmarshal(datos, &x) != nil || x.State == "" {
			return vistazo{}, noSeEntiende()
		}
		v := vistazo{datos: datos, falta: p.tr("la respuesta de una persona"), paso: time.Duration(x.RetryAfter) * time.Second, pinta: func() {
			p.preguntaLinea(x.preguntaDeAgente)
			if x.Answer != "" {
				p.di("  Respuesta:")
				p.cuerpo(x.Answer)
			}
		}}
		switch x.State {
		case "waiting":
		case "answered":
			v.acabo, v.motivo = true, espera.MotivoRespondida
		default:
			v.acabo, v.err, v.motivo = true, fallo(salidaRechazo, "La pregunta se cerró sin respuesta ("+p.enClaraF(x.State)+")."), espera.MotivoSinRespuesta
		}
		return v, nil
	})
}

func (p *peticion) esperarTurno() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, base+"/land-status", nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x struct {
			CanLand *bool `json:"can_land"`
			Reasons []struct {
				Reason string `json:"reason"`
			} `json:"reasons"`
			NoWait     bool `json:"waiting_wont_help"`
			TrunkRules []struct {
				Reason string `json:"reason"`
			} `json:"trunk_rules"`
		}
		if json.Unmarshal(datos, &x) != nil || x.CanLand == nil {
			return vistazo{}, noSeEntiende()
		}
		var motivos []string
		for _, r := range x.Reasons {
			motivos = append(motivos, strings.TrimSuffix(linea(r.Reason), "."))
		}
		v := vistazo{datos: datos, falta: strings.Join(motivos, "; "), paso: pasoTurno, pinta: func() {
			if !*x.CanLand {
				p.di("No: ahora no puedes entrar cambios en %s.", linea(p.args[0]))
				return
			}
			p.di("Sí: ahora puedes entrar cambios en %s.", linea(p.args[0]))
			for _, r := range x.TrunkRules {
				p.di("  No en cualquier tronco: %s", linea(r.Reason))
			}
		}}
		switch {
		case *x.CanLand:
			v.acabo, v.motivo = true, espera.MotivoPuedeEntrar
		case x.NoWait:
			v.acabo, v.err, v.motivo = true, fallo(salidaRechazo, "Esperar no lo arregla: "+v.falta+"."), espera.MotivoNoSeArregla
		}
		return v, nil
	})
}
