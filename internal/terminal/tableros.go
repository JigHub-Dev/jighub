package terminal

// Tableros de planificación: /api/v1/orgs/{org}/boards. El servidor decide los permisos.

import (
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

func ordenesTableros() []orden {
	const t = "<organización> <número>"
	vista := []string{"nombre", "filtro", "orden", "agrupar", "columnas", "campo", "fechas", "inicio", "escala"}
	const optVista = "[--filtro Q] [--orden C] [--desc] [--agrupar C] [--columnas A,B] [--campo C] [--fechas C] [--inicio C] [--escala weeks|months] [--propia]"
	return []orden{
		{ruta: "tableros", args: "<organización>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).tableros, ayuda: "Los tableros de planificación que puedes leer."},
		{ruta: "tablero ver", args: t, n: 2, hacer: (*peticion).tableroVer, ayuda: "Un tablero: sus campos, opciones, iteraciones, vistas y reglas."},
		{ruta: "tablero items", args: t, opts: "[--filtro Q] [--orden C] [--desc] " + optPagina, n: 2, valores: append([]string{"filtro", "orden"}, paginadas...), marcas: []string{"desc"}, hacer: (*peticion).tableroItems,
			ayuda: "Los ítems de un tablero con sus valores. --filtro usa la búsqueda de issues más campo:valor, no:campo, proyecto: e is:borrador.\n--orden: ref, title, state, assignees, labels, milestone, project, type, kind, column o el nombre de un campo."},
		{ruta: "tablero archivados", args: t, opts: optPagina, n: 2, valores: paginadas, hacer: (*peticion).tableroArchivados, ayuda: "Los ítems archivados, del más reciente al más antiguo. Pide poder cambiar el tablero."},
		{ruta: "tablero crear", args: "<organización>", opts: "--titulo T [" + optTexto + "] [--visibilidad private|internal|public]", n: 1, valores: append([]string{"titulo", "visibilidad"}, conTexto...), hacer: (*peticion).tableroCrear,
			ayuda: "Crea un tablero. public pide ser dueño de la organización y permiso de publicar."},
		{ruta: "tablero copiar", args: t, opts: "[--titulo T] [--borradores] [--issues]", n: 2, valores: []string{"titulo"}, marcas: []string{"borradores", "issues"}, hacer: (*peticion).tableroCopiar,
			ayuda: "Copia un tablero en la misma organización; la copia es privada."},
		{ruta: "tablero editar", args: t, opts: "[--visto M] [--titulo T] [" + optTexto + "] [--visibilidad private|internal|public] [--archivar-dias N]", n: 2, valores: append([]string{"visto", "titulo", "visibilidad", "archivar-dias"}, conTexto...), hacer: (*peticion).tableroEditar,
			ayuda: "Cambia el título, la descripción o quién lo ve. public pide ser dueño de la organización y permiso de publicar.\n--archivar-dias N saca de las vistas lo que lleve cerrado más de N días (0 lo apaga).\nCon --visto (lo enseña «tablero ver») no pisa el título ni la descripción que otro cambió desde que los leíste."},
		{ruta: "tablero cerrar", args: t, n: 2, hacer: (*peticion).tableroCerrar, ayuda: "Cierra un tablero: se lee, no se cambia."},
		{ruta: "tablero reabrir", args: t, n: 2, hacer: (*peticion).tableroReabrir, ayuda: "Reabre un tablero cerrado."},
		{ruta: "tablero item nuevo", args: t + " [campo=valor…]", opts: "(--issue proyecto#12 | --titulo T [" + optTexto + "])", n: 2, mas: 20, valores: append([]string{"issue", "titulo"}, conTexto...), hacer: (*peticion).tableroItemNuevo,
			ayuda: "Añade un issue o un borrador. Cada campo=valor que sigue al número pone de paso la columna o un campo:\njh tablero item nuevo acme 1 --issue web#12 Estado=\"En curso\" Prioridad=Alta"},
		{ruta: "tablero item buscar", args: t + " <proyecto> <búsqueda>", opts: "[--simular]", n: 4, marcas: []string{"simular"}, hacer: (*peticion).tableroItemBuscar,
			ayuda: "Añade al tablero todos los issues de un proyecto que cumplan la búsqueda (entre comillas; para todos, \"is:open\"). Hasta 200 por vez; repítelo si quedan."},
		{ruta: "tablero item valor", args: t + " <ítem> <campo> <valor>", n: 5, hacer: (*peticion).tableroItemValor,
			ayuda: "Pone el valor de un campo (texto, número, AAAA-MM-DD, nombre de la opción o iteración). Con \"\" lo quita."},
		{ruta: "tablero item mover", args: t + " <ítem>", opts: "(--antes ÍTEM | --despues ÍTEM)", n: 3, valores: []string{"antes", "despues"}, hacer: (*peticion).tableroItemMover,
			ayuda: "Coloca el ítem en el orden manual junto a otro. Un issue se nombra con proyecto#12 (o con el id que da «tablero items»). Para cambiarlo de columna usa «tablero item valor»."},
		{ruta: "tablero item editar", args: t + " <ítem>", opts: "[--titulo T] [" + optTexto + "]", n: 3, valores: append([]string{"titulo"}, conTexto...), hacer: (*peticion).tableroItemEditar,
			ayuda: "Cambia el título o el texto de un borrador."},
		{ruta: "tablero item convertir", args: t + " <ítem> <proyecto>", n: 4, hacer: (*peticion).tableroItemConvertir, ayuda: "Abre un issue en el proyecto con el borrador."},
		{ruta: "tablero item archivar", args: t + " <ítem>", n: 3, hacer: (*peticion).tableroItemArchivar, ayuda: "Saca un issue de las vistas sin perder sus valores."},
		{ruta: "tablero item desarchivar", args: t + " <ítem>", n: 3, hacer: (*peticion).tableroItemDesarchivar, ayuda: "Devuelve un ítem archivado."},
		{ruta: "tablero item quitar", args: t + " <ítem>", n: 3, hacer: (*peticion).tableroItemQuitar, ayuda: "Quita un ítem del tablero; el issue sigue. Lo que quita un agente queda en la papelera del tablero (tablero papelera); lo que quita una persona, no."},
		{ruta: "tablero lote", args: t + " <acción>", opts: "--items A,B [--campo C] [--valor V] [--simular]", n: 3, valores: []string{"items", "campo", "valor"}, marcas: []string{"simular"}, hacer: (*peticion).tableroLote,
			ayuda: "Un cambio en varios ítems. Acción: field, close, close_not_planned, reopen, status, label, unlabel, assign, unassign, milestone o no_milestone. --simular dice qué cambiaría y qué fallaría sin escribir nada."},
		{ruta: "tablero campo crear", args: t + " <nombre>", opts: "--tipo text|number|date|select|iteration [--opciones A,B] [--inicio AAAA-MM-DD] [--dias N] [--cuantas N]", n: 3,
			valores: []string{"tipo", "opciones", "inicio", "dias", "cuantas"}, hacer: (*peticion).tableroCampoCrear, ayuda: "Crea un campo propio."},
		{ruta: "tablero campo renombrar", args: t + " <campo> <nombre>", n: 4, hacer: (*peticion).tableroCampoRenombrar, ayuda: "Cambia el nombre de un campo."},
		{ruta: "tablero campo borrar", args: t + " <campo>", opts: "[--valores N]", n: 3, valores: []string{"valores"}, hacer: (*peticion).tableroCampoBorrar,
			ayuda: "Borra un campo. Si tiene valores puestos, sin --valores no borra: dice cuántos son. Lo de un agente queda en la papelera."},
		{ruta: "tablero campo limite", args: t + " <campo> <columna> <límite>", n: 5, hacer: (*peticion).tableroCampoLimite, ayuda: "Pone el límite de una columna (1 a 999; 0 lo quita)."},
		{ruta: "tablero opcion crear", args: t + " <campo> <nombre>", opts: "[--color RRGGBB] [--descripcion T]", n: 4, valores: []string{"color", "descripcion"}, hacer: (*peticion).tableroOpcionCrear, ayuda: "Añade una opción a un campo de selección."},
		{ruta: "tablero opcion editar", args: t + " <campo> <opción>", opts: "[--nombre N] [--color RRGGBB] [--descripcion T] [--cierra si|no]", n: 4, valores: []string{"nombre", "color", "descripcion", "cierra"}, hacer: (*peticion).tableroOpcionEditar, ayuda: "Cambia una opción. Con --cierra si, llegar a esa columna cierra el issue."},
		{ruta: "tablero opcion borrar", args: t + " <campo> <opción>", opts: "[--valores N]", n: 4, valores: []string{"valores"}, hacer: (*peticion).tableroOpcionBorrar,
			ayuda: "Borra una opción. Si tiene valores puestos, sin --valores no borra: dice cuántos son. Lo de un agente queda en la papelera."},
		{ruta: "tablero iteracion crear", args: t + " <campo>", opts: "[--cuantas N]", n: 3, valores: []string{"cuantas"}, hacer: (*peticion).tableroIteracionCrear, ayuda: "Añade iteraciones tras la última."},
		{ruta: "tablero iteracion editar", args: t + " <campo> <iteración>", opts: "[--titulo T] [--inicio AAAA-MM-DD] [--dias N]", n: 4, valores: []string{"titulo", "inicio", "dias"}, hacer: (*peticion).tableroIteracionEditar, ayuda: "Cambia una iteración."},
		{ruta: "tablero iteracion pasar", args: t + " <campo> <iteración>", opts: "[--a ITERACIÓN]", n: 4, valores: []string{"a"}, hacer: (*peticion).tableroIteracionPasar, ayuda: "Pasa lo que sigue abierto a otra iteración (sin --a, la siguiente)."},
		{ruta: "tablero iteracion borrar", args: t + " <campo> <iteración>", opts: "[--valores N]", n: 4, valores: []string{"valores"}, hacer: (*peticion).tableroIteracionBorrar,
			ayuda: "Borra una iteración. Si tiene valores puestos, sin --valores no borra: dice cuántos son. Lo de un agente queda en la papelera."},
		{ruta: "tablero regla poner", args: t + " <added|assigned|proposed|closed|reopened> <campo> <opción>", n: 5, hacer: (*peticion).tableroReglaPoner, ayuda: "Ante ese evento, el campo pasa a esa opción: al añadir el issue, al asignarlo, cuando una propuesta lo cerraría (proposed), al cerrarlo o al reabrirlo."},
		{ruta: "tablero regla quitar", args: t + " <added|assigned|proposed|closed|reopened>", n: 3, hacer: (*peticion).tableroReglaQuitar, ayuda: "Quita la regla de un evento."},
		{ruta: "tablero vista crear", args: t + " <nombre>", opts: "--tipo table|board|roadmap " + optVista, n: 3, valores: append([]string{"tipo"}, vista[1:]...), marcas: []string{"desc", "propia"}, hacer: (*peticion).tableroVistaCrear,
			ayuda: "Crea una vista del tablero o, con --propia, una que solo ves tú.\n--orden, --agrupar y --columnas: title, state, assignees, labels, milestone, project, type, kind, column o el nombre de un campo;\n--orden admite además ref, y --agrupar no admite title."},
		{ruta: "tablero vista editar", args: t + " <id>", opts: "[--nombre N] " + optVista, n: 3, valores: vista, marcas: []string{"desc", "propia"}, hacer: (*peticion).tableroVistaEditar, ayuda: "Cambia una vista; lo que no va se queda."},
		{ruta: "tablero vista borrar", args: t + " <id>", opts: "[--propia]", n: 3, marcas: []string{"propia"}, hacer: (*peticion).tableroVistaBorrar, ayuda: "Borra una vista."},
		{ruta: "tablero vista elegir", args: t + " <id|ninguna>", n: 3, hacer: (*peticion).tableroVistaElegir, ayuda: "En qué vista se te abre el tablero."},
		{ruta: "tablero papelera", args: t, n: 2, hacer: (*peticion).tableroPapelera, ayuda: "Lo que los agentes quitaron del tablero: tarjetas, campos, opciones, iteraciones y vistas."},
		{ruta: "tablero papelera restaurar", args: t + " <id>", n: 3, hacer: (*peticion).tableroPapeleraRestaurar, ayuda: "Devuelve algo de la papelera con sus valores."},
		{ruta: "tablero papelera eliminar", args: t + " <id>", n: 3, hacer: (*peticion).tableroPapeleraEliminar, ayuda: "Elimina para siempre algo de la papelera. Solo una persona."},
	}
}

var reOrg = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

type tableroJSON struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Visto       string `json:"text_version"`
	Visibility  string `json:"visibility"`
	Closed      bool   `json:"closed"`
	Items       int    `json:"items"`
	URL         string `json:"url"`
	ArchiveDays int    `json:"archive_after_days"`
	Fields      []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Kind    string `json:"kind"`
		Options []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Limit int    `json:"limit"`
		} `json:"options"`
		Iterations []struct {
			Title    string `json:"title"`
			StartsOn string `json:"starts_on"`
			EndsOn   string `json:"ends_on"`
		} `json:"iterations"`
	} `json:"fields"`
	Views []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Layout string `json:"layout"`
		Mine   bool   `json:"mine"`
	} `json:"views"`
	Rules []struct {
		Trigger string `json:"trigger"`
		Field   string `json:"field"`
		Option  string `json:"option"`
	} `json:"rules"`
}

type tableroItemJSON struct {
	ID    string `json:"id"`
	URL   string `json:"url"` // solo al añadirlo
	Title string `json:"title"`
	Issue *struct {
		Project string `json:"project"`
		Number  int    `json:"number"`
		State   string `json:"state"`
	} `json:"issue"`
	Values map[string]struct {
		Value any `json:"value"`
	} `json:"values"`
}

// orgRuta es la ruta de los tableros de la organización del primer argumento.
func (p *peticion) orgRuta() (string, error) {
	if !reOrg.MatchString(p.args[0]) {
		return "", uso("La organización se escribe con su nombre, sin proyecto.")
	}
	return "/api/v1/orgs/" + url.PathEscape(p.args[0]) + "/boards", nil
}

// tableroRuta añade el número del tablero y los trozos que sigan, cada uno escapado.
func (p *peticion) tableroRuta(trozos ...string) (string, error) {
	ruta, err := p.orgRuta()
	if err != nil {
		return "", err
	}
	n, err := p.numeroArg(1)
	if err != nil {
		return "", err
	}
	ruta += "/" + n
	for _, x := range trozos {
		if x == "" || x == "." || x == ".." {
			return "", uso("Falta un nombre o un identificador.")
		}
		ruta += "/" + url.PathEscape(x)
	}
	return ruta, nil
}

func (p *peticion) hechoTablero(metodo, ruta string, cuerpo any) error {
	return hecho(p, metodo, ruta, nil, cuerpo, func(struct{}) { p.di("Hecho.") })
}

// enteros pone en cuerpo, como número, las opciones que se hayan dado.
func (p *peticion) enteros(cuerpo map[string]any, pares ...[2]string) error {
	for _, par := range pares {
		if v, ok := p.valores[par[0]]; ok {
			n, err := numero(v, "--"+par[0])
			if err != nil {
				return err
			}
			cuerpo[par[1]] = n
		}
	}
	return nil
}

// dados pone en cuerpo las opciones que se hayan dado.
func (p *peticion) dados(cuerpo map[string]any, pares ...[2]string) {
	for _, par := range pares {
		if v, ok := p.valores[par[0]]; ok {
			cuerpo[par[1]] = v
		}
	}
}

func separados(s string) []string {
	out := []string{}
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func (p *peticion) tableros() error {
	ruta, err := p.orgRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "No hay tableros.", func(t tableroJSON) {
		estado := enClaroVisibilidad(t.Visibility)
		if t.Closed {
			estado += ", cerrado"
		}
		p.di("%d  %s  %s  (%d ítems)", t.Number, estado, linea(t.Title), t.Items)
	})
}

func (p *peticion) tableroVer() error {
	ruta, err := p.tableroRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(t tableroJSON) {
		estado := enClaroVisibilidad(t.Visibility)
		if t.Closed {
			estado += ", cerrado"
		}
		p.di("Tablero %d (%s): %s", t.Number, estado, linea(t.Title))
		p.cuerpo(t.Description)
		p.marcaDeTexto(t.Visto)
		if t.ArchiveDays > 0 {
			p.di("Archiva solo lo cerrado hace más de %d días.", t.ArchiveDays)
		}
		nombres := map[string]string{} // de campos y de opciones, para nombrarlos en las reglas
		for _, f := range t.Fields {
			nombres[f.ID] = f.Name
			for _, o := range f.Options {
				nombres[o.ID] = o.Name
			}
			p.di("Campo %s (%s)", linea(f.Name), linea(f.Kind))
			for _, o := range f.Options {
				limite := ""
				if o.Limit > 0 {
					limite = " (límite " + strconv.Itoa(o.Limit) + ")"
				}
				p.di("  opción %s%s", linea(o.Name), limite)
			}
			for _, i := range f.Iterations {
				p.di("  iteración %s: %s a %s", linea(i.Title), linea(i.StartsOn), linea(i.EndsOn))
			}
		}
		for _, v := range t.Views {
			propia := ""
			if v.Mine {
				propia = " (propia)"
			}
			p.di("Vista %s  %s  %s%s", linea(v.ID), linea(v.Layout), linea(v.Name), propia)
		}
		for _, r := range t.Rules {
			p.di("Regla %s: %s pasa a %s", linea(r.Trigger), linea(nombres[r.Field]), linea(nombres[r.Option]))
		}
		p.di("%s", linea(t.URL))
	})
}

func (p *peticion) pintarItem(it tableroItemJSON) {
	ref := "borrador"
	if it.Issue != nil {
		ref = linea(it.Issue.Project) + "#" + strconv.Itoa(it.Issue.Number) + " (" + enClaro(it.Issue.State) + ")"
	}
	var vals []string
	for nombre, v := range it.Values {
		s, ok := v.Value.(string)
		if n, es := v.Value.(float64); es {
			s, ok = strconv.FormatFloat(n, 'f', -1, 64), true
		}
		if ok {
			vals = append(vals, linea(nombre)+"="+linea(s))
		}
	}
	sort.Strings(vals)
	p.di("%s", partes(linea(it.ID), ref, linea(it.Title), strings.Join(vals, ", ")))
}

func (p *peticion) tableroItems() error {
	ruta, err := p.tableroRuta("items")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["filtro"]; v != "" {
		q.Set("q", v)
	}
	if v := p.valores["orden"]; v != "" {
		q.Set("sort", v)
	}
	if p.marcas["desc"] {
		q.Set("order", "desc")
	}
	return lista(p, ruta, q, "No hay ítems.", p.pintarItem)
}

func (p *peticion) tableroArchivados() error {
	ruta, err := p.tableroRuta("archived")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	type archivado struct {
		ID      string `json:"id"`
		Project string `json:"project"`
		Number  int    `json:"number"`
		Title   string `json:"title"`
	}
	return lista(p, ruta, q, "No hay archivados.", func(a archivado) {
		p.di("%s  %s#%d  %s", linea(a.ID), linea(a.Project), a.Number, linea(a.Title))
	})
}

func (p *peticion) creado(metodo, ruta string, cuerpo any) error {
	return hecho(p, metodo, ruta, nil, cuerpo, func(t tableroJSON) { p.di("Tablero %d: %s", t.Number, linea(t.URL)) })
}

func (p *peticion) tableroCrear() error {
	ruta, err := p.orgRuta()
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
	in := map[string]any{"title": p.valores["titulo"], "description": texto}
	p.dados(in, [2]string{"visibilidad", "visibility"})
	return hecho(p, http.MethodPost, ruta, nil, in, func(t tableroJSON) {
		yo, org := terminalid.Nombre, linea(p.args[0])
		p.di("Tablero %d: %s", t.Number, linea(t.URL))
		p.di("Para llenarlo con los issues de un proyecto: %s tablero item buscar %s %d <proyecto> <búsqueda> (como is:open). Columnas y campos: %s tablero ver %s %d.",
			yo, org, t.Number, yo, org, t.Number)
		p.paraDeshacer("tablero cerrar", org, strconv.Itoa(t.Number))
	})
}

func (p *peticion) tableroCopiar() error {
	ruta, err := p.tableroRuta("copy")
	if err != nil {
		return err
	}
	return p.creado(http.MethodPost, ruta, map[string]any{"title": p.valores["titulo"], "drafts": p.marcas["borradores"], "issues": p.marcas["issues"]})
}

func (p *peticion) tableroEditar() error {
	ruta, err := p.tableroRuta()
	if err != nil {
		return err
	}
	in := map[string]any{}
	p.dados(in, [2]string{"titulo", "title"}, [2]string{"visibilidad", "visibility"})
	_, directo := p.valores["texto"]
	_, deArchivo := p.valores["texto-de"]
	if directo || deArchivo {
		texto, err := p.texto("texto", false)
		if err != nil {
			return err
		}
		in["description"] = texto
	}
	if v, hay := p.valores["archivar-dias"]; hay {
		dias, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return uso("--archivar-dias es un número de días (0 lo apaga).")
		}
		in["archive_after_days"] = dias
	}
	if len(in) == 0 {
		return uso("Di qué cambias: --titulo, --texto, --texto-de, --visibilidad o --archivar-dias.")
	}
	if v := p.valores["visto"]; v != "" {
		in["text_version"] = v
	}
	return p.creado(http.MethodPatch, ruta, in)
}

func (p *peticion) tableroCerrar() error  { return p.tableroEstado(true) }
func (p *peticion) tableroReabrir() error { return p.tableroEstado(false) }

func (p *peticion) tableroEstado(cerrado bool) error {
	ruta, err := p.tableroRuta()
	if err != nil {
		return err
	}
	return p.creado(http.MethodPatch, ruta, map[string]any{"closed": cerrado})
}

func (p *peticion) tableroItemNuevo() error {
	ruta, err := p.tableroRuta("items")
	if err != nil {
		return err
	}
	issue, titulo := p.valores["issue"], p.valores["titulo"]
	if (issue == "") == (titulo == "") {
		return uso("Pasa --issue o --titulo, uno de los dos.")
	}
	in := map[string]any{"issue": issue}
	if titulo != "" {
		texto, err := p.texto("texto", false)
		if err != nil {
			return err
		}
		in = map[string]any{"draft": map[string]any{"title": titulo, "body": texto}}
	}
	valores := map[string]string{}
	for _, par := range p.args[2:] {
		campo, valor, ok := strings.Cut(par, "=")
		if campo = strings.TrimSpace(campo); !ok || campo == "" {
			return uso("Cada campo se escribe campo=valor, por ejemplo Estado=\"En curso\".")
		}
		if _, ya := valores[campo]; ya {
			return uso("Cada campo va una sola vez.")
		}
		valores[campo] = valor
	}
	if len(valores) > 0 {
		in["values"] = valores
	}
	return hecho(p, http.MethodPost, ruta, nil, in, func(it tableroItemJSON) {
		p.pintarItem(it)
		if it.URL != "" {
			p.di("%s", linea(it.URL))
			p.di("Para ponerle columna o campos: %s tablero item valor %s %s %s CAMPO VALOR", terminalid.Nombre, linea(p.args[0]), linea(p.args[1]), linea(it.ID))
		}
		p.paraDeshacer("tablero item quitar", p.args[0], p.args[1], it.ID)
	})
}

func (p *peticion) tableroItemBuscar() error {
	ruta, err := p.tableroRuta("items", "matching")
	if err != nil {
		return err
	}
	in := map[string]any{"project": p.args[2], "query": p.args[3]}
	if p.marcas["simular"] {
		in["dry_run"] = true
	}
	return hecho(p, http.MethodPost, ruta, nil, in, func(d struct {
		Added     int   `json:"added"`
		Already   int   `json:"already"`
		Remaining int   `json:"remaining"`
		DryRun    bool  `json:"dry_run"`
		Numbers   []int `json:"numbers"`
	}) {
		if d.DryRun {
			p.di("Simulacro: no se añadió nada. Entrarían: %d %s. Ya están: %d. Quedarían: %d.", d.Added, numeros(d.Numbers), d.Already, d.Remaining)
			return
		}
		p.di("Añadidos: %d. Ya estaban: %d. Quedan: %d.", d.Added, d.Already, d.Remaining)
	})
}

// itemRuta es la ruta del ítem del tercer argumento.
func (p *peticion) itemRuta(sigue ...string) (string, error) {
	return p.tableroRuta(append([]string{"items", p.args[2]}, sigue...)...)
}

func (p *peticion) tableroItemValor() error {
	ruta, err := p.itemRuta("values", p.args[3])
	if err != nil {
		return err
	}
	return p.hechoTablero(http.MethodPut, ruta, map[string]any{"value": p.args[4]})
}

func (p *peticion) tableroItemMover() error {
	ruta, err := p.itemRuta("position")
	if err != nil {
		return err
	}
	if (p.valores["antes"] == "") == (p.valores["despues"] == "") {
		return uso("Pasa --antes o --despues, uno de los dos.")
	}
	return p.hechoTablero(http.MethodPut, ruta, map[string]any{"before": p.valores["antes"], "after": p.valores["despues"]})
}

func (p *peticion) tableroItemEditar() error {
	ruta, err := p.itemRuta()
	if err != nil {
		return err
	}
	in := map[string]any{}
	p.dados(in, [2]string{"titulo", "title"})
	_, directo := p.valores["texto"]
	_, deArchivo := p.valores["texto-de"]
	if directo || deArchivo {
		texto, err := p.texto("texto", false)
		if err != nil {
			return err
		}
		in["body"] = texto
	}
	if len(in) == 0 {
		return uso("Di qué cambias: --titulo, --texto o --texto-de.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, p.pintarItem)
}

func (p *peticion) tableroItemConvertir() error {
	ruta, err := p.itemRuta("convert")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta, nil, map[string]any{"project": p.args[3]}, p.pintarItem)
}

func (p *peticion) tableroItemCon(metodo string, sigue ...string) error {
	ruta, err := p.itemRuta(sigue...)
	if err != nil {
		return err
	}
	return p.hechoTablero(metodo, ruta, nil)
}

func (p *peticion) tableroItemArchivar() error {
	return p.tableroItemCon(http.MethodPut, "archived")
}

func (p *peticion) tableroItemDesarchivar() error {
	return p.tableroItemCon(http.MethodDelete, "archived")
}

func (p *peticion) tableroItemQuitar() error { return p.tableroItemCon(http.MethodDelete) }

func (p *peticion) tableroLote() error {
	ruta, err := p.tableroRuta("items", "bulk")
	if err != nil {
		return err
	}
	ids := separados(p.valores["items"])
	if len(ids) == 0 {
		return uso("Falta --items.")
	}
	in := map[string]any{"items": ids, "action": p.args[2]}
	p.dados(in, [2]string{"campo", "field"}, [2]string{"valor", "value"})
	if p.marcas["simular"] {
		in["dry_run"] = true
	}
	type falloLote struct {
		Ref   string `json:"ref"`
		Error string `json:"error"`
	}
	return enBloque(p, http.MethodPost, ruta, nil, in, func(r struct {
		Changed   int         `json:"changed"`
		Unchanged int         `json:"unchanged"`
		Failed    []falloLote `json:"failed"`
		DryRun    bool        `json:"dry_run"`
		Closes    []string    `json:"closes"`
	}) {
		if r.DryRun {
			p.di("Simulacro: no se cambió nada. Cambiarían %d, ya están así %d, fallarían %d.", r.Changed, r.Unchanged, len(r.Failed))
			if len(r.Closes) > 0 {
				p.di("Se cerrarían: %s", linea(strings.Join(r.Closes, " ")))
			}
		} else {
			p.di("Cambiados %d, ya estaban %d, fallaron %d.", r.Changed, r.Unchanged, len(r.Failed))
		}
		for _, f := range r.Failed {
			p.di("  %s: %s", linea(f.Ref), linea(f.Error))
		}
	})
}

func (p *peticion) tableroCampoCrear() error {
	ruta, err := p.tableroRuta("fields")
	if err != nil {
		return err
	}
	in := map[string]any{"name": p.args[2], "kind": p.valores["tipo"]}
	if v, ok := p.valores["opciones"]; ok {
		in["options"] = separados(v)
	}
	p.dados(in, [2]string{"inicio", "starts_on"})
	if err := p.enteros(in, [2]string{"dias", "days"}, [2]string{"cuantas", "count"}); err != nil {
		return err
	}
	return p.creadoEnTablero(ruta, in, "Para añadirle opciones: "+terminalid.Nombre+" tablero opcion crear ORG NÚMERO CAMPO NOMBRE")
}

// creadoEnTablero crea un campo, una opción o iteraciones y dice sus ids, que es lo que piden las órdenes siguientes.
func (p *peticion) creadoEnTablero(ruta string, cuerpo any, sigue string) error {
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(x struct {
		ID   string `json:"id"`
		URL  string `json:"url"`
		Data []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"data"` // las iteraciones añadidas
	}) {
		if x.ID != "" {
			p.di("Creado: id %s.", linea(x.ID))
		}
		for _, i := range x.Data {
			p.di("%s", partes(linea(i.ID), linea(i.Title)))
		}
		if x.URL != "" {
			p.di("%s", linea(x.URL))
		}
		p.di("%s", sigue)
	})
}

// campoHace llama a la ruta de un campo (el tercer argumento) y lo que sigue.
func (p *peticion) campoHace(metodo string, cuerpo any, sigue ...string) error {
	ruta, err := p.tableroRuta(append([]string{"fields", p.args[2]}, sigue...)...)
	if err != nil {
		return err
	}
	return p.hechoTablero(metodo, ruta, cuerpo)
}

// campoBorra borra un campo, una opción o una iteración; --valores confirma cuántos valores de ítems se pierden.
func (p *peticion) campoBorra(sigue ...string) error {
	ruta, err := p.tableroRuta(append([]string{"fields", p.args[2]}, sigue...)...)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v, ok := p.valores["valores"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return uso("--valores es un número.")
		}
		q.Set("confirm_values", v)
	}
	return hecho(p, http.MethodDelete, ruta, q, nil, func(struct{}) { p.di("Borrado.") })
}

func (p *peticion) tableroCampoRenombrar() error {
	return p.campoHace(http.MethodPatch, map[string]any{"name": p.args[3]})
}

func (p *peticion) tableroCampoBorrar() error { return p.campoBorra() }

func (p *peticion) tableroCampoLimite() error {
	n, err := strconv.Atoi(p.args[4])
	if err != nil || n < 0 {
		return uso("El límite es un número; 0 lo quita.")
	}
	return p.campoHace(http.MethodPut, map[string]any{"limits": map[string]int{p.args[3]: n}}, "limits")
}

func (p *peticion) tableroOpcionCrear() error {
	in := map[string]any{"name": p.args[3]}
	p.dados(in, [2]string{"color", "color"}, [2]string{"descripcion", "description"})
	ruta, err := p.tableroRuta("fields", p.args[2], "options")
	if err != nil {
		return err
	}
	return p.creadoEnTablero(ruta, in, "Para pasar un ítem a ella: "+terminalid.Nombre+" tablero item valor ORG NÚMERO ÍTEM CAMPO OPCIÓN")
}

func (p *peticion) tableroOpcionEditar() error {
	in := map[string]any{}
	p.dados(in, [2]string{"nombre", "name"}, [2]string{"color", "color"}, [2]string{"descripcion", "description"})
	if v, ok := p.valores["cierra"]; ok {
		if v != "si" && v != "no" {
			return uso("--cierra es si o no.")
		}
		in["closes_issue"] = v == "si"
	}
	if len(in) == 0 {
		return uso("Di qué cambias: --nombre, --color, --descripcion o --cierra.")
	}
	return p.campoHace(http.MethodPatch, in, "options", p.args[3])
}

func (p *peticion) tableroOpcionBorrar() error {
	return p.campoBorra("options", p.args[3])
}

func (p *peticion) tableroIteracionCrear() error {
	in := map[string]any{}
	if err := p.enteros(in, [2]string{"cuantas", "count"}); err != nil {
		return err
	}
	ruta, err := p.tableroRuta("fields", p.args[2], "iterations")
	if err != nil {
		return err
	}
	return p.creadoEnTablero(ruta, in, "Para poner un ítem en una: "+terminalid.Nombre+" tablero item valor ORG NÚMERO ÍTEM CAMPO ITERACIÓN")
}

func (p *peticion) tableroIteracionEditar() error {
	in := map[string]any{}
	p.dados(in, [2]string{"titulo", "title"}, [2]string{"inicio", "starts_on"})
	if err := p.enteros(in, [2]string{"dias", "days"}); err != nil {
		return err
	}
	if len(in) == 0 {
		return uso("Di qué cambias: --titulo, --inicio o --dias.")
	}
	return p.campoHace(http.MethodPatch, in, "iterations", p.args[3])
}

func (p *peticion) tableroIteracionBorrar() error {
	return p.campoBorra("iterations", p.args[3])
}

func (p *peticion) tableroReglaPoner() error {
	ruta, err := p.tableroRuta("rules", p.args[2])
	if err != nil {
		return err
	}
	return p.hechoTablero(http.MethodPut, ruta, map[string]any{"field": p.args[3], "option": p.args[4]})
}

func (p *peticion) tableroReglaQuitar() error {
	ruta, err := p.tableroRuta("rules", p.args[2])
	if err != nil {
		return err
	}
	return p.hechoTablero(http.MethodDelete, ruta, nil)
}

func (p *peticion) vistas() string {
	if p.marcas["propia"] {
		return "my-views"
	}
	return "views"
}

func (p *peticion) vistaCuerpo() map[string]any {
	in := map[string]any{}
	p.dados(in, [2]string{"nombre", "name"}, [2]string{"filtro", "filter"}, [2]string{"orden", "sort"}, [2]string{"agrupar", "group"},
		[2]string{"campo", "field"}, [2]string{"fechas", "dates"}, [2]string{"inicio", "start"}, [2]string{"escala", "scale"})
	if v, ok := p.valores["columnas"]; ok {
		in["columns"] = separados(v)
	}
	if p.marcas["desc"] {
		in["desc"] = true
	}
	return in
}

func (p *peticion) tableroVistaCrear() error {
	ruta, err := p.tableroRuta(p.vistas())
	if err != nil {
		return err
	}
	in := p.vistaCuerpo()
	in["name"], in["layout"] = p.args[2], p.valores["tipo"]
	return hecho(p, http.MethodPost, ruta, nil, in, func(v struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}) {
		p.di("Creada la vista %s.", linea(v.ID))
		if v.URL != "" {
			p.di("%s", linea(v.URL))
			p.di("Para que sea la que se te abre: %s tablero vista elegir %s %s %s", terminalid.Nombre, linea(p.args[0]), linea(p.args[1]), linea(v.ID))
		}
	})
}

func (p *peticion) tableroVistaEditar() error {
	ruta, err := p.tableroRuta(p.vistas(), p.args[2])
	if err != nil {
		return err
	}
	in := p.vistaCuerpo()
	if len(in) == 0 {
		return uso("Di qué cambias de la vista.")
	}
	return p.hechoTablero(http.MethodPatch, ruta, in)
}

func (p *peticion) tableroVistaBorrar() error {
	ruta, err := p.tableroRuta(p.vistas(), p.args[2])
	if err != nil {
		return err
	}
	return p.hechoTablero(http.MethodDelete, ruta, nil)
}

func (p *peticion) tableroVistaElegir() error {
	ruta, err := p.tableroRuta("default-view")
	if err != nil {
		return err
	}
	id := p.args[2]
	if id == "ninguna" {
		id = ""
	}
	return p.hechoTablero(http.MethodPut, ruta, map[string]any{"view": id})
}
