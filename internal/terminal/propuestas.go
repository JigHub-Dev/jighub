package terminal

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

type propuesta struct {
	// MyReviewed es la última versión que revisó quien pregunta.
	MyReviewed int `json:"my_reviewed_version"`
	// Dropped, al subir una versión: lo que tocaba la anterior y la nueva ya no.
	Dropped []string `json:"dropped"`
	// AlreadyOpen, al abrir: ya estaba abierta y no se abrió otra.
	AlreadyOpen bool   `json:"already_open"`
	Number      int    `json:"number"`
	Title       string `json:"title"`
	HiddenText  bool   `json:"hidden_text"`
	State       string `json:"state"`
	Version     int    `json:"version"`
	BaseTx      uint64 `json:"base_tx"`
	Author      string `json:"author"`
	Files       int    `json:"files"`
	Added       int    `json:"added"`
	Removed     int    `json:"removed"`
	MergedTx    uint64 `json:"merged_tx"`
	Pending     string `json:"pending_approval"`
	Waits       bool   `json:"auto_merge_pending"`
	// Incomplete es lo que el servidor no pudo leer.
	Incomplete []string `json:"incomplete"`
	// Review y Check vienen en las listas; Versions, en el detalle.
	Review    string               `json:"review"`
	Check     string               `json:"check"`
	Versions  []versionDePropuesta `json:"versions"`
	AutoMerge *struct {
		Version     int    `json:"version"`
		RequestedBy string `json:"requested_by"`
	} `json:"auto_merge"`
	URL       string `json:"url"`
	Milestone *struct {
		Title string `json:"title"`
	} `json:"milestone"`
	Chain *struct {
		Below []struct {
			Number int `json:"number"`
		} `json:"below"`
		Above []struct {
			Number int `json:"number"`
		} `json:"above"`
		Status string `json:"status"`
		Failed string `json:"failed"`
	} `json:"chain"`
	AwaitsRunApproval bool `json:"awaits_run_approval"`
	// DependsOn, en el detalle: las que tienen que entrar antes (propuesta_depende.go).
	DependsOn []otraPropuesta `json:"depends_on"`
	Body      string          `json:"body"`
	Visto     string          `json:"text_version"`
	// Source, en el detalle y solo para quien puede leerlo: de qué proyecto salió. NewVersion, solo para quien la propuso.
	Source *struct {
		Project    string `json:"project"`
		Trunk      string `json:"trunk"`
		From       uint64 `json:"from"`
		To         uint64 `json:"to"`
		NewVersion string `json:"new_version_command"`
	} `json:"source"`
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
		Hidden  int    `json:"hidden_lines"`
		Only    bool   `json:"space_only"`
	} `json:"changes"`
	Overlaps []struct {
		Number int      `json:"number"`
		Author string   `json:"author"`
		Files  []string `json:"files"`
	} `json:"overlaps"`
	Checks []struct {
		Name   string `json:"name"`
		State  string `json:"state"`
		Detail string `json:"detail"`
	} `json:"checks"`
	Moved *struct {
		Derived string `json:"derived"`
		Behind  uint64 `json:"behind"`
	} `json:"origin_moved"`
	Fixes []struct {
		Number  int    `json:"number"`
		Project string `json:"project"`
		Title   string `json:"title"`
		Closes  bool   `json:"closes"`
	} `json:"fixes"`
}

func (p *peticion) propuestaLinea(x propuesta) {
	p.di("%s", partes("#"+strconv.Itoa(x.Number), p.enClaraF(x.State), p.tr("versión ")+strconv.Itoa(x.Version), linea(x.Title), arroba(x.Author),
		"+"+strconv.Itoa(x.Added)+" -"+strconv.Itoa(x.Removed), p.marcasDePropuesta(x.Review, x.Check), p.seUneSola(x.Waits)))
	p.loNoLeido(x.Incomplete)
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
	filtros, err := p.calificadores([2]string{"etiqueta", "etiqueta"}, [2]string{"autor", "autor"}, [2]string{"revisor", "revisor"}) // filtros_listas.go
	if err != nil {
		return err
	}
	buscar := p.valores["buscar"]
	if buscar != "" && p.valores["estado"] == "" { // sin esto el servidor deja solo las abiertas y «is:unida» no encontraría nada
		q.Set("state", "all")
	}
	if consulta := strings.TrimSpace(strings.Join(append(filtros, buscar), " ")); consulta != "" {
		q.Set("q", consulta)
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
	if recortado, err := p.recorte(q); err != nil {
		return err
	} else if recortado && pedido == "" {
		return uso("--sin-espacios y --contexto van con --diff RUTA.")
	}
	if p.json() {
		return p.propuestaVerJSON(ruta, q)
	}
	cerrada, otra := false, ""
	err = leer(p, ruta, q, func(x propuesta) {
		cerrada = x.State == "merged" || x.State == "closed"
		p.propuestaLinea(x)
		p.di("Sobre @%d. %s", x.BaseTx, linea(x.URL))
		if o := x.Source; o != nil {
			p.di("Sale de %s (%s) @%d..@%d.", linea(o.Project), linea(cmp.Or(o.Trunk, "principal")), o.From, o.To)
			otra = o.NewVersion
		}
		p.quienEscribe(x.Author, "proposal", x.Number)
		if x.MyReviewed > 0 && x.MyReviewed < x.Version {
			p.di("Revisaste la versión %d. Solo lo que cambió desde entonces: jh propuesta diff %s %d --desde revision", x.MyReviewed, linea(p.args[0]), x.Number)
		}
		if c := x.Chain; c != nil {
			var orden []string
			for _, l := range c.Below {
				orden = append(orden, fmt.Sprintf("#%d", l.Number))
			}
			orden = append(orden, fmt.Sprintf(p.tr("#%d (esta)"), x.Number))
			for _, l := range c.Above {
				orden = append(orden, fmt.Sprintf("#%d", l.Number))
			}
			p.di("Cadena, de abajo arriba: %s.", strings.Join(orden, ", "))
			if c.Status != "" {
				p.di("%s", linea(c.Status))
			}
		}
		for _, d := range x.DependsOn {
			p.di("Depende de #%d (%s): %s", d.Number, p.tr(estadoDeDependencia[d.State]), linea(d.Title))
		}
		if x.MergedTx > 0 {
			p.di("Unida en @%d. Si sigue puesta o ya se deshizo: %s cambio donde %s @%d", x.MergedTx, terminalid.Nombre, linea(p.args[0]), x.MergedTx)
		}
		if x.Pending != "" {
			p.di("Retenida por la aprobación %s.", linea(x.Pending))
		}
		if a := x.AutoMerge; a != nil {
			quien := ""
			if a.RequestedBy != "" {
				quien = p.tr(", pedido por ") + arroba(a.RequestedBy)
			}
			p.di("Unir cuando pase: la versión %d se une sola cuando pase la verificación%s. «propuesta no-unir» lo cancela.", a.Version, quien)
		}
		if x.Milestone != nil {
			p.di("Hito: %s", linea(x.Milestone.Title))
		}
		if len(x.Labels) > 0 {
			var nombres []string
			for _, l := range x.Labels {
				nombres = append(nombres, l.Name)
			}
			p.di("Etiquetas: %s", p.enumera(nombres, ""))
		}
		p.escondido(x.HiddenText)
		p.cuerpo(x.Body)
		p.marcaDeTexto(x.Visto)
		hay := false
		for _, c := range x.Changes {
			p.di("%s", partes(linea(c.Op), linea(c.Path), "+"+strconv.Itoa(c.Added)+" -"+strconv.Itoa(c.Removed)))
			if pedido != "" && c.Path == pedido {
				hay = true
				p.diff(c.Diff)
				if c.Note != "" {
					p.di("  %s", linea(c.Note))
				}
				if n := p.notaEspacios(c.Hidden, c.Only); n != "" {
					p.di("  %s", n)
				}
			}
		}
		if pedido != "" && !hay && !slices.Contains(x.Incomplete, "los cambios") {
			p.di("Esa ruta no está en la propuesta.")
		}
		for _, k := range x.Checks {
			p.di("%s", partes(p.enClaro(k.State), linea(k.Name), linea(k.Detail)))
		}
		p.versionesDePropuesta(x.Versions)
		for _, o := range x.Overlaps {
			archivos := make([]string, 0, len(o.Files))
			for _, f := range o.Files {
				archivos = append(archivos, linea(f))
			}
			p.di("También toca sus archivos la #%d de %s: %s", o.Number, linea(o.Author), p.enumera(archivos, ""))
		}
		if m := x.Moved; m != nil {
			p.di("El original avanzó (faltan %d cambios en la copia) y choca con la propuesta. Para traerlo: jh proyecto por-traer %s", m.Behind, linea(m.Derived))
		}
		for _, f := range x.Fixes {
			puede := p.tr("la puedes cerrar al unir (--cierra)")
			if !f.Closes {
				puede = p.tr("no la puedes cerrar")
			}
			p.di("Pide cerrar %s#%d (%s): %s", linea(f.Project), f.Number, linea(f.Title), puede)
		}
	})
	if err != nil {
		return err
	}
	if err := leer(p, ruta+"/verdicts", nil, func(r revisionPropuesta) { p.revisionDePropuesta(r, cerrada) }); err != nil {
		return err
	}
	if otra != "" {
		p.di(otraVersionDesdeDerivado, linea(otra))
	}
	if !p.marcas["afectados"] {
		return nil
	}
	p.di("\nQuién usa fuera lo que toca:")
	return p.verAfectados(p.afectadosDePropuesta())
}

// afectadosDePropuesta es la consulta de afectados de la propuesta de «propuesta ver <org/proyecto> <número>».
func (p *peticion) afectadosDePropuesta() url.Values {
	return url.Values{"project": {p.args[0]}, "proposal": {strings.TrimPrefix(p.args[1], "#")}}
}

// propuestaVerJSON da la propuesta con su revisión en `review`, en un solo objeto.
func (p *peticion) propuestaVerJSON(ruta string, q url.Values) error {
	const raro = "El servidor contestó algo que no se entiende."
	datos, err := p.api(http.MethodGet, ruta, q, nil)
	if err != nil {
		return err
	}
	revision, err := p.api(http.MethodGet, ruta+"/verdicts", nil, nil)
	if err != nil {
		return err
	}
	var x map[string]json.RawMessage
	if json.Unmarshal(datos, &x) != nil || x == nil {
		return fallo(salidaServidor, raro)
	}
	x["review"] = revision
	if p.marcas["afectados"] {
		if x["impact"], err = p.api(http.MethodGet, rutaAfectados, p.afectadosDePropuesta(), nil); err != nil {
			return err
		}
	}
	if datos, err = json.Marshal(x); err != nil {
		return fallo(salidaServidor, raro)
	}
	if err := escribeJSON(p.e.Salida, p.ocultos, datos); err != nil {
		return fallo(salidaServidor, err.Error())
	}
	return nil
}

type revisionPropuesta struct {
	Required  bool     `json:"required"`
	Approvals int      `json:"approvals"`
	Need      int      `json:"required_approvals"`
	Blocking  []string `json:"blocking"`
	Missing   string   `json:"missing"`
	Verdicts  []struct {
		ID       string `json:"id"`
		Reviewer struct {
			Handle string `json:"handle"`
		} `json:"reviewer"`
		Version int    `json:"version"`
		Verdict string `json:"verdict"`
		Counts  bool   `json:"counts"`
		Why     string `json:"why"`
	} `json:"verdicts"`
}

// revisionDePropuesta enseña los veredictos. En una cerrada el servidor ya no dice cuáles cuentan: solo se listan.
func (p *peticion) revisionDePropuesta(r revisionPropuesta, cerrada bool) {
	if cerrada {
		if len(r.Verdicts) > 0 {
			p.di("Veredictos que tenía:")
			p.veredictos(r)
		}
		return
	}
	var estado []string
	if r.Approvals > 0 {
		estado = append(estado, p.tr("vistos buenos que cuentan: ")+strconv.Itoa(r.Approvals))
	}
	if len(r.Blocking) > 0 {
		var quien []string
		for _, h := range r.Blocking {
			quien = append(quien, arroba(h))
		}
		estado = append(estado, p.tr("cambios pedidos por ")+p.enumera(quien, ""))
	}
	if r.Required {
		if r.Need > 1 {
			estado = append(estado, p.tr("el proyecto pide ")+strconv.Itoa(r.Need)+p.tr(" vistos buenos para unir"))
		} else {
			estado = append(estado, p.tr("el proyecto pide visto bueno para unir"))
		}
	}
	if len(estado) == 0 {
		estado = append(estado, p.tr("sin veredictos que cuenten"))
	}
	p.di("Revisión: %s.", strings.Join(estado, "; "))
	if r.Missing != "" {
		p.di("%s", linea(r.Missing))
	}
	p.veredictos(r)
	if len(r.Blocking) > 0 {
		p.di("Lo que piden: %s propuesta comentarios %s %s", terminalid.Nombre, linea(p.args[0]), linea(strings.TrimPrefix(p.args[1], "#")))
	}
}

func (p *peticion) veredictos(r revisionPropuesta) {
	for _, v := range r.Verdicts {
		dicho := p.tr("pide cambios")
		if v.Verdict == "approve" {
			dicho = p.tr("visto bueno")
		}
		nota := ""
		if !v.Counts && v.Why != "" {
			nota = p.tr("no cuenta: ") + linea(v.Why)
		}
		p.di("%s", partes(arroba(v.Reviewer.Handle), dicho, p.tr("versión ")+strconv.Itoa(v.Version), nota, p.tr("veredicto ")+linea(v.ID)))
	}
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
		estado = p.tr("resuelto")
	}
	p.di("\n%s", partes(p.tr("Hilo ")+linea(h.ID), estado))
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
	pintar := p.hilo
	if strings.Contains(ruta, "/proposals/") {
		// Al volver a revisar, los números de línea de un hilo son los de la versión en que se escribió.
		pintar = func(h hilo) {
			p.hilo(h)
			if len(h.Comments) > 0 {
				if a := h.Comments[0].Anchor; a != nil && a.Tx > 0 {
					p.di("  (línea de la versión %d)", a.Tx)
				}
			}
		}
	}
	return lista(p, ruta+"/comments", q, "No hay comentarios.", pintar)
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
	return hecho(p, http.MethodPost, ruta+"/comments", nil, in, func(c publicado) {
		p.di("%s", c.diciendo(p.valores["hilo"], p.tr))
		if c.URL == "" {
			return
		}
		p.di("%s", linea(c.URL))
		de := "cambio"
		if strings.Contains(ruta, "/proposals/") {
			de = "propuesta"
		}
		p.di("Para cerrar el hilo: %s %s hilo resolver %s %s %s", terminalid.Nombre, de, linea(p.args[0]), linea(p.args[1]), linea(cmp.Or(p.valores["hilo"], c.ID)))
		if id := c.escrito(p.valores["hilo"]); id != "" {
			p.paraDeshacer(de+" comentario borrar", p.args[0], p.args[1], id)
		}
	})
}

// publicado es lo que contesta la API al comentar: el comentario, o (en un @N) el hilo entero con su id.
type publicado struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	Comments []struct {
		ID string `json:"id"`
	} `json:"comments"`
}

// escrito es el comentario recién escrito; vacío si la API solo dijo el hilo.
func (c publicado) escrito(respondido string) string {
	if n := len(c.Comments); n > 0 {
		return c.Comments[n-1].ID
	}
	if c.ID == respondido {
		return ""
	}
	return c.ID
}

// dicho lleva lo que piden las órdenes siguientes: el comentario («comentario editar») y el hilo («hilo resolver», --hilo).
// respondido es el hilo al que se contestó.
func (c publicado) dicho(respondido string) string {
	return c.diciendo(respondido, func(s string) string { return s })
}

// diciendo es dicho en el idioma que dé tr.
func (c publicado) diciendo(respondido string, tr func(string) string) string {
	hilo, comentario := respondido, c.ID
	if hilo == "" {
		hilo = c.ID
	}
	if n := len(c.Comments); n > 0 {
		comentario = c.Comments[n-1].ID
	} else if comentario == respondido {
		comentario = ""
	}
	var ids []string
	if comentario != "" {
		ids = append(ids, tr("comentario ")+linea(comentario))
	}
	if hilo != "" {
		ids = append(ids, tr("hilo ")+linea(hilo))
	}
	if len(ids) == 0 {
		return tr("Comentario publicado.")
	}
	return tr("Comentario publicado (") + strings.Join(ids, ", ") + ")."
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

// propuestaRevisar deja, retira o descarta un veredicto de una propuesta.
func (p *peticion) propuestaRevisar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	var elegidos []string
	for _, m := range []struct{ marca, veredicto string }{{"visto-bueno", "approve"}, {"pide-cambios", "request_changes"}, {"comentar", "comment"}, {"retirar", ""}} {
		if p.marcas[m.marca] {
			elegidos = append(elegidos, m.veredicto)
		}
	}
	if id := p.valores["descartar"]; id != "" {
		if len(elegidos) != 0 || p.valores["version"] != "" {
			return uso("--descartar va solo con --motivo.")
		}
		motivo := p.valores["motivo"]
		if strings.TrimSpace(motivo) == "" {
			return uso("Falta --motivo: por qué lo descartas (se ve en la conversación).")
		}
		return hecho(p, http.MethodPost, ruta+"/verdicts/"+url.PathEscape(id)+"/dismiss", nil, map[string]any{"reason": motivo},
			func(struct{}) { p.di("Veredicto descartado.") })
	}
	if p.valores["motivo"] != "" {
		return uso("--motivo va con --descartar.")
	}
	if len(elegidos) != 1 {
		return uso("Elige una: --visto-bueno, --pide-cambios, --comentar, --retirar o --descartar. Las tres primeras van con --version V.")
	}
	if elegidos[0] == "" {
		return hecho(p, http.MethodDelete, ruta+"/verdicts", nil, nil, func(struct{}) { p.di("Veredicto retirado.") })
	}
	if p.valores["version"] == "" {
		return uso("Falta --version: la versión que revisaste (la ves con «propuesta ver»).")
	}
	v, err := numero(p.valores["version"], "--version")
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", elegidos[0] != "approve" && p.valores["comentarios-de"] == "")
	if err != nil {
		return err
	}
	in := map[string]any{"version": v, "verdict": elegidos[0], "body": texto}
	if ruta := p.valores["comentarios-de"]; ruta != "" {
		crudo, err := p.leerArchivo(ruta, maxTexto)
		if err != nil {
			return err
		}
		var comentarios []struct {
			Path  string `json:"path"`
			Line  int    `json:"line,omitempty"`
			Side  string `json:"side,omitempty"`
			Start int    `json:"start,omitempty"`
			Body  string `json:"body"`
		}
		if err := json.Unmarshal([]byte(crudo), &comentarios); err != nil {
			return uso(`--comentarios-de es un JSON como [{"path":"a.go","line":3,"body":"..."}].`)
		}
		in["comments"] = comentarios
	}
	return hecho(p, http.MethodPost, ruta+"/verdicts", nil, in, func(x struct {
		Verdict string `json:"verdict"`
		Version int    `json:"version"`
		Counts  bool   `json:"counts"`
		Why     string `json:"why"`
	}) {
		dicho := p.tr("Comentario publicado")
		switch x.Verdict {
		case "approve":
			dicho = p.tr("Visto bueno dado")
		case "request_changes":
			dicho = p.tr("Cambios pedidos")
		}
		p.di("%s en la versión %d.", dicho, x.Version)
		if x.Verdict != "comment" && !x.Counts && x.Why != "" {
			p.di("No cuenta para unir: %s.", linea(x.Why))
		}
		p.paraDeshacer("propuesta revisar", p.args[0], p.args[1], "--retirar")
	})
}

// parche lee --base y --parche, que van juntos: el parche se hizo sobre ese cambio.
func (p *peticion) parche() (uint64, string, error) {
	if p.valores["base"] == "" || p.valores["parche"] == "" {
		return 0, "", uso("Falta --carpeta RUTA, o --base @N (el cambio sobre el que trabajaste) con --poner RUTA o --parche ARCHIVO.")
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

// contenido pone en `in` lo que se propone: los archivos de una carpeta de jig, los que se nombran con --poner y --borrar, o un
// parche con su @N.
func (p *peticion) contenido(proyecto string, in map[string]any) error {
	if p.valores["poner"] != "" || p.valores["borrar"] != "" {
		return p.contenidoNombrado(in)
	}
	if dir, hay := p.valores["carpeta"]; hay {
		if dir == "" || p.valores["base"] != "" || p.valores["parche"] != "" {
			return uso("--carpeta lleva la ruta de la carpeta y va sin --base ni --parche.")
		}
		tx, archivos, err := p.deCarpeta(proyecto)
		if err != nil {
			if strings.Contains(err.Error(), "no es una carpeta de trabajo de jig") {
				return fallo(salidaOtro, err.Error()+"\nSin carpeta de jig: --base @N (el que dijo «"+terminalid.Nombre+" proyecto descargar») con --poner RUTA.")
			}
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

// contenidoNombrado propone archivos locales uno a uno, como «escribir»: sin carpeta de jig ni parche.
func (p *peticion) contenidoNombrado(in map[string]any) error {
	if _, hay := p.valores["carpeta"]; hay || p.valores["parche"] != "" || p.valores["base"] == "" {
		return uso("--poner y --borrar van con --base @N (el cambio en el que leíste los archivos) y sin --carpeta ni --parche.")
	}
	tx, err := numero(strings.TrimPrefix(p.valores["base"], "@"), "--base")
	if err != nil {
		return err
	}
	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	archivos, err := p.archivosDeEscribir([]string{s.Token, s.Refresco})
	if err != nil {
		return err
	}
	envio := make([]envioArchivo, len(archivos))
	for i, a := range archivos {
		envio[i] = envioArchivo(a)
		que := p.tr("sube")
		if a.Delete {
			que = p.tr("borra")
		}
		fmt.Fprintf(p.err, "%s %s\n", que, linea(a.Path)) // se dice qué sale de la máquina
	}
	in["base_tx"], in["files"] = tx, envio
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
	if v := p.valores["sobre"]; v != "" {
		n, err := numero(strings.TrimPrefix(v, "#"), "--sobre")
		if err != nil {
			return err
		}
		in["on"] = n
	}
	if err := p.contenido(base, in); err != nil {
		return err
	}
	if v := comas(p.valores["permitir-secretos"]); len(v) > 0 {
		in["allow_secrets"] = v
	}
	datos, err := p.api(http.MethodPost, base+"/proposals", nil, in)
	if err != nil {
		return conDetalle(err)
	}
	if err := pintarRespuesta(p, datos, func(x propuesta) {
		if x.AlreadyOpen {
			p.di("Ya estaba abierta la propuesta #%d, versión %d, con esto mismo: no se abrió otra. %s", x.Number, x.Version, linea(x.URL))
			p.sigueMiPropuesta(linea(p.args[0]), x.Number)
			return
		}
		p.di("Abierta la propuesta #%d, versión %d: %s", x.Number, x.Version, linea(x.URL))
		proyecto := linea(p.args[0])
		p.sigueMiPropuesta(proyecto, x.Number)
		p.di("Otra versión: %s propuesta version %s %d --de %d, con el cambio entero.", terminalid.Nombre, proyecto, x.Number, x.Version)
		p.paraDeshacer("propuesta cerrar", proyecto, strconv.Itoa(x.Number))
	}); err != nil {
		return err
	}
	return p.completarPropuesta(base, datos) // propuesta_al_abrir.go
}

// otraVersionDesdeDerivado dice a quien propuso desde un derivado la orden con la que sube otra versión.
const otraVersionDesdeDerivado = "Para subir otra versión, con lo corregido ya en tu derivado («jig land»):\n  %s"

// sigueMiPropuesta dice cómo mirar la revisión y los checks de una propuesta recién subida.
func (p *peticion) sigueMiPropuesta(proyecto string, n int) {
	p.di("Síguela: %s propuesta falta %s %d (revisión y checks) o %s esperar propuesta %s %d.", terminalid.Nombre, proyecto, n, terminalid.Nombre, proyecto, n)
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
	if v := comas(p.valores["permitir-secretos"]); len(v) > 0 {
		in["allow_secrets"] = v
	}
	if p.marcas["mantener"] {
		if p.valores["poner"] == "" && p.valores["borrar"] == "" {
			return uso("--mantener va con --poner o --borrar: nombra lo que cambias.")
		}
		in["keep_rest"] = true
	}
	err = hecho(p, http.MethodPost, ruta+"/versions", nil, in, func(x propuesta) {
		p.di("Subida la versión %d de la propuesta #%d.", x.Version, x.Number)
		p.sigueMiPropuesta(linea(p.args[0]), x.Number)
		p.yaNoToca(x)
	})
	if err != nil {
		return conDetalle(err)
	}
	return nil
}

// yaNoToca avisa de lo que la versión nueva dejó fuera: cada una es el cambio entero, no un añadido a la anterior.
func (p *peticion) yaNoToca(x propuesta) {
	if len(x.Dropped) == 0 {
		return
	}
	p.di("Ya no toca estos archivos de la versión anterior: %s", p.enumera(x.Dropped, ""))
	p.di("Si no era a propósito, sube otra con --de %d y el cambio entero.", x.Version)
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
	if m := p.valores["motivo"]; m != "" {
		if p.marcas["cuando-pase"] {
			return uso("--motivo no va con --cuando-pase: con cambios pedidos no se une sola.")
		}
		in["override_reason"] = m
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
		Next     string    `json:"next"`
		Proposal propuesta `json:"proposal"`
		Warnings []string  `json:"warnings"`
	}
	return hecho(p, http.MethodPost, ruta+"/merge", nil, in, func(u union) {
		if u.Pending {
			p.di("No entró todavía: espera la aprobación %s.", linea(u.Proposal.Pending))
			if u.Next != "" {
				p.di("%s", linea(u.Next))
			}
		} else {
			p.di("Unida en @%d.", u.Tx)
		}
		for _, w := range u.Warnings {
			p.di("Aviso: %s", linea(w))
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
	return p.conComentario(ruta, func() error { // con_comentario.go; las órdenes sin --texto no comentan
		return hecho(p, http.MethodPost, ruta+"/"+paso, nil, nil, func(x propuesta) { p.di("Propuesta #%d %s.", x.Number, dicho) })
	})
}

func (p *peticion) propuestaCerrar() error {
	if !p.marcas["spam"] {
		return p.propuestaPaso("close", "cerrada")
	}
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.conComentario(ruta, func() error {
		return hecho(p, http.MethodPost, ruta+"/close", nil, map[string]any{"spam": true}, func(x propuesta) { p.di("Propuesta #%d cerrada como spam.", x.Number) })
	})
}
func (p *peticion) propuestaReabrir() error { return p.propuestaPaso("reopen", "reabierta") }

// propuestaAprobarPruebas es «Aprobar correr las pruebas» (POST …/proposals/{n}/approve-run): solo una persona.
func (p *peticion) propuestaAprobarPruebas() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	if p.valores["version"] == "" {
		return uso("Falta --version: la versión cuyos cambios miraste (la ves con «propuesta ver»).")
	}
	v, err := numero(p.valores["version"], "--version")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/approve-run", nil, map[string]any{"version": v}, func(x propuesta) {
		p.di("Aprobadas las pruebas de la versión %d de #%d. Se prueban en cuanto entre en su tronco.", x.Version, x.Number)
	})
}

// propuestaDeshacer abre otra propuesta que deshace una ya unida (POST …/proposals/{n}/revert); no entra nada hasta revisarla.
func (p *peticion) propuestaDeshacer() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"reason": strings.TrimSpace(p.valores["motivo"])}
	return hecho(p, http.MethodPost, ruta+"/revert", nil, cuerpo, func(x propuesta) {
		p.di("Se abrió la propuesta #%d, que deshace la anterior. No entra nada hasta que se revise y se una.", x.Number)
		if x.URL != "" {
			p.di("%s", linea(x.URL))
			p.di("Síguela: %s esperar propuesta %s %d", terminalid.Nombre, linea(p.args[0]), x.Number)
		}
	})
}

// seUneSola es la marca de una fila que espera para unirse sola; "" si no.
func (p *peticion) seUneSola(espera bool) string {
	if espera {
		return p.tr("se une sola cuando pase")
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
		Review  string `json:"review"`
		Check   string `json:"check"`
	}
	nada := "No hay propuestas que cumplan eso."
	if ver == "pedidas" {
		nada = p.tr("Nadie te ha pedido revisar nada.")
	}
	return lista(p, "/api/v1/proposals", q, nada, func(f fila) {
		p.di("%s", partes(linea(f.Org)+"/"+linea(f.Project)+" #"+strconv.Itoa(f.Number), linea(f.Title), p.tr("de ")+linea(f.Author), p.marcasDePropuesta(f.Review, f.Check), p.seUneSola(f.Waits)))
		if f.URL != "" {
			p.di("  %s", linea(f.URL))
		}
	})
}

// sobreLinea pone en el comentario a qué va: un archivo entero (--ruta sola) o una línea del diff (--ruta y --linea; --desde
// abre un rango; --viejo, del lado borrado). Que el archivo y la línea existan lo comprueba el servidor contra el diff.
func (p *peticion) sobreLinea(in map[string]any) error {
	ruta, linea := p.valores["ruta"], p.valores["linea"]
	if ruta == "" && linea == "" && p.valores["desde"] == "" && !p.marcas["viejo"] {
		return nil
	}
	if ruta == "" || linea == "" && (p.valores["desde"] != "" || p.marcas["viejo"]) {
		return uso("Para comentar una línea van --ruta y --linea juntas. --ruta sola comenta el archivo entero.")
	}
	if p.valores["hilo"] != "" {
		return uso("Una respuesta (--hilo) ya tiene su sitio: quita --ruta y --linea.")
	}
	if linea == "" {
		in["path"] = ruta
		return nil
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
