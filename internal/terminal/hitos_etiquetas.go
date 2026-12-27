package terminal

// Hitos y etiquetas de un proyecto. Qué puede cada quien lo decide el servidor.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

func ordenesHitosEtiquetas() []orden {
	return []orden{
		{ruta: "hitos", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).hitos, ayuda: "Los hitos del proyecto con su avance."},
		{ruta: "hito ver", args: "<org/proyecto> <hito>", opts: "[--cerradas] [--pagina N]", n: 2, valores: []string{"pagina"}, marcas: []string{"cerradas"}, hacer: (*peticion).hitoVer,
			ayuda: "Un hito con sus issues abiertas, en su orden (con --cerradas, las cerradas). El hito se nombra por su título o su id."},
		{ruta: "hito crear", args: "<org/proyecto>", opts: "--titulo T [" + optTexto + "] [--fecha AAAA-MM-DD]", n: 1, valores: append([]string{"titulo", "fecha"}, conTexto...), hacer: (*peticion).hitoCrear,
			ayuda: "Crea un hito."},
		{ruta: "hito editar", args: "<org/proyecto> <hito>", opts: "[--visto M] [--titulo T] [" + optTexto + "] [--fecha AAAA-MM-DD]", n: 2, valores: append([]string{"visto", "titulo", "fecha"}, conTexto...), hacer: (*peticion).hitoEditar,
			ayuda: "Cambia lo que mandes de un hito; con --fecha \"\" se quita la fecha.\nCon --visto (lo enseña «hito ver») no pisa el título ni la descripción que otro cambió desde que los leíste."},
		{ruta: "hito cerrar", args: "<org/proyecto> <hito>", opts: "[--pasar-a HITO|ninguno]", n: 2, valores: []string{"pasar-a"}, hacer: (*peticion).hitoCerrar,
			ayuda: "Cierra un hito. Sus issues se quedan como están, o con --pasar-a las abiertas pasan a otro hito abierto (o se quedan sin hito)."},
		{ruta: "hito reabrir", args: "<org/proyecto> <hito>", n: 2, hacer: (*peticion).hitoReabrir, ayuda: "Reabre un hito."},
		{ruta: "hito ordenar", args: "<org/proyecto> <hito> <número> <arriba|abajo|primero|ultimo>", n: 4, hacer: (*peticion).hitoOrdenar,
			ayuda: "Mueve un issue abierto dentro del orden de su hito."},
		{ruta: "hito borrar", args: "<org/proyecto> <hito>", n: 2, hacer: (*peticion).hitoBorrar, ayuda: "Borra un hito: sus issues quedan sin hito. Lo que borra un agente queda en la papelera del proyecto (quitado)."},
		{ruta: "etiquetas", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).etiquetas, ayuda: "Las etiquetas del proyecto, también las heredadas de la organización."},
		{ruta: "etiqueta crear", args: "<org/proyecto> <nombre>", opts: "--color RRGGBB [--descripcion T]", n: 2, valores: []string{"color", "descripcion"}, hacer: (*peticion).etiquetaCrear,
			ayuda: "Crea una etiqueta del proyecto. Basta con colaborar (project.land)."},
		{ruta: "etiqueta editar", args: "<org/proyecto> <nombre>", opts: "[--nombre N] [--color RRGGBB] [--descripcion T]", n: 2, valores: []string{"nombre", "color", "descripcion"}, hacer: (*peticion).etiquetaEditar,
			ayuda: "Cambia lo que mandes de una etiqueta del proyecto; cambiar el nombre es de quien mantiene. Las de la organización no se cambian aquí."},
		{ruta: "etiqueta de-la-organizacion", args: "<org/proyecto>", n: 1, hacer: (*peticion).etiquetasDeLaOrganizacion,
			ayuda: "Añade las etiquetas del juego de la organización que le falten al proyecto."},
		{ruta: "etiqueta borrar", args: "<org/proyecto> <nombre>", n: 2, hacer: (*peticion).etiquetaBorrar, ayuda: "Borra una etiqueta del proyecto y la quita de donde esté. Lo que borra un agente queda en la papelera del proyecto (quitado)."},
		{ruta: "etiqueta fusionar", args: "<org/proyecto> <nombre> <destino>", opts: "--usos N", n: 3, valores: []string{"usos"}, hacer: (*peticion).etiquetaFusionar,
			ayuda: "Pasa todo lo de una etiqueta a otra y borra la primera. --usos son los que enseña «etiquetas». No se deshace: solo una persona."},
	}
}

// ---- hitos ----

type hito struct {
	ID          string  `json:"id"`
	URL         string  `json:"url"` // solo al crear
	Title       string  `json:"title"`
	Description string  `json:"description"`
	HiddenText  bool    `json:"hidden_text"`
	Visto       string  `json:"text_version"`
	DueOn       *string `json:"due_on"`
	State       string  `json:"state"`
	Open        int     `json:"open_issues"`
	Closed      int     `json:"closed_issues"`
	// Solo si el proyecto estima.
	EstimateTotal *int `json:"estimate_total"`
	EstimateDone  *int `json:"estimate_done"`
}

func (p *peticion) hitoLinea(h hito) {
	estado := "abierto"
	if h.State == "closed" {
		estado = "cerrado"
	}
	fecha := ""
	if h.DueOn != nil {
		fecha = p.tr("para el ") + linea(*h.DueOn)
	}
	puntos := ""
	if h.EstimateTotal != nil && h.EstimateDone != nil && *h.EstimateTotal > 0 {
		puntos = strconv.Itoa(*h.EstimateDone) + " de " + strconv.Itoa(*h.EstimateTotal) + " puntos"
	}
	p.di("%s", partes(linea(h.Title), estado, fecha, strconv.Itoa(h.Open)+" abiertas, "+strconv.Itoa(h.Closed)+" cerradas", puntos, "id "+linea(h.ID)))
	p.escondido(h.HiddenText)
}

var reHitoID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (p *peticion) hitos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/milestones", q, "No hay hitos.", p.hitoLinea)
}

// hitoRuta es la ruta del hito del argumento 1, nombrado por su id o por su título.
func (p *peticion) hitoRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	nombre := strings.TrimSpace(p.args[1])
	if reHitoID.MatchString(nombre) {
		return base + "/milestones/" + nombre, nil
	}
	q := url.Values{"limit": {"100"}}
	for {
		datos, err := p.api(http.MethodGet, base+"/milestones", q, nil)
		if err != nil {
			return "", err
		}
		var pg pagina[hito]
		if json.Unmarshal(datos, &pg) != nil {
			return "", fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
		}
		for _, h := range pg.Data {
			if strings.EqualFold(h.Title, nombre) && reHitoID.MatchString(h.ID) {
				return base + "/milestones/" + h.ID, nil
			}
		}
		if pg.NextCursor == nil || *pg.NextCursor == "" || len(pg.Data) == 0 {
			return "", uso("No hay un hito con ese título: míralos con «hitos».")
		}
		q.Set("cursor", *pg.NextCursor)
	}
}

func (p *peticion) hitoVer() error {
	ruta, err := p.hitoRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	if p.marcas["cerradas"] {
		q.Set("state", "closed")
	}
	if v, ok := p.valores["pagina"]; ok {
		n, err := numero(v, "--pagina")
		if err != nil {
			return err
		}
		q.Set("page", strconv.FormatUint(n, 10))
	}
	return leer(p, ruta, q, func(d struct {
		Milestone hito    `json:"milestone"`
		Page      int     `json:"page"`
		Pages     int     `json:"pages"`
		Issues    []issue `json:"issues"`
		Proposals struct {
			Open   int `json:"open"`
			Merged int `json:"merged"`
			Closed int `json:"closed"`
		} `json:"proposals"`
	}) {
		p.hitoLinea(d.Milestone)
		p.cuerpo(d.Milestone.Description)
		p.marcaDeTexto(d.Milestone.Visto)
		if n := d.Proposals; n.Open+n.Merged+n.Closed > 0 {
			p.di("Propuestas: %d abiertas, %d unidas, %d cerradas sin unir (no cuentan en el avance). Para verlas: propuestas <org/proyecto> --buscar hito:\"título\"", n.Open, n.Merged, n.Closed)
		}
		for _, i := range d.Issues {
			p.issueLinea(i)
			p.escondido(i.HiddenText)
		}
		if d.Pages > d.Page {
			p.di("Hay más: --pagina %d", d.Page+1)
		}
	})
}

// hitoCampos es lo que se mandó de un hito.
func (p *peticion) hitoCampos() (map[string]any, error) {
	in := map[string]any{}
	if v, ok := p.valores["titulo"]; ok {
		in["title"] = v
	}
	if v, ok := p.valores["fecha"]; ok {
		in["due_on"] = strings.TrimSpace(v)
	}
	_, directo := p.valores["texto"]
	_, deArchivo := p.valores["texto-de"]
	if directo || deArchivo {
		texto, err := p.texto("texto", false)
		if err != nil {
			return nil, err
		}
		in["description"] = texto
	}
	return in, nil
}

func (p *peticion) hitoCrear() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if p.valores["titulo"] == "" {
		return uso("Falta --titulo.")
	}
	in, err := p.hitoCampos()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/milestones", nil, in, func(h hito) {
		p.di("Creado el hito:")
		p.hitoLinea(h)
		if h.URL != "" {
			p.di("%s", linea(h.URL))
			p.di("Para meter issues: %s issue abrir %s --hito %q", terminalid.Nombre, linea(p.args[0]), linea(h.Title))
		}
		p.paraDeshacer("hito borrar", p.args[0], citar(h.Title))
	})
}

func (p *peticion) hitoCambiar(in map[string]any) error {
	ruta, err := p.hitoRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, func(h hito) {
		p.di("Guardado el hito:")
		p.hitoLinea(h)
	})
}

func (p *peticion) hitoEditar() error {
	in, err := p.hitoCampos()
	if err != nil {
		return err
	}
	if len(in) == 0 {
		return uso("Di qué cambias: --titulo, --texto, --texto-de o --fecha.")
	}
	if v := p.valores["visto"]; v != "" {
		in["text_version"] = v
	}
	return p.hitoCambiar(in)
}

func (p *peticion) hitoCerrar() error {
	in := map[string]any{"state": "closed"}
	switch a := p.valores["pasar-a"]; a {
	case "":
	case "ninguno":
		in["move_open_to"] = "none"
	default:
		in["move_open_to"] = a
	}
	return p.hitoCambiar(in)
}

func (p *peticion) hitoReabrir() error { return p.hitoCambiar(map[string]any{"state": "open"}) }

func (p *peticion) hitoOrdenar() error {
	movimiento, ok := map[string]string{"arriba": "up", "abajo": "down", "primero": "first", "ultimo": "last"}[p.args[3]]
	if !ok {
		return uso("El movimiento es arriba, abajo, primero o ultimo.")
	}
	n, err := p.numeroArg(2)
	if err != nil {
		return err
	}
	ruta, err := p.hitoRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta+"/issues/"+n+"/position", nil, map[string]string{"move": movimiento}, func(v struct {
		Number   int `json:"number"`
		Position int `json:"position"`
	}) {
		p.di("#%d quedó en el puesto %d de su hito.", v.Number, v.Position)
	})
}

func (p *peticion) hitoBorrar() error {
	ruta, err := p.hitoRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Borrado el hito.%s", p.siFueAgente()) })
}

// siFueAgente dice dónde queda lo que borra un agente (lo que borra una persona no pasa por la papelera). El proyecto es el
// primer argumento de la orden.
func (p *peticion) siFueAgente() string {
	return p.tr(" Lo que borra un agente se devuelve: ") + terminalid.Nombre + " quitado " + linea(p.args[0])
}

// ---- etiquetas ----

type etiqueta struct {
	Name        string `json:"name"`
	URL         string `json:"url"` // solo al crear
	Color       string `json:"color"`
	Description string `json:"description"`
	Inherited   bool   `json:"inherited"`
	Uses        int    `json:"uses"`
	HiddenText  bool   `json:"hidden_text"`
}

func (p *peticion) etiquetaLinea(e etiqueta) {
	heredada := ""
	if e.Inherited {
		heredada = p.tr("de la organización")
	}
	p.di("%s", partes(linea(e.Name), "#"+linea(e.Color), strconv.Itoa(e.Uses)+" usos", heredada, linea(e.Description)))
	p.escondido(e.HiddenText)
}

func (p *peticion) etiquetas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/labels", q, "No hay etiquetas.", p.etiquetaLinea)
}

// etiquetaDe es la ruta de la etiqueta que nombra el argumento 1.
func (p *peticion) etiquetaDe() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	nombre := strings.TrimSpace(p.args[1])
	if nombre == "" || nombre == "." || nombre == ".." {
		return "", uso("Falta el nombre de la etiqueta.")
	}
	return base + "/labels/" + url.PathEscape(nombre), nil
}

func (p *peticion) etiquetaCrear() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if p.valores["color"] == "" {
		return uso("Falta --color: seis cifras hexadecimales, como 2563eb.")
	}
	in := map[string]any{"name": p.args[1], "color": p.valores["color"], "description": p.valores["descripcion"]}
	return hecho(p, http.MethodPost, base+"/labels", nil, in, func(e etiqueta) {
		p.di("Creada la etiqueta:")
		p.etiquetaLinea(e)
		if e.URL != "" {
			p.di("%s", linea(e.URL))
			p.di("Para ponerla: %s issue abrir %s --etiquetas NOMBRE (o issue etiquetas)", terminalid.Nombre, linea(p.args[0]))
		}
		p.paraDeshacer("etiqueta borrar", p.args[0], citar(e.Name))
	})
}

func (p *peticion) etiquetaEditar() error {
	ruta, err := p.etiquetaDe()
	if err != nil {
		return err
	}
	in := map[string]any{}
	for opcion, campo := range map[string]string{"nombre": "name", "color": "color", "descripcion": "description"} {
		if v, ok := p.valores[opcion]; ok {
			in[campo] = v
		}
	}
	if len(in) == 0 {
		return uso("Di qué cambias: --nombre, --color o --descripcion.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, func(e struct {
		etiqueta
		dobles
	}) {
		p.di("Guardada la etiqueta:")
		p.etiquetaLinea(e.etiqueta)
		p.diDobles(e.dobles)
	})
}

// dobles son los issues que quedan con dos etiquetas de un grupo exclusivo tras renombrar o fusionar.
type dobles struct {
	GroupDoubled      int    `json:"group_doubled"`
	GroupQuery        string `json:"group_query"`
	GroupQueryPartial bool   `json:"group_query_partial"`
}

// diDobles dice cuántos son y con qué orden verlos.
func (p *peticion) diDobles(d dobles) {
	if d.GroupDoubled == 0 {
		return
	}
	p.di("Issues con dos etiquetas del mismo grupo: %d (no se les quitó ninguna).", d.GroupDoubled)
	p.di("Para verlos: issues %s --buscar '%s'", linea(p.args[0]), strings.ReplaceAll(linea(d.GroupQuery), "'", `'\''`))
	if d.GroupQueryPartial {
		p.di("La consulta lista los de los valores más usados.")
	}
}

func (p *peticion) etiquetaBorrar() error {
	ruta, err := p.etiquetaDe()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) {
		p.di("Borrada la etiqueta.%s (una etiqueta la ve y la devuelve quien cambia los ajustes del proyecto).", p.siFueAgente())
	})
}

func (p *peticion) etiquetaFusionar() error {
	ruta, err := p.etiquetaDe()
	if err != nil {
		return err
	}
	v, ok := p.valores["usos"]
	if !ok {
		return uso("Falta --usos: los usos de la etiqueta que se fusiona, los enseña «etiquetas».")
	}
	usos, err := strconv.Atoi(v)
	if err != nil || usos < 0 {
		return uso("--usos es un número.")
	}
	in := map[string]any{"into": p.args[2], "confirm_uses": usos}
	return hecho(p, http.MethodPost, ruta+"/merge", nil, in, func(m struct {
		From string `json:"from"`
		Into string `json:"into"`
		Uses int    `json:"uses"`
		dobles
	}) {
		p.di("Fusionada %s en %s: %d usos.", linea(m.From), linea(m.Into), m.Uses)
		p.diDobles(m.dobles)
	})
}

func (p *peticion) etiquetasDeLaOrganizacion() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/labels/defaults", nil, nil, func(v struct {
		Added []string `json:"added"`
	}) {
		if len(v.Added) == 0 {
			p.di("No faltaba ninguna.")
		}
		for _, n := range v.Added {
			p.di("Añadida: %s", linea(n))
		}
	})
}
