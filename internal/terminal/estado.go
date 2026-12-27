package terminal

// `jh estado`: lo que le toca a quien llama, en una pantalla. Junta cuatro listas que ya tienen su orden (espera-por-mi,
// avisos, pendientes --ver mias y buscar-issues) sin ruta nueva en el servidor.

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"jighub/internal/terminalid"
)

// filasDeEstado es cuántas filas de cada lista se enseñan sin --limite, para que las cuatro quepan en una pantalla.
const filasDeEstado = 5

// issuesAMiCargo es la búsqueda de los issues asignados a quien llama.
const issuesAMiCargo = "is:open is:issue asignado:yo"

func ordenEstado() orden {
	return orden{ruta: "estado", opts: "[--limite N]", valores: []string{"limite"}, hacer: (*peticion).loQueMeToca,
		ayuda: "En una pantalla, lo que te toca: lo que espera por ti, avisos sin atender, tus propuestas abiertas y los issues asignados a ti,\nen todos tus proyectos. --limite N: cuántas filas de cada cosa (5). Si tu token no alcanza una de las cuatro, lo dice y enseña\nlas demás."}
}

// parteDeEstado es una de las cuatro listas: su nombre en --json, lo que se pide y cómo se enseña.
type parteDeEstado struct {
	clave, titulo, ruta string
	q                   url.Values
	pintar              func(datos []byte) error
}

func (p *peticion) loQueMeToca() error {
	if _, err := p.pagina(); err != nil { // comprueba --limite
		return err
	}
	filas := filasDeEstado
	if v := p.valores["limite"]; v != "" {
		n, err := numero(v, "--limite")
		if err != nil {
			return err
		}
		filas = int(n)
	}
	limite := strconv.Itoa(filas)

	partesDe := []parteDeEstado{
		{clave: "waiting", titulo: p.tr("Esperan por ti"), ruta: "/api/v1/user/waiting", q: url.Values{"limit": {limite}},
			pintar: func(d []byte) error { return pintarRespuesta(p, d, p.estadoEspera(filas)) }},
		{clave: "notifications", titulo: "Avisos sin atender", ruta: "/api/v1/user/notifications", q: url.Values{"limit": {limite}},
			pintar: func(d []byte) error { return pintarRespuesta(p, d, p.estadoAvisos) }},
		{clave: "proposals", titulo: "Tus propuestas abiertas", ruta: "/api/v1/proposals", q: url.Values{"ver": {"mias"}, "state": {"open"}, "limit": {limite}},
			pintar: func(d []byte) error { return pintarRespuesta(p, d, p.estadoPropuestas) }},
		{clave: "issues", titulo: "Issues asignados a ti", ruta: "/api/v1/search/issues", q: url.Values{"q": {issuesAMiCargo}, "limit": {limite}},
			pintar: func(d []byte) error { return pintarRespuesta(p, d, p.estadoIssues) }},
	}

	pedidos := make([]lecturaAdelantada, len(partesDe))
	for i, x := range partesDe {
		pedidos[i] = lecturaAdelantada{ruta: x.ruta, q: x.q}
	}
	lee := p.aLaVez(pedidos)
	datos := make([][]byte, len(partesDe))
	negadas := map[int]error{}
	for i, x := range partesDe {
		d, err := lee(x.ruta, x.q)
		if err != nil {
			// Solo un permiso que falta deja seguir con las demás: con lo otro (sesión, red, servidor) no hay nada que enseñar.
			var f *falla
			if !errors.As(err, &f) || f.estado != http.StatusForbidden {
				return err
			}
			negadas[i] = err
			continue
		}
		datos[i] = d
	}
	if len(negadas) == len(partesDe) {
		return negadas[0]
	}

	if p.json() {
		todo := map[string]any{}
		omitido := map[string]string{}
		for i, x := range partesDe {
			if err := negadas[i]; err != nil {
				omitido[x.clave] = err.Error()
				continue
			}
			todo[x.clave] = json.RawMessage(datos[i])
		}
		if len(omitido) > 0 {
			todo["omitted"] = omitido
		}
		raw, err := json.Marshal(todo)
		if err != nil {
			return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
		}
		return escribeJSON(p.e.Salida, p.ocultos, raw)
	}
	for i, x := range partesDe {
		if err := negadas[i]; err != nil {
			p.di("%s: no se pudo leer. %s", x.titulo, linea(err.Error()))
			continue
		}
		if err := x.pintar(datos[i]); err != nil {
			return err
		}
	}
	return nil
}

func (p *peticion) estadoEspera(filas int) func(esperaPorMiAPI) {
	return func(d esperaPorMiAPI) {
		if len(d.Items) == 0 {
			p.di("Esperan por ti: nada.")
		} else {
			p.di("Esperan por ti (%d):", d.Total)
		}
		for _, it := range d.Items[:min(len(d.Items), filas)] {
			donde := p.tr("tu cuenta")
			if it.Project != "" {
				donde = linea(it.Org + "/" + it.Project)
			}
			p.di("  %s", partes(donde, linea(it.Ask)))
		}
		if len(d.Items) > filas || d.Left > 0 || d.Truncated {
			p.di("  Hay más: %s espera-por-mi", terminalid.Nombre)
		}
		if d.Incomplete {
			p.di("  jig no contestó por algún proyecto: puede faltar algo.")
		}
	}
}

func (p *peticion) estadoAvisos(pg pagina[struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Project string `json:"project"`
}]) {
	p.tituloDeEstado("Avisos sin atender", "ninguno", len(pg.Data))
	for _, a := range pg.Data {
		p.di("  [%s] %s", linea(a.ID), partes(linea(p.claseDeAviso(a.Kind)), linea(a.Project), linea(a.Title)))
	}
	p.masDeEstado(pg.NextCursor, "avisos")
}

func (p *peticion) estadoPropuestas(pg pagina[struct {
	Org     string `json:"org"`
	Project string `json:"project"`
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Waits   bool   `json:"auto_merge_pending"`
	Review  string `json:"review"`
	Check   string `json:"check"`
	// Incomplete es lo que el servidor no pudo leer.
	Incomplete []string `json:"incomplete"`
}]) {
	p.tituloDeEstado("Tus propuestas abiertas", "ninguna", len(pg.Data))
	for _, x := range pg.Data {
		p.di("  %s", partes(linea(x.Org+"/"+x.Project)+" #"+strconv.Itoa(x.Number), linea(x.Title), p.marcasDePropuesta(x.Review, x.Check), p.seUneSola(x.Waits)))
		p.loNoLeido(x.Incomplete)
	}
	p.masDeEstado(pg.NextCursor, "pendientes --ver mias")
}

func (p *peticion) estadoIssues(pg pagina[struct {
	Org     string `json:"org"`
	Project string `json:"project"`
	Issue   *issue `json:"issue"`
}]) {
	p.tituloDeEstado("Issues asignados a ti", "ninguno", len(pg.Data))
	for _, x := range pg.Data {
		if x.Issue != nil {
			p.di("  %s", partes(linea(x.Org+"/"+x.Project)+" #"+strconv.Itoa(x.Issue.Number), linea(x.Issue.Title)))
		}
	}
	p.masDeEstado(pg.NextCursor, `buscar-issues "`+issuesAMiCargo+`"`)
}

func (p *peticion) tituloDeEstado(titulo, vacio string, cuantas int) {
	if cuantas == 0 {
		p.di("%s: %s.", p.tr(titulo), p.tr(vacio))
		return
	}
	p.di("%s:", p.tr(titulo))
}

// masDeEstado dice con qué orden se ve entera una lista que no cupo.
func (p *peticion) masDeEstado(cursor *string, orden string) {
	if cursor != nil && *cursor != "" {
		p.di("  Hay más: %s %s", terminalid.Nombre, orden)
	}
}
