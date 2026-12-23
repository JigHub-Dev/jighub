package terminal

// Las discusiones: listarlas, leerlas, abrirlas, responder, editar, cerrar, reabrir y marcar la respuesta. Quién puede lo
// decide el servidor. Cambiar de categoría y convertir son de quien mantiene el proyecto. Votar y las encuestas, en encuestas.go;
// reportar y moderar se hacen en la web.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

func ordenesDiscusiones() []orden {
	return []orden{
		{ruta: "discusiones", args: "<org/proyecto>", opts: "[--categoria C] [--estado abierta|cerrada] [--buscar Q] [--etiqueta L] [--autor U] [--sin-responder|--respondidas] [--orden actividad|votos] " + optPagina, n: 1,
			valores: append([]string{"categoria", "estado", "buscar", "etiqueta", "autor", "orden"}, paginadas...), marcas: []string{"sin-responder", "respondidas"}, hacer: (*peticion).discusiones,
			ayuda: "Las discusiones de un proyecto, las fijadas primero. --sin-responder: las preguntas abiertas que esperan respuesta."},
		{ruta: "discusion buscar", opts: "[--buscar Q] [--estado abierta|cerrada] [--autor U] [--organizacion O] [--tipo general|pregunta|anuncio|encuesta] [--sin-responder|--respondidas] " + optPagina, n: 0,
			valores: append([]string{"buscar", "estado", "autor", "organizacion", "tipo"}, paginadas...), marcas: []string{"sin-responder", "respondidas"}, hacer: (*peticion).buscarDiscusiones,
			ayuda: "Las discusiones de todos tus proyectos. --organizacion: las de una; --tipo anuncio: sus anuncios; --sin-responder: las preguntas abiertas que esperan respuesta.\n--buscar admite filtros: autor:, etiqueta:, categoria:, is:cerrada, respuesta:agente|persona, creado:, actualizado:, orden:votos…"},
		// Las de «categorias …» van antes que «discusion categorias»: gana la primera orden que coincide.
		{ruta: "discusion categorias crear", args: "<org/proyecto>", opts: "--nombre N --tipo general|pregunta|anuncio|encuesta [--descripcion D]", n: 1,
			valores: []string{"nombre", "tipo", "descripcion"}, hacer: (*peticion).categoriaCrear, ayuda: "Crea una categoría. Solo quien mantiene el proyecto."},
		{ruta: "discusion categorias editar", args: "<org/proyecto> <categoría>", opts: "[--nombre N] [--descripcion D]", n: 2,
			valores: []string{"nombre", "descripcion"}, hacer: (*peticion).categoriaEditar, ayuda: "Cambia el nombre o la descripción. Solo quien mantiene el proyecto."},
		{ruta: "discusion categorias subir", args: "<org/proyecto> <categoría>", n: 2, hacer: (*peticion).categoriaSubir, ayuda: "Sube una categoría en la lista."},
		{ruta: "discusion categorias bajar", args: "<org/proyecto> <categoría>", n: 2, hacer: (*peticion).categoriaBajar, ayuda: "Baja una categoría en la lista."},
		{ruta: "discusion categorias archivar", args: "<org/proyecto> <categoría>", n: 2, hacer: (*peticion).categoriaArchivar, ayuda: "Archiva una categoría: no admite discusiones nuevas."},
		{ruta: "discusion categorias restaurar", args: "<org/proyecto> <categoría>", n: 2, hacer: (*peticion).categoriaRestaurar, ayuda: "Devuelve una categoría archivada."},
		{ruta: "discusion categorias borrar", args: "<org/proyecto> <categoría>", n: 2, hacer: (*peticion).categoriaBorrar, ayuda: "Borra una categoría que no es de origen y no tiene discusiones."},
		{ruta: "discusion categorias", args: "<org/proyecto>", opts: "[--archivadas] " + optPagina, n: 1, valores: paginadas, marcas: []string{"archivadas"}, hacer: (*peticion).discusionCategorias, ayuda: "Las categorías: lo que piden «discusion abrir», «categoria» e «issue convertir»."},
		{ruta: "discusion votar", args: "<org/proyecto> <número>", opts: "[--quitar]", n: 2, marcas: []string{"quitar"}, hacer: (*peticion).discusionVotar,
			ayuda: "Vota a favor de una discusión, o quita tu voto con --quitar. Solo votan personas."},
		{ruta: "discusion encuesta", args: "<org/proyecto> <número>", opts: "[--votar N[,M]|--quitar|--cerrar|--reabrir]", n: 2, valores: []string{"votar"},
			marcas: []string{"quitar", "cerrar", "reabrir"}, hacer: (*peticion).discusionEncuesta,
			ayuda: "Sin opciones, los resultados de la encuesta. --votar N: tu voto en la opción N (solo personas; 1,3 en una de varias respuestas); --cerrar y --reabrir son de\nquien mantiene el proyecto."},
		{ruta: "discusion ver", args: "<org/proyecto> <número>", opts: optPagina, n: 2, valores: paginadas, hacer: (*peticion).discusionVer, ayuda: "Una discusión con sus respuestas."},
		{ruta: "discusion abrir", args: "<org/proyecto>", opts: "--categoria C --titulo T (" + optTexto + ") [--opciones A,B] [--cierra FECHA] [--varias]", n: 1, marcas: []string{"varias"},
			valores: append([]string{"categoria", "titulo", "opciones", "cierra"}, conTexto...), hacer: (*peticion).discusionAbrir,
			ayuda: "Abre una discusión (una pregunta o una idea; para un fallo, «issue abrir»). --categoria es una de «discusion categorias»; mira\nantes «discusiones --buscar» por si ya se preguntó, y «discusion plantilla» por si la categoría pide un texto. --opciones son las de una encuesta y --cierra, opcional, su último\ndía para votar (AAAA-MM-DD, UTC). Con --varias, cada persona puede elegir más de una."},
		{ruta: "discusion responder", args: "<org/proyecto> <número>", opts: optTexto + " [--hilo ID]", n: 2, valores: append([]string{"hilo"}, conTexto...), hacer: (*peticion).discusionResponder,
			ayuda: "Responde en una discusión. Para enlazar líneas, escribe /org/proyecto/archivo/ruta#L3-L9: queda fijado al @N de ahora.\n--hilo es el id de un comentario sin ↳ en «discusion ver»."},
		{ruta: "discusion comentario ver", args: "<org/proyecto> <número> <id>", n: 3, hacer: (*peticion).discusionComentarioVer,
			ayuda: "El texto de un comentario y su marca, la que pide --visto en «discusion comentario editar»."},
		{ruta: "discusion comentario editar", args: "<org/proyecto> <número> <id>", opts: "[--visto M] " + optTexto, n: 3, valores: append([]string{"visto"}, conTexto...), hacer: (*peticion).discusionComentarioEditar,
			ayuda: "Cambia el texto de una respuesta tuya. El id lo enseña «discusion ver»."},
		{ruta: "discusion editar", args: "<org/proyecto> <número>", opts: "--visto M [--titulo T] [" + optTexto + "]", n: 2, valores: append([]string{"visto", "titulo"}, conTexto...), hacer: (*peticion).discusionEditar,
			ayuda: "Cambia el título o el texto de una discusión tuya. --visto es la marca que enseña «discusion ver»."},
		{ruta: "discusion cerrar", args: "<org/proyecto> <número>", opts: "[--motivo resolved|outdated|duplicate] [--duplicada-de N]", n: 2, valores: []string{"motivo", "duplicada-de"}, hacer: (*peticion).discusionCerrar,
			ayuda: "Cierra una discusión tuya."},
		{ruta: "discusion reabrir", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).discusionReabrir, ayuda: "Reabre una discusión."},
		ordenDiscusionFijar, // discusiones_fijar.go
		ordenDiscusionDesfijar,
		ordenDiscusionTrasladar,   // discusiones_trasladar.go
		ordenDiscusionPlantilla,   // discusiones_plantilla.go
		ordenDiscusionImportar,    // discusiones_importar.go
		ordenDiscusionInactividad, // inactivas.go
		{ruta: "discusion respuesta", args: "<org/proyecto> <número> <id>", n: 3, hacer: (*peticion).discusionRespuesta, ayuda: "Marca qué comentario responde tu pregunta (uno directo, no dentro de un hilo)."},
		{ruta: "discusion quitar-respuesta", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).discusionQuitarRespuesta, ayuda: "Quita la respuesta marcada."},
		{ruta: "discusion etiquetas", args: "<org/proyecto> <número>", opts: optLista, n: 2, valores: enLista, hacer: (*peticion).discusionEtiquetas,
			ayuda: "Pone y quita etiquetas, separadas por comas. Pide el permiso de etiquetar issues."},
		{ruta: "discusion seguir", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).discusionSeguir, ayuda: "Sigue una discusión."},
		{ruta: "discusion silenciar", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).discusionSilenciar, ayuda: "Deja de avisarte de una discusión."},
		{ruta: "discusion categoria", args: "<org/proyecto> <número> <categoría>", n: 3, hacer: (*peticion).discusionCategoria,
			ayuda: "Cambia la categoría. Solo quien mantiene el proyecto."},
		{ruta: "discusion convertir", args: "<org/proyecto> <número>", opts: "[--titulo T]", n: 2, valores: []string{"titulo"}, hacer: (*peticion).discusionConvertir,
			ayuda: "Convierte una discusión en issue y la cierra. Solo quien mantiene el proyecto."},
		{ruta: "issue convertir", args: "<org/proyecto> <número>", opts: "--categoria C", n: 2, valores: []string{"categoria"}, hacer: (*peticion).issueConvertir,
			ayuda: "Convierte un issue en discusión y lo cierra. Solo quien mantiene el proyecto."},
	}
}

type discusionJSON struct {
	Number     int           `json:"number"`
	Title      string        `json:"title"`
	Category   string        `json:"category"`
	State      string        `json:"state"`
	Reason     string        `json:"state_reason"`
	Original   int           `json:"duplicate_of"`
	Locked     bool          `json:"locked"`
	Author     quienEsJSON   `json:"author"`
	Votes      int           `json:"votes"`
	URL        string        `json:"url"`
	CreatedAt  time.Time     `json:"created_at"`
	Visto      string        `json:"text_version"`
	Body       string        `json:"body"`
	HiddenText bool          `json:"hidden_text"`
	Answer     string        `json:"answer_comment_id"`
	Answered   *bool         `json:"answered"`
	Snippet    string        `json:"snippet"`
	Thread     []comentario  `json:"thread"`
	Why        []string      `json:"why_notified"`
	Next       string        `json:"thread_next_cursor"`
	Poll       *encuestaJSON `json:"poll"`
	Pinned     bool          `json:"pinned"`
	MovedTo    *llevadaJSON  `json:"moved_to"`
}

func (p *peticion) discusionLinea(d discusionJSON) {
	estado := enClaraF(d.State)
	switch {
	case d.Original > 0:
		estado += " (" + enClaraF(d.Reason) + " de " + strconv.Itoa(d.Original) + ")"
	case d.Reason != "":
		estado += " (" + enClaraF(d.Reason) + ")"
	}
	respuesta := ""
	switch {
	case d.Answered == nil:
	case *d.Answered:
		respuesta = "respondida"
	default:
		respuesta = "sin responder"
	}
	fijada := ""
	if d.Pinned {
		fijada = "fijada"
	}
	p.di("%s", partes("#"+strconv.Itoa(d.Number), fijada, linea(d.Category), estado, respuesta, linea(d.Title), arroba(d.Author.Handle), strconv.Itoa(d.Votes)+" votos"))
	if d.Snippet != "" {
		p.di("    %s", linea(d.Snippet))
	}
	if m := d.MovedTo; m != nil {
		p.di("    Trasladada a %s #%d", linea(m.Project), m.Number)
	}
}

// discusionRuta es /projects/o/p/discussions/n.
func (p *peticion) discusionRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	n, err := p.numeroArg(1)
	return base + "/discussions/" + n, err
}

func (p *peticion) discusiones() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	for opcion, campo := range map[string]string{"categoria": "category", "estado": "state", "buscar": "q", "etiqueta": "label", "autor": "author"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	switch p.valores["orden"] {
	case "", "actividad":
	case "votos":
		q.Set("sort", "votes")
	default:
		return uso("--orden es actividad o votos.")
	}
	switch {
	case p.marcas["sin-responder"] && p.marcas["respondidas"]:
		return uso("Elige --sin-responder o --respondidas.")
	case p.marcas["sin-responder"]:
		q.Set("answered", "false")
		if p.valores["estado"] == "" {
			q.Set("state", "abierta")
		}
	case p.marcas["respondidas"]:
		q.Set("answered", "true")
	}
	return lista(p, base+"/discussions", q, "No hay discusiones que cumplan eso.", p.discusionLinea)
}

func (p *peticion) discusionCategorias() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	type categoria struct {
		Slug        string `json:"slug"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Kind        string `json:"kind"`
		Archived    bool   `json:"archived"`
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if !q.Has("limit") {
		q.Set("limit", "100")
	}
	if p.marcas["archivadas"] {
		q.Set("archived", "true")
	}
	return lista(p, base+"/discussion-categories", q, "No hay categorías.", func(c categoria) {
		estado := ""
		if c.Archived {
			estado = "archivada"
		}
		p.di("%s", partes(linea(c.Slug), linea(c.Name), linea(c.Kind), estado, linea(c.Description)))
	})
}

func (p *peticion) categoriaCrear() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	in := map[string]any{}
	p.dados(in, [2]string{"nombre", "name"}, [2]string{"tipo", "kind"}, [2]string{"descripcion", "description"})
	if in["name"] == nil || in["kind"] == nil {
		return uso("Faltan --nombre y --tipo.")
	}
	return hecho(p, http.MethodPost, base+"/discussion-categories", nil, in, func(c struct {
		Slug string `json:"slug"`
	}) {
		p.di("Creada la categoría %s.", linea(c.Slug))
	})
}

// categoriaCon aplica un cambio a la categoría del segundo argumento.
func (p *peticion) categoriaCon(metodo string, cuerpo any) error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	slug, err := p.idArg(1)
	if err != nil {
		return err
	}
	return hecho(p, metodo, base+"/discussion-categories/"+slug, nil, cuerpo, func(struct{}) { p.di("Hecho.") })
}

func (p *peticion) categoriaEditar() error {
	in := map[string]any{}
	p.dados(in, [2]string{"nombre", "name"}, [2]string{"descripcion", "description"})
	if len(in) == 0 {
		return uso("Falta --nombre o --descripcion.")
	}
	return p.categoriaCon(http.MethodPatch, in)
}

func (p *peticion) categoriaSubir() error {
	return p.categoriaCon(http.MethodPatch, map[string]any{"move": "up"})
}

func (p *peticion) categoriaBajar() error {
	return p.categoriaCon(http.MethodPatch, map[string]any{"move": "down"})
}

func (p *peticion) categoriaArchivar() error {
	return p.categoriaCon(http.MethodPatch, map[string]any{"archived": true})
}

func (p *peticion) categoriaRestaurar() error {
	return p.categoriaCon(http.MethodPatch, map[string]any{"archived": false})
}

func (p *peticion) categoriaBorrar() error { return p.categoriaCon(http.MethodDelete, nil) }

func (p *peticion) discusionVer() error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return leer(p, ruta, q, func(d discusionJSON) {
		p.discusionLinea(d)
		if d.Locked {
			p.di("Está bloqueada: no admite respuestas.")
		}
		p.di("%s", linea(d.URL))
		for _, motivo := range d.Why {
			p.di("%s", linea(motivo))
		}
		p.escondido(d.HiddenText)
		p.cuerpo(d.Body)
		p.encuesta(d.Poll)
		p.marcaDeTexto(d.Visto)
		if d.Answer != "" {
			p.di("Respuesta marcada: id %s", linea(d.Answer))
		}
		for _, c := range d.Thread {
			if d.Answer != "" && c.ID == d.Answer {
				p.di("\nRespuesta marcada:")
			}
			p.comentario(c)
		}
		if d.Next != "" {
			p.di("\nHay más comentarios: --cursor %s", linea(d.Next))
		}
		if !d.Locked {
			p.di("\nPara responder: %s discusion responder %s %s --texto T (dentro de un hilo, --hilo con el id de un comentario sin ↳).", terminalid.Nombre, linea(p.args[0]), linea(p.args[1]))
			if d.Answered != nil {
				p.di("La respuesta la marca quien preguntó o quien modera («discusion respuesta», un comentario sin ↳); si no eres ninguno, basta con responder.")
			}
		}
	})
}

func (p *peticion) discusionAbrir() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if p.valores["categoria"] == "" || p.valores["titulo"] == "" {
		return uso("Faltan --categoria y --titulo. Las categorías las dice «discusion categorias " + linea(p.args[0]) + "».")
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	in := map[string]any{"category": p.valores["categoria"], "title": p.valores["titulo"], "body": texto}
	if v := p.valores["opciones"]; v != "" {
		in["poll_options"] = strings.Split(v, ",")
	}
	if v := p.valores["cierra"]; v != "" {
		in["poll_closes_at"] = v
	}
	if p.marcas["varias"] {
		in["poll_multiple"] = true
	}
	return hecho(p, http.MethodPost, base+"/discussions", nil, in, func(d discusionJSON) {
		p.di("Abierta la discusión #%d: %s", d.Number, linea(d.URL))
		p.di("Para aguardar la respuesta: %s esperar discusion %s %d.", terminalid.Nombre, linea(p.args[0]), d.Number)
		p.paraDeshacer("discusion cerrar", p.args[0], strconv.Itoa(d.Number))
	})
}

func (p *peticion) discusionResponder() error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	in := map[string]string{"body": texto}
	if h := p.valores["hilo"]; h != "" {
		in["thread_id"] = h
	}
	return hecho(p, http.MethodPost, ruta+"/comments", nil, in, func(c comentario) {
		p.di("Respuesta publicada: id %s", linea(c.ID))
		if c.URL != "" {
			p.di("%s", linea(c.URL))
			p.di("Para ver las respuestas: %s esperar discusion %s %s", terminalid.Nombre, linea(p.args[0]), linea(p.args[1]))
			p.paraDeshacer("discusion comentario borrar", p.args[0], p.args[1], c.ID)
		}
	})
}

func (p *peticion) discusionComentarioVer() error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	return p.verComentario(ruta)
}

func (p *peticion) discusionComentarioEditar() error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	return p.editarComentario(ruta, "discusion comentario ver")
}

// discusionCambio manda un PATCH de la discusión y dice cómo quedó.
func (p *peticion) discusionCambio(in map[string]any) error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, p.discusionLinea)
}

func (p *peticion) discusionEditar() error {
	in, err := p.cambioDeTexto()
	if err != nil {
		return err
	}
	return p.discusionCambio(in)
}

func (p *peticion) discusionCerrar() error {
	in := map[string]any{"state": "cerrada"}
	switch m := p.valores["motivo"]; m {
	case "":
	case "resolved", "outdated", "duplicate":
		in["state_reason"] = m
	default:
		return uso("--motivo es resolved, outdated o duplicate.")
	}
	if v := p.valores["duplicada-de"]; v != "" {
		n, err := numero(v, "--duplicada-de")
		if err != nil {
			return err
		}
		in["state_reason"], in["duplicate_of"] = "duplicate", n
	}
	return p.discusionCambio(in)
}

func (p *peticion) discusionReabrir() error {
	return p.discusionCambio(map[string]any{"state": "abierta"})
}

func (p *peticion) discusionRespuesta() error {
	id, err := p.idArg(2)
	if err != nil {
		return err
	}
	return p.discusionCambio(map[string]any{"answer_comment_id": id})
}

func (p *peticion) discusionQuitarRespuesta() error {
	return p.discusionCambio(map[string]any{"answer_comment_id": ""})
}

func (p *peticion) discusionCategoria() error {
	slug, err := p.idArg(2)
	if err != nil {
		return err
	}
	return p.discusionCambio(map[string]any{"category": slug})
}

func (p *peticion) discusionEtiquetas() error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	poner, quitar, err := p.ponerQuitar()
	if err != nil {
		return err
	}
	for _, paso := range []struct {
		metodo  string
		nombres []string
	}{{http.MethodDelete, quitar}, {http.MethodPut, poner}} {
		for _, n := range paso.nombres {
			if _, err := p.api(paso.metodo, ruta+"/labels/"+url.PathEscape(n), nil, nil); err != nil {
				return err
			}
		}
	}
	return leer(p, ruta, nil, func(d struct {
		Number int `json:"number"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}) {
		var nombres []string
		for _, l := range d.Labels {
			nombres = append(nombres, l.Name)
		}
		p.di("Discusión #%d, etiquetas: %s", d.Number, enumera(nombres, ""))
	})
}

func (p *peticion) discusionAvisos(estado, dicho string) error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta+"/subscription", nil, map[string]string{"state": estado}, func(struct{}) { p.di("%s", dicho) })
}

func (p *peticion) discusionSeguir() error {
	return p.discusionAvisos("subscribed", "Sigues la discusión.")
}

func (p *peticion) discusionSilenciar() error {
	return p.discusionAvisos("muted", "Discusión silenciada.")
}

func (p *peticion) discusionConvertir() error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	in := map[string]string{}
	if v := p.valores["titulo"]; v != "" {
		in["title"] = v
	}
	return hecho(p, http.MethodPost, ruta+"/convert", nil, in, func(x struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
	}) {
		p.di("Convertida en el issue #%d: %s", x.Number, linea(x.URL))
	})
}

func (p *peticion) issueConvertir() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	if p.valores["categoria"] == "" {
		return uso("Falta --categoria (la enseña «discusion categorias»).")
	}
	return hecho(p, http.MethodPost, ruta+"/convert", nil, map[string]string{"category": p.valores["categoria"]}, func(d discusionJSON) {
		p.di("Convertido en la discusión #%d: %s", d.Number, linea(d.URL))
	})
}
