package terminal

// Más esperas: el verde del verificador, una tarea en un runner y lo que espera un enjambre (un cambio retenido, la cola y un
// plan). Cuándo se cumple cada una lo dice internal/espera, como en wait_for.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"jighub/internal/ansi"
	"jighub/internal/espera"
	"jighub/internal/logview"
	"jighub/internal/terminalid"
)

func ordenesEsperasMas() []orden {
	conMax := []string{"max"}
	return []orden{
		{ruta: "esperar ruta", args: "<org/proyecto> <ruta>", opts: "[--desde @N] [--max T]", n: 2, valores: []string{"max", "desde"}, hacer: (*peticion).esperarRuta,
			ayuda: "Aguarda a que un cambio del tronco principal toque un archivo o una carpeta. Sin --desde empieza en la punta; al terminar\ndice con cuál seguir. Vale para agentes, que no reciben avisos de ruta. Falla si el proyecto está archivado, como «esperar cola»,\n«issue», «plan» y «discusion»." + ayudaSalidaEspera},
		{ruta: "esperar verde", args: "<org/proyecto> [@N]", opts: "[--max T] [--completo] [--tronco T]", n: 1, mas: 1, valores: []string{"max", "tronco"}, marcas: []string{"completo"}, hacer: (*peticion).esperarVerde,
			ayuda: "Aguarda a que el verificador dé por bueno el cambio @N (con --completo, con la batería entera); falla si lo revierten. Sin @N,\na que el tronco no esté en rojo." + ayudaSalidaEspera},
		{ruta: "esperar retenido", args: "<org/proyecto> <id>", opts: "[--max T] [--tronco T]", n: 2, valores: []string{"max", "tronco"}, hacer: (*peticion).esperarRetenido,
			ayuda: "Aguarda a que aprueben o rechacen un cambio retenido por una zona protegida (su id, como A3). Falla si lo rechazan o no puede\nentrar." + ayudaSalidaEspera},
		{ruta: "esperar cola", args: "<org/proyecto>", opts: "[--desde C] [--max T]", n: 1, valores: []string{"max", "desde"}, hacer: (*peticion).esperarCola,
			ayuda: "Aguarda a que haya en la cola una tarea libre; no la toma («cola tomar»). Al terminar dice con qué --desde seguir: así solo cuentan\nlas que aparezcan después." + ayudaSalidaEspera},
		{ruta: "esperar issue", args: "<org/proyecto> <número>", opts: "[--max T] [--comentario]", n: 2, valores: conMax, marcas: []string{"comentario"}, hacer: (*peticion).esperarIssue,
			ayuda: "Aguarda a que se cierre el issue <número>, por ejemplo uno del que depende lo tuyo. Falla si se cierra sin hacerse (o como\nduplicado), si se transfiere o si agotó sus intentos en la cola. Con --comentario aguarda un comentario nuevo." + ayudaSalidaEspera},
		{ruta: "esperar plan", args: "<org/proyecto> <número>", opts: "[--desde C] [--max T]", n: 2, valores: []string{"max", "desde"}, hacer: (*peticion).esperarPlan,
			ayuda: "Aguarda a que avance el plan del issue <número>: que una tarea termine, se descarte o falle, o que esté entero. Falla si lo que\nqueda no puede avanzar solo. Al terminar dice con qué --desde seguir." + ayudaSalidaEspera},
		{ruta: "esperar tarea", args: "<org/proyecto> <id>", opts: "[--max T]", n: 2, valores: conMax, hacer: (*peticion).esperarTarea,
			ayuda: "Aguarda a que termine una ejecución de una tarea (su id lo enseña «tarea ejecutar»). Falla si no sale bien." + ayudaSalidaEspera},
	}
}

// vistazoDe pasa a vistazo lo que dijo internal/espera. Sin --json, al acabar se dice en qué quedó.
func (p *peticion) vistazoDe(r espera.Resultado, datos []byte, seguir func()) vistazo {
	v := vistazo{datos: datos, falta: r.Falta, motivo: r.Motivo, hecho: r.Hecho, pinta: func() {
		if r.Hecho != "" {
			p.di("%s", frase(r.Hecho))
		}
		if seguir != nil {
			seguir()
		}
	}}
	ajeno := linea(r.Ajeno)
	switch {
	case r.Hecho != "":
		v.acabo = true
	case r.Imposible != "":
		v.acabo, v.err = true, fallo(salidaRechazo, strings.TrimSpace(frase(r.Imposible)+" "+ajeno))
	case ajeno != "":
		v.falta += " (" + ajeno + ")"
	}
	return v
}

// frase pone la mayúscula a lo que internal/espera dice en minúscula.
func frase(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

func (p *peticion) esperarVerde() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	var n uint64
	if len(p.args) > 1 {
		texto, err := p.cambioArg(1)
		if err != nil {
			return err
		}
		if n, err = numero(texto, "El cambio"); err != nil {
			return err
		}
	}
	completo := p.marcas["completo"]
	if completo && n == 0 {
		return uso("--completo va con un @N.")
	}
	q := url.Values{}
	if t := p.valores["tronco"]; t != "" {
		q.Set("trunk", t)
	}
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, base+"/verification", q, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x espera.Verificacion
		if json.Unmarshal(datos, &x) != nil || x.Status == "" {
			return vistazo{}, noSeEntiende()
		}
		v := p.vistazoDe(espera.Verde(x, n, completo), datos, nil)
		for _, r := range x.Reverts {
			if n != 0 && r.Tx == n && v.err != nil && q.Get("trunk") == "" {
				v.err = fallo(salidaRechazo, v.err.Error()+"\nEl registro de la prueba y cómo recuperarlo: "+terminalid.Nombre+
					" verificacion por-que "+linea(p.args[0])+" --cambio @"+n10(n))
			}
		}
		return v, nil
	})
}

func (p *peticion) esperarRetenido() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id := p.args[1]
	if strings.Trim(id, "A0123456789") != "" {
		return uso("El id es el de la aprobación, como A3.")
	}
	// Cada tronco numera los suyos: sin decir cuál, el principal.
	q := url.Values{"trunk": {"principal"}}
	if t := p.valores["tronco"]; t != "" {
		q.Set("trunk", t)
	}
	return p.aguardar(func() (vistazo, error) {
		todos, _, err := enterasCon[espera.Retencion](p, base+"/approvals", q)
		if err != nil {
			return vistazo{}, err
		}
		var visto any = struct{}{}
		for _, x := range todos {
			if x.ID == id {
				visto = x
			}
		}
		datos, err := json.Marshal(visto)
		if err != nil {
			return vistazo{}, noSeEntiende()
		}
		return p.vistazoDe(espera.Retenido(todos, id), datos, nil), nil
	})
}

func (p *peticion) esperarCola() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cursor := p.valores["desde"]
	if _, _, err := espera.Cola(cursor, nil); err != nil {
		return uso("--desde es el que dijo la espera anterior, tal cual.")
	}
	seguir := func() { p.di("Para seguir: esperar cola %s --desde %s", linea(p.args[0]), linea(cursor)) }
	return p.aguardar(func() (vistazo, error) {
		todos, _, err := enteras[espera.EnCola](p, base+"/queue")
		if err != nil {
			return vistazo{}, err
		}
		r, libres, err := espera.Cola(cursor, todos)
		if err != nil {
			return vistazo{}, noSeEntiende()
		}
		cursor = r.Cursor
		if libres == nil {
			libres = []espera.EnCola{}
		}
		datos, err := json.Marshal(map[string]any{"data": libres, "cursor": cursor})
		if err != nil {
			return vistazo{}, noSeEntiende()
		}
		return p.vistazoDe(r, datos, func() {
			for _, x := range libres {
				pide := ""
				if len(x.Needs) > 0 {
					pide = "pide " + linea(strings.Join(x.Needs, ", "))
				}
				p.di("%s", partes("#"+n10(uint64(x.Number)), linea(x.Priority), pide, linea(x.Title)))
			}
			seguir()
		}), nil
	})
}

func (p *peticion) esperarPlan() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	cursor := p.valores["desde"]
	if _, err := espera.Avance(cursor, espera.Plan{}); err != nil {
		return uso("--desde es el que dijo la espera anterior, tal cual.")
	}
	seguir := func() {
		p.di("Para seguir: esperar plan %s %s --desde %s", linea(p.args[0]), linea(p.args[1]), linea(cursor))
	}
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, ruta+"/plan", nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x espera.Plan
		if json.Unmarshal(datos, &x) != nil || x.Number == 0 {
			return vistazo{}, noSeEntiende()
		}
		r, err := espera.Avance(cursor, x)
		if err != nil {
			return vistazo{}, noSeEntiende()
		}
		cursor = r.Cursor
		junto, err := json.Marshal(map[string]any{"plan": json.RawMessage(datos), "cursor": cursor})
		if err != nil {
			return vistazo{}, noSeEntiende()
		}
		return p.vistazoDe(r, junto, seguir), nil
	})
}

func (p *peticion) esperarIssue() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	antes := -1
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, ruta, url.Values{"limit": {"1"}}, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x espera.UnIssue
		if json.Unmarshal(datos, &x) != nil || x.Number == 0 {
			return vistazo{}, noSeEntiende()
		}
		if p.marcas["comentario"] {
			if antes < 0 {
				antes = x.Comments
			}
			return p.vistazoDe(espera.Comentario(x, antes), datos, nil), nil
		}
		return p.vistazoDe(espera.Cierre(x), datos, nil), nil
	})
}

func (p *peticion) esperarTarea() error {
	ruta, err := p.ejecucionRuta()
	if err != nil {
		return err
	}
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, ruta, nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x ejecucionDetalle
		if json.Unmarshal(datos, &x) != nil || x.Run.State == "" {
			return vistazo{}, noSeEntiende()
		}
		v := vistazo{datos: datos, falta: p.tr("que termine la tarea"), pinta: func() {
			p.ejecucionLinea(x.Run)
			fin := logview.Select(ansi.Strip(x.Log), logview.Query{MaxLines: 40})
			if len(fin.Lines) == 0 {
				return
			}
			p.di("Final del registro:")
			p.cuerpo(fin.Plain())
			if x.LogCut || fin.Total > len(fin.Lines) {
				p.di("Entero: jh tarea registro %s %s; para ir al error, con --buscar \"error|FAIL|panic\".", linea(p.args[0]), linea(x.Run.ID))
			}
		}}
		switch x.Run.State {
		case "queued":
			v.falta = p.tr("que haya una máquina")
			if x.Waiting != nil {
				v.falta = linea(x.Waiting.Reason)
			}
		case "running":
		case "ok":
			v.acabo, v.motivo = true, espera.MotivoEjecucionBien
		default:
			v.acabo, v.err, v.motivo = true, fallo(salidaRechazo, "La tarea no salió bien: "+p.enClaraF(x.Run.State)+"."), espera.MotivoEjecucionMal
		}
		return v, nil
	})
}
