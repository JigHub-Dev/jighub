package terminal

// Issues que se repiten y trabajo programado para el enjambre: /api/v1/projects/{org}/{project}/recurring-issues. El
// servidor decide los permisos.

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

func ordenesRepetidos() []orden {
	const p = "<org/proyecto> <id>"
	return []orden{
		{ruta: "repeticiones", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).repeticiones,
			ayuda: "Los issues que se repiten en un proyecto, cada uno con su id, su próxima fecha y la última que se saltó."},
		{ruta: "repeticion crear", args: "<org/proyecto>", opts: "--titulo T --cada dia|semana|dos-semanas|mes [--dia D[,D]] --hora H [" + optTexto + " | --plantilla P] [--etiquetas A,B] [--asignar A,B] [--tipo T] [--cola [--prioridad P] [--necesita A,B] [--carpetas A,B] [--talla T] [--nivel N]] [--plan ARCHIVO] [--abrir-siempre [--max-abiertas N]]",
			n: 1, valores: append([]string{"titulo", "cada", "dia", "hora", "plantilla", "etiquetas", "asignar", "tipo", "prioridad", "necesita", "carpetas", "talla", "nivel", "plan", "max-abiertas"}, conTexto...), marcas: []string{"abrir-siempre", "cola"}, hacer: (*peticion).repeticionCrear,
			ayuda: "Crea un issue que aparece solo. --dia es uno o varios días de la semana (lunes,jueves) con --cada semana o dos-semanas, o del 1 al 31 con --cada mes (con --cada dia no va); --hora, de 0 a 23 UTC.\nNo abre otro mientras el anterior siga abierto, salvo con --abrir-siempre (entonces hasta --max-abiertas, 5 por omisión). Se abre a tu nombre y nunca con más permisos que tu token.\nCon --cola el issue entra en la cola de agentes (con las carpetas que toca, su talla y su nivel, como «cola poner»); con --plan se crea un plan entero cada vez (el mismo JSON que «issue plan»: title, body, labels y tasks).\nLo que entra en la cola o es un plan solo lo manda una persona que pueda ordenar la cola."},
		{ruta: "repeticion lanzar", args: p, n: 2, hacer: (*peticion).repeticionLanzar,
			ayuda: "Crea ya lo de una repetición, a tu nombre y sin mover su horario. Solo personas; no amontona sobre lo que siga abierto."},
		{ruta: "repeticion pausar", args: p, n: 2, hacer: (*peticion).repeticionPausar, ayuda: "Deja de crearse hasta que se encienda."},
		{ruta: "repeticion encender", args: p, n: 2, hacer: (*peticion).repeticionEncender,
			ayuda: "Vuelve a crearse, desde ahora a tu nombre y con los límites de tu token. No recupera las fechas perdidas."},
		{ruta: "repeticion ajustar", args: p, opts: "[--si-sigue-abierto saltar|abrir] [--titulo T] [--cada dia|semana|dos-semanas|mes] [--dia D[,D]] [--hora H] [" + optTexto + " | --plantilla P] [--etiquetas A,B] [--asignar A,B] [--tipo T] [--cola | --sin-cola] [--prioridad P] [--necesita A,B] [--carpetas A,B] [--talla T] [--nivel N] [--plan ARCHIVO] [--max-abiertas N]",
			n: 2, valores: append([]string{"si-sigue-abierto", "titulo", "cada", "dia", "hora", "plantilla", "etiquetas", "asignar", "tipo", "prioridad", "necesita", "carpetas", "talla", "nivel", "plan", "max-abiertas"}, conTexto...), marcas: []string{"cola", "sin-cola"}, hacer: (*peticion).repeticionAjustar,
			ayuda: "Cambia una repetición sin borrarla: solo lo que digas (lo demás se queda), a tu nombre desde entonces y con lo que pediría crearla. La próxima fecha solo se mueve si cambia el horario. Una lista vacía (--etiquetas \"\") la quita.\n--si-sigue-abierto dice qué hacer si el anterior sigue abierto en la fecha: saltarla (y anotarlo) o abrir otro igualmente."},
		{ruta: "repeticion borrar", args: p, n: 2, hacer: (*peticion).repeticionBorrar, ayuda: "Borra la repetición. Los issues que creó se quedan."},
	}
}

var diasSemana = []string{"domingo", "lunes", "martes", "miercoles", "jueves", "viernes", "sabado"}

type repeticionJSON struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Description    string   `json:"description"`
	Enabled        bool     `json:"enabled"`
	DisabledReason string   `json:"disabled_reason"`
	Owner          string   `json:"owner"`
	ReasonText     string   `json:"disabled_reason_text"`
	NextAt         string   `json:"next_at"`
	LastIssue      int      `json:"last_issue"`
	SkipIfOpen     bool     `json:"skip_if_open"`
	SkippedAt      string   `json:"skipped_at"`
	SkippedIssue   int      `json:"skipped_issue"`
	URL            string   `json:"url"` // solo al crearla
	MaxOpen        int      `json:"max_open"`
	Queue          bool     `json:"queue"`
	Priority       string   `json:"priority"`
	Folders        []string `json:"folders"`
	Size           string   `json:"size"`
	Level          string   `json:"level"`
	Plan           []struct {
		Queue bool `json:"queue"`
	} `json:"plan"`
	WaitingReason string `json:"waiting_reason"`
}

func (p *peticion) pintaRepeticion(x repeticionJSON) {
	estado := "activa"
	if !x.Enabled {
		estado = "pausada"
		if x.DisabledReason != "" {
			estado = "apagada sola (" + linea(x.DisabledReason) + ")"
		}
	}
	p.di("%s  %s  %s", linea(x.ID), estado, linea(x.Title))
	abre := p.tr("abre uno en cada fecha")
	if x.SkipIfOpen {
		abre = p.tr("no abre otro mientras el anterior siga abierto")
	} else if x.MaxOpen > 1 {
		abre += ", hasta " + strconv.Itoa(x.MaxOpen) + " abiertas"
	}
	p.di("  %s; %s; de @%s", linea(x.Description), abre, linea(x.Owner))
	if x.Queue {
		p.di("  entra en la cola de agentes, prioridad %s", linea(x.Priority))
		var para []string
		if x.Size != "" {
			para = append(para, "talla "+x.Size)
		}
		if x.Level != "" {
			para = append(para, "nivel "+x.Level+p.tr(" o más"))
		}
		if len(x.Folders) > 0 {
			para = append(para, "carpetas "+strings.Join(x.Folders, ", "))
		}
		if len(para) > 0 {
			p.di("  para: %s", linea(strings.Join(para, " · ")))
		}
	}
	if len(x.Plan) > 0 {
		enCola := 0
		for _, t := range x.Plan {
			if t.Queue {
				enCola++
			}
		}
		p.di("  plan de %d tareas, %d a la cola", len(x.Plan), enCola)
	}
	if x.WaitingReason != "" {
		p.di("  esperando: %s", linea(x.WaitingReason))
	}
	if !x.Enabled && x.ReasonText != "" {
		p.di("  por qué: %s", linea(x.ReasonText))
	}
	if x.NextAt != "" {
		p.di("  próxima: %s", linea(x.NextAt))
	}
	if x.LastIssue > 0 {
		p.di("  último: #%d", x.LastIssue)
	}
	if x.SkippedAt != "" {
		p.di("  saltada el %s: el #%d seguía abierto", linea(x.SkippedAt), x.SkippedIssue)
	}
}

// repeticionRuta es la de la colección o, con id, la de una.
func (p *peticion) repeticionRuta(conID bool) (string, error) {
	ruta, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	ruta += "/recurring-issues"
	if !conID {
		return ruta, nil
	}
	id, err := p.idArg(1)
	if err != nil {
		return "", err
	}
	return ruta + "/" + url.PathEscape(id), nil
}

func (p *peticion) repeticiones() error {
	ruta, err := p.repeticionRuta(false)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "No hay issues que se repitan.", p.pintaRepeticion)
}

func (p *peticion) repeticionCrear() error {
	ruta, err := p.repeticionRuta(false)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if err := p.repeticionDatos(cuerpo); err != nil {
		return err
	}
	if t, _ := cuerpo["title"].(string); t == "" {
		return uso("Falta --titulo.")
	}
	if _, ok := cuerpo["hour"]; !ok {
		return uso("--hora va de 0 a 23 (UTC).")
	}
	switch cuerpo["every"] {
	case nil:
		return uso("--cada es dia, semana, dos-semanas o mes.")
	case "week":
		if cuerpo["weekdays"] == nil {
			return uso(usoDiasSemana)
		}
	case "month":
		if cuerpo["day"] == nil {
			return uso(usoDiaMes)
		}
	}
	cuerpo["skip_if_open"] = !p.marcas["abrir-siempre"]
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(x repeticionJSON) {
		p.pintaRepeticion(x)
		if x.URL != "" {
			p.di("%s", linea(x.URL))
		}
		p.paraDeshacer("repeticion borrar", p.args[0], x.ID)
	})
}

const (
	usoDiasSemana = "Con --cada semana o dos-semanas, --dia es uno o varios de lunes, martes, miercoles, jueves, viernes, sabado o domingo, separados por comas."
	usoDiaMes     = "Con --cada mes, --dia va del 1 al 31."
)

// diasDe lee «lunes,jueves» como números de día, con el domingo en 0.
func diasDe(v string) ([]int, bool) {
	var out []int
	for _, d := range separados(v) {
		n := slices.Index(diasSemana, d)
		if n < 0 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, len(out) > 0
}

// repeticionDatos pone en cuerpo lo dicho en las opciones; lo que no se diga se queda como estaba.
func (p *peticion) repeticionDatos(cuerpo map[string]any) error {
	if archivo, ok := p.valores["plan"]; ok {
		plan, err := p.planGuardado(archivo)
		if err != nil {
			return err
		}
		maps.Copy(cuerpo, plan)
	}
	p.dados(cuerpo, [2]string{"titulo", "title"}, [2]string{"plantilla", "template"}, [2]string{"tipo", "type"},
		[2]string{"prioridad", "priority"}, [2]string{"talla", "size"}, [2]string{"nivel", "level"})
	if v, ok := p.valores["hora"]; ok {
		hora, err := strconv.Atoi(v)
		if err != nil || hora < 0 || hora > 23 {
			return uso("--hora va de 0 a 23 (UTC).")
		}
		cuerpo["hour"] = hora
	}
	if p.marcas["cola"] {
		cuerpo["queue"] = true
	}
	if p.marcas["sin-cola"] {
		cuerpo["queue"] = false
	}
	for _, par := range [][2]string{{"necesita", "needs"}, {"carpetas", "folders"}, {"etiquetas", "labels"}, {"asignar", "assignees"}} {
		if v, ok := p.valores[par[0]]; ok {
			cuerpo[par[1]] = separados(v)
		}
	}
	if v, ok := p.valores["max-abiertas"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 2 || n > 10 {
			return uso("--max-abiertas va de 2 a 10, con --abrir-siempre.")
		}
		cuerpo["max_open"] = n
	}
	cada, conCada := p.valores["cada"]
	switch {
	case !conCada:
	case cada == "dia":
		cuerpo["every"] = "day"
	case cada == "semana":
		cuerpo["every"], cuerpo["every_weeks"] = "week", 1
	case cada == "dos-semanas":
		cuerpo["every"], cuerpo["every_weeks"] = "week", 2
	case cada == "mes":
		cuerpo["every"] = "month"
	default:
		return uso("--cada es dia, semana, dos-semanas o mes.")
	}
	if dia := strings.ToLower(strings.NewReplacer("é", "e", "á", "a", "É", "e", "Á", "a").Replace(p.valores["dia"])); dia != "" {
		n, numero := strconv.Atoi(dia)
		dias, nombres := diasDe(dia)
		switch {
		case cada == "dia":
			return uso("Con --cada dia no va --dia.")
		case nombres && cada != "mes":
			cuerpo["weekdays"] = dias
		case numero == nil && n >= 1 && n <= 31 && cada != "semana" && cada != "dos-semanas":
			cuerpo["day"] = n
		case cada == "mes":
			return uso(usoDiaMes)
		default:
			return uso(usoDiasSemana)
		}
	}
	_, directo := p.valores["texto"]
	_, deArchivo := p.valores["texto-de"]
	if directo || deArchivo {
		texto, err := p.texto("texto", false)
		if err != nil {
			return err
		}
		cuerpo["body"] = texto
	}
	return nil
}

func (p *peticion) repeticionCambiar(cuerpo map[string]any) error {
	ruta, err := p.repeticionRuta(true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta, nil, cuerpo, p.pintaRepeticion)
}

func (p *peticion) repeticionPausar() error {
	return p.repeticionCambiar(map[string]any{"enabled": false})
}

func (p *peticion) repeticionEncender() error {
	return p.repeticionCambiar(map[string]any{"enabled": true})
}

func (p *peticion) repeticionAjustar() error {
	cuerpo := map[string]any{}
	if v, ok := p.valores["si-sigue-abierto"]; ok {
		if v != "saltar" && v != "abrir" {
			return uso("--si-sigue-abierto es saltar o abrir.")
		}
		cuerpo["skip_if_open"] = v == "saltar"
	}
	if err := p.repeticionDatos(cuerpo); err != nil {
		return err
	}
	if len(cuerpo) == 0 {
		return uso("Di qué cambiar: --si-sigue-abierto, --titulo, --cada, --dia, --hora… (jh ayuda repeticion ajustar).")
	}
	return p.repeticionCambiar(cuerpo)
}

func (p *peticion) repeticionBorrar() error {
	ruta, err := p.repeticionRuta(true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Borrada. Los issues que creó se quedan.%s", p.siFueAgente()) })
}

// planGuardado lee el JSON de «issue plan» como lo que se repite: su título, texto y etiquetas son los del issue padre.
func (p *peticion) planGuardado(archivo string) (map[string]any, error) {
	texto, err := p.leerArchivo(archivo, maxPlan)
	if err != nil {
		return nil, err
	}
	var plan struct {
		Title     string            `json:"title"`
		Body      string            `json:"body"`
		Labels    []string          `json:"labels"`
		Milestone string            `json:"milestone"`
		Tasks     []json.RawMessage `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(texto), &plan); err != nil || len(plan.Tasks) == 0 {
		return nil, uso("El plan es un JSON: {\"title\": \"…\", \"tasks\": [{\"id\": \"a\", \"title\": \"…\", \"queue\": true}]}.")
	}
	if plan.Milestone != "" {
		return nil, uso("Un plan que se repite no lleva hito: quita «milestone» del archivo.")
	}
	out := map[string]any{"plan": plan.Tasks}
	if plan.Title != "" {
		out["title"] = plan.Title
	}
	if plan.Body != "" {
		out["body"] = plan.Body
	}
	if len(plan.Labels) > 0 {
		out["labels"] = plan.Labels
	}
	return out, nil
}

func (p *peticion) repeticionLanzar() error {
	ruta, err := p.repeticionRuta(true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/launch", nil, nil, func(x struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
	}) {
		p.di("Creado #%d. %s", x.Number, linea(x.URL))
	})
}
