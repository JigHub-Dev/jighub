package terminal

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type propuesta struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	HiddenText bool   `json:"hidden_text"`
	State      string `json:"state"`
	Version    int    `json:"version"`
	BaseTx     uint64 `json:"base_tx"`
	Author     string `json:"author"`
	Files      int    `json:"files"`
	Added      int    `json:"added"`
	Removed    int    `json:"removed"`
	MergedTx   uint64 `json:"merged_tx"`
	Pending    string `json:"pending_approval"`
	Waits      bool   `json:"auto_merge_pending"`
	AutoMerge  *struct {
		Version     int    `json:"version"`
		RequestedBy string `json:"requested_by"`
	} `json:"auto_merge"`
	URL    string `json:"url"`
	Body   string `json:"body"`
	Visto  string `json:"text_version"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Changes []struct {
		Path    string `json:"path"`
		Op      string `json:"op"`
		Added   int    `json:"added"`
		Removed int    `json:"removed"`
		Diff    string `json:"diff"`
		Note    string `json:"note"`
	} `json:"changes"`
	Checks []struct {
		Name   string `json:"name"`
		State  string `json:"state"`
		Detail string `json:"detail"`
	} `json:"checks"`
	Fixes []struct {
		Number  int    `json:"number"`
		Project string `json:"project"`
		Title   string `json:"title"`
		Closes  bool   `json:"closes"`
	} `json:"fixes"`
}

func (p *peticion) propuestaLinea(x propuesta) {
	p.di("%s", partes("#"+strconv.Itoa(x.Number), linea(x.State), "versión "+strconv.Itoa(x.Version), linea(x.Title), arroba(x.Author),
		"+"+strconv.Itoa(x.Added)+" -"+strconv.Itoa(x.Removed), seUneSola(x.Waits)))
}

func (p *peticion) propuestas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["estado"]; v != "" {
		q.Set("state", v)
	}
	if v := p.valores["buscar"]; v != "" {
		q.Set("q", v)
		if p.valores["estado"] == "" { // sin esto el servidor deja solo las abiertas y «is:unida» no encontraría nada
			q.Set("state", "all")
		}
	}
	return lista(p, base+"/proposals", q, "No hay propuestas que cumplan eso.", p.propuestaLinea)
}

func (p *peticion) propuestaRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	n, err := p.numeroArg(1)
	return base + "/proposals/" + n, err
}

func (p *peticion) propuestaVer() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	pedido := p.valores["diff"]
	if pedido != "" {
		q.Set("diff", pedido)
	}
	return leer(p, ruta, q, func(x propuesta) {
		p.propuestaLinea(x)
		p.di("Sobre @%d. %s", x.BaseTx, linea(x.URL))
		if x.MergedTx > 0 {
			p.di("Unida en @%d.", x.MergedTx)
		}
		if x.Pending != "" {
			p.di("Retenida por la aprobación %s.", linea(x.Pending))
		}
		if a := x.AutoMerge; a != nil {
			quien := ""
			if a.RequestedBy != "" {
				quien = ", pedido por " + arroba(a.RequestedBy)
			}
			p.di("Unir cuando pase: la versión %d se une sola cuando pase la verificación%s. «propuesta no-unir» lo cancela.", a.Version, quien)
		}
		if len(x.Labels) > 0 {
			var nombres []string
			for _, l := range x.Labels {
				nombres = append(nombres, l.Name)
			}
			p.di("Etiquetas: %s", enumera(nombres, ""))
		}
		p.escondido(x.HiddenText)
		p.cuerpo(x.Body)
		p.marcaDeTexto(x.Visto)
		hay := false
		for _, c := range x.Changes {
			p.di("%s", partes(linea(c.Op), linea(c.Path), "+"+strconv.Itoa(c.Added)+" -"+strconv.Itoa(c.Removed)))
			if pedido != "" && c.Path == pedido {
				hay = true
				p.cuerpo(c.Diff)
				if c.Note != "" {
					p.di("  %s", linea(c.Note))
				}
			}
		}
		if pedido != "" && !hay {
			p.di("Esa ruta no está en la propuesta.")
		}
		for _, k := range x.Checks {
			p.di("%s", partes(linea(k.State), linea(k.Name), linea(k.Detail)))
		}
		for _, f := range x.Fixes {
			puede := "la puedes cerrar al unir (--cierra)"
			if !f.Closes {
				puede = "no la puedes cerrar"
			}
			p.di("Pide cerrar %s#%d (%s): %s", linea(f.Project), f.Number, linea(f.Title), puede)
		}
	})
}

type hilo struct {
	ID       string       `json:"id"`
	Resolved bool         `json:"resolved"`
	Comments []comentario `json:"comments"`
	More     int          `json:"more_replies"`
}

func (p *peticion) hilo(h hilo) {
	estado := ""
	if h.Resolved {
		estado = "resuelto"
	}
	p.di("\n%s", partes("Hilo "+linea(h.ID), estado))
	for _, c := range h.Comments {
		p.comentario(c)
	}
	if h.More > 0 {
		p.di("  (%d respuestas más)", h.More)
	}
}

func (p *peticion) conversacion(ruta string) error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta+"/comments", q, "No hay comentarios.", p.hilo)
}

func (p *peticion) comentar(ruta string) error {
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	in := map[string]any{"body": texto}
	if v := p.valores["hilo"]; v != "" {
		in["thread_id"] = v
	}
	if err := p.sobreLinea(in); err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/comments", nil, in, func(struct{}) { p.di("Comentario publicado.") })
}

func (p *peticion) propuestaComentarios() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.conversacion(ruta)
}

func (p *peticion) propuestaComentar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.comentar(ruta)
}

// parche lee --base y --parche, que van juntos: el parche se hizo sobre ese cambio.
func (p *peticion) parche() (uint64, string, error) {
	if p.valores["base"] == "" || p.valores["parche"] == "" {
		return 0, "", uso("Falta --carpeta RUTA, o --base @N (el cambio sobre el que hiciste el parche) y --parche ARCHIVO.")
	}
	base, err := numero(strings.TrimPrefix(p.valores["base"], "@"), "--base")
	if err != nil {
		return 0, "", err
	}
	texto, err := p.leerArchivo(p.valores["parche"], maxParche)
	if err != nil {
		return 0, "", err
	}
	if strings.TrimSpace(texto) == "" {
		return 0, "", uso("El parche está vacío.")
	}
	return base, texto, nil
}

// contenido pone en `in` lo que se propone: los archivos de una carpeta de jig, o un parche con su @N.
func (p *peticion) contenido(proyecto string, in map[string]any) error {
	if dir, hay := p.valores["carpeta"]; hay {
		if dir == "" || p.valores["base"] != "" || p.valores["parche"] != "" {
			return uso("--carpeta lleva la ruta de la carpeta y va sin --base ni --parche.")
		}
		tx, archivos, err := p.deCarpeta(proyecto)
		if err != nil {
			return err
		}
		in["base_tx"], in["files"] = tx, archivos
		return nil
	}
	tx, parche, err := p.parche()
	if err != nil {
		return err
	}
	in["base_tx"], in["patch"] = tx, parche
	return nil
}

func (p *peticion) propuestaAbrir() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if p.valores["titulo"] == "" {
		return uso("Falta --titulo.")
	}
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	in := map[string]any{"title": p.valores["titulo"], "body": texto, "draft": p.marcas["borrador"]}
	if v := p.valores["plantilla"]; v != "" {
		in["template"] = v
	}
	if err := p.contenido(base, in); err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/proposals", nil, in, func(x propuesta) {
		p.di("Abierta la propuesta #%d, versión %d: %s", x.Number, x.Version, linea(x.URL))
	})
}

func (p *peticion) propuestaVersion() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	// La versión de la que partes la dices tú: rellenarla con la de ahora taparía lo que subió otra persona.
	if p.valores["de"] == "" {
		return uso("Falta --de: la versión de la que partiste (la ves con «propuesta ver»).")
	}
	de, err := numero(p.valores["de"], "--de")
	if err != nil {
		return err
	}
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	in := map[string]any{"version": de, "note": p.valores["nota"]}
	if err := p.contenido(base, in); err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/versions", nil, in, func(x propuesta) { p.di("Subida la versión %d de la propuesta #%d.", x.Version, x.Number) })
}

func (p *peticion) propuestaUnir() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	if p.valores["version"] == "" {
		return uso("Falta --version: la versión que revisaste (la ves con «propuesta ver»).")
	}
	v, err := numero(p.valores["version"], "--version")
	if err != nil {
		return err
	}
	in := map[string]any{"version": v}
	if t := p.valores["titulo"]; t != "" {
		in["title"] = t
	}
	if c := p.valores["cierra"]; c != "" {
		in["close_fixes"] = strings.Split(c, ",")
	}
	if p.marcas["cuando-pase"] {
		return hecho(p, http.MethodPost, ruta+"/auto-merge", nil, in, func(u struct {
			Note string `json:"fixes_note"`
		}) {
			p.di("Quedó pedido: se unirá sola cuando la verificación previa quede en verde.")
			if u.Note != "" {
				p.di("%s", linea(u.Note))
			}
		})
	}
	// Aquí `pending_approval` es un sí o no; cuál es la aprobación lo trae la propuesta.
	type union struct {
		Tx       uint64    `json:"tx"`
		Pending  bool      `json:"pending_approval"`
		Note     string    `json:"fixes_note"`
		Proposal propuesta `json:"proposal"`
	}
	return hecho(p, http.MethodPost, ruta+"/merge", nil, in, func(u union) {
		if u.Pending {
			p.di("No entró todavía: espera la aprobación %s.", linea(u.Proposal.Pending))
		} else {
			p.di("Unida en @%d.", u.Tx)
		}
		if u.Note != "" {
			p.di("%s", linea(u.Note))
		}
	})
}

func (p *peticion) propuestaNoUnir() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta+"/auto-merge", nil, nil, func(x propuesta) { p.di("Propuesta #%d: ya no se unirá sola.", x.Number) })
}

func (p *peticion) propuestaPaso(paso, dicho string) error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/"+paso, nil, nil, func(x propuesta) { p.di("Propuesta #%d %s.", x.Number, dicho) })
}

func (p *peticion) propuestaCerrar() error  { return p.propuestaPaso("close", "cerrada") }
func (p *peticion) propuestaReabrir() error { return p.propuestaPaso("reopen", "reabierta") }

// seUneSola es la marca de una fila que espera para unirse sola; "" si no.
func seUneSola(espera bool) string {
	if espera {
		return "se une sola cuando pase"
	}
	return ""
}

// pendientes son las propuestas de todos los proyectos de quien entró (GET /api/v1/proposals).
func (p *peticion) pendientes() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	ver := p.valores["ver"]
	if ver == "" {
		ver = "pedidas"
	}
	q.Set("ver", ver)
	if v := p.valores["estado"]; v != "" {
		q.Set("state", v)
	}
	type fila struct {
		Org     string `json:"org"`
		Project string `json:"project"`
		Number  int    `json:"number"`
		Title   string `json:"title"`
		Author  string `json:"author"`
		URL     string `json:"url"`
		Waits   bool   `json:"auto_merge_pending"`
	}
	nada := "No hay propuestas que cumplan eso."
	if ver == "pedidas" {
		nada = "Nadie te ha pedido revisar nada."
	}
	return lista(p, "/api/v1/proposals", q, nada, func(f fila) {
		p.di("%s", partes(linea(f.Org)+"/"+linea(f.Project)+" #"+strconv.Itoa(f.Number), linea(f.Title), "de "+linea(f.Author), seUneSola(f.Waits)))
		if f.URL != "" {
			p.di("  %s", linea(f.URL))
		}
	})
}

// sobreLinea pone en el comentario la línea del diff a la que va (--ruta y --linea; --desde abre un rango; --viejo, del lado
// borrado). Que la línea exista lo comprueba el servidor contra el diff.
func (p *peticion) sobreLinea(in map[string]any) error {
	ruta, linea := p.valores["ruta"], p.valores["linea"]
	if ruta == "" && linea == "" && p.valores["desde"] == "" && !p.marcas["viejo"] {
		return nil
	}
	if ruta == "" || linea == "" {
		return uso("Para comentar una línea van --ruta y --linea juntas.")
	}
	if p.valores["hilo"] != "" {
		return uso("Una respuesta (--hilo) ya tiene su línea: quita --ruta y --linea.")
	}
	n, err := numero(linea, "--linea")
	if err != nil {
		return err
	}
	lado := "new"
	if p.marcas["viejo"] {
		lado = "old"
	}
	in["path"], in["line"], in["side"] = ruta, n, lado
	if d := p.valores["desde"]; d != "" {
		m, err := numero(d, "--desde")
		if err != nil {
			return err
		}
		in["start"] = m
	}
	return nil
}
