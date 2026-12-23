// Package enlaceweb entiende las direcciones de la web de una instalación (lo que se copia del navegador). De aquí salen «jh leer»
// y la herramienta MCP read_link. No decide permisos ni pide nada: solo dice a qué apunta un enlace, y quien lo lee va siempre por
// /api/v1 con su propia sesión.
package enlaceweb

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Clase es a qué apunta un enlace.
type Clase string

// Las clases de enlace que se saben leer.
const (
	Proyecto     Clase = "proyecto"
	Archivo      Clase = "archivo"
	Carpeta      Clase = "carpeta"
	Cambio       Clase = "cambio"
	Cambios      Clase = "cambios"
	Comparacion  Clase = "comparacion"
	Propuesta    Clase = "propuesta"
	Propuestas   Clase = "propuestas"
	Issue        Clase = "issue"
	Issues       Clase = "issues"
	Discusion    Clase = "discusion"
	Discusiones  Clase = "discusiones"
	Pagina       Clase = "pagina"
	Paginas      Clase = "paginas"
	Tareas       Clase = "tareas"
	Ejecucion    Clase = "ejecucion"
	Ejecuciones  Clase = "ejecuciones"
	Verificacion Clase = "verificacion"
	Prueba       Clase = "prueba"
	Fragmento    Clase = "fragmento"
	Busqueda     Clase = "busqueda"
	Version      Clase = "version"
	Versiones    Clase = "versiones"
	Hito         Clase = "hito"
	Hitos        Clase = "hitos"
	Despliegue   Clase = "despliegue"
	Incidente    Clase = "incidente"
	Incidentes   Clase = "incidentes"
	Pendientes   Clase = "pendientes"
)

// Lo que se busca en una Busqueda (Enlace.Vista). Vacía con Proyecto: el código de ese proyecto.
const (
	EnCodigo      = "codigo"
	EnIssues      = "issues"
	EnCambios     = "cambios"
	EnWiki        = "wiki"
	EnDiscusiones = "discusiones"
)

// Enlace es a qué apunta una dirección, con lo que hace falta para pedirlo a la API.
type Enlace struct {
	Clase    Clase
	Proyecto string // «organización/proyecto»; vacío en lo que no es de un proyecto
	ID       string // número, @N, dirección de página, identificador, etiqueta o nombre de prueba
	Tronco   string // vacío: principal
	Cambio   string // el @N de una vista de código; vacío: la punta
	Ruta     string
	Lineas   string // «3-9» en una vista de código; «n12-n20» (n: después, o: antes) en un diff
	// Comparación: de Desde a Hasta. TroncoHasta solo va si son de troncos distintos; entonces Tronco es el de Desde.
	Desde, Hasta string
	TroncoHasta  string
	Revision     string // versión anterior de una página de la wiki
	Vista        string // subpágina: «sugerencias», «registro», «historia», «informe», o qué se busca
	Comentario   string // el de un #c-…
	Consulta     string // q=
	Filtros      map[string]string
}

var (
	// ErrOtroServidor es un enlace de otra instalación (o que no es una dirección completa).
	ErrOtroServidor = errors.New("no es un enlace de esta instalación")
	// ErrNoSeLee es una página de esta instalación que no se sabe leer fuera del navegador.
	ErrNoSeLee = errors.New("esa página no se lee fuera del navegador")
)

var (
	reProyecto = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*$`)
	reNumero   = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
	reID       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)
	reRef      = regexp.MustCompile(`^([A-Za-z0-9._~-]*)@([1-9][0-9]{0,9}|tip)$`)
	reLineas   = regexp.MustCompile(`^L([1-9][0-9]{0,8})(?:-L([1-9][0-9]{0,8}))?$`)
	reEnDiff   = regexp.MustCompile(`^[no][0-9]{1,9}(?:-[no]?[0-9]{1,9})?$`)
	reRango    = regexp.MustCompile(`^(?:([a-z0-9][a-z0-9._~-]*)@|@)?([0-9]{1,10})\.\.(?:([a-z0-9][a-z0-9._~-]*)@|@)?([0-9]{1,10})$`)
)

// Leer entiende «<servidor>/…», suelto, entre < > o dentro de un enlace en Markdown. servidor es el origen (esquema://host) de la
// instalación: un enlace de cualquier otro sitio es ErrOtroServidor.
func Leer(servidor, texto string) (Enlace, error) {
	var e Enlace
	texto = strings.TrimSpace(texto)
	if i := strings.LastIndex(texto, "]("); strings.HasPrefix(texto, "[") && i > 0 && strings.HasSuffix(texto, ")") {
		texto = texto[i+2 : len(texto)-1]
	}
	u, err := url.Parse(strings.Trim(texto, "<>"))
	origen := strings.ToLower(strings.TrimRight(servidor, "/"))
	if err != nil || origen == "" || u.User != nil || strings.ToLower(u.Scheme+"://"+u.Host) != origen {
		return e, ErrOtroServidor
	}
	var tramos []string
	if ruta := strings.Trim(u.EscapedPath(), "/"); ruta != "" {
		for _, t := range strings.Split(ruta, "/") {
			s, err := url.PathUnescape(t)
			if err != nil || s == "" || s == "." || s == ".." || strings.Contains(s, "/") || !limpio(s) {
				return e, ErrNoSeLee
			}
			tramos = append(tramos, s)
		}
	}
	q := u.Query()
	for _, valores := range q {
		for _, v := range valores {
			if !limpio(v) {
				return e, ErrNoSeLee
			}
		}
	}
	if len(tramos) == 0 {
		return e, ErrNoSeLee
	}
	if global(&e, tramos, q) {
		return e, nil
	}
	if len(tramos) < 2 || !reProyecto.MatchString(tramos[0]+"/"+tramos[1]) {
		return Enlace{}, ErrNoSeLee
	}
	e.Proyecto = tramos[0] + "/" + tramos[1]
	if t := q.Get("tronco"); t != "principal" {
		e.Tronco = t
	}
	if !deProyecto(&e, tramos[2:], q) {
		return Enlace{}, ErrNoSeLee
	}
	fragmento(&e, u.EscapedFragment())
	return e, nil
}

// limpio es que no lleve caracteres de control: de aquí salen consultas y rutas.
func limpio(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// global entiende lo que no es de un proyecto: los fragmentos y las búsquedas y bandejas de todos.
func global(e *Enlace, t []string, q url.Values) bool {
	busca := func(en string) bool {
		e.Clase, e.Vista, e.Consulta = Busqueda, en, strings.TrimSpace(q.Get("q"))
		return true
	}
	switch {
	case t[0] == "fragmentos" && len(t) >= 2 && reID.MatchString(t[1]):
		e.Clase, e.ID = Fragmento, t[1]
		if len(t) == 4 && t[2] == "archivo" {
			e.Ruta = t[3]
		} else if len(t) != 2 {
			return false
		}
		return true
	case len(t) == 1 && t[0] == "issues":
		return busca(EnIssues)
	case len(t) == 1 && t[0] == "propuestas":
		e.Clase = Pendientes
		return true
	case len(t) == 2 && t[0] == "buscar" && t[1] == "codigo":
		for _, k := range []string{"re", "may", "pal"} {
			if q.Get(k) != "" {
				e.filtro(k, q.Get(k))
			}
		}
		return busca(EnCodigo)
	case len(t) == 2 && t[0] == "buscar" && t[1] == "cambios":
		return busca(EnCambios)
	case len(t) == 1 && t[0] == "buscar" && q.Get("tipo") == EnWiki:
		return busca(EnWiki)
	case len(t) == 1 && t[0] == "buscar" && q.Get("tipo") == EnDiscusiones:
		return busca(EnDiscusiones)
	}
	return false
}

func (e *Enlace) filtro(nombre, valor string) {
	if valor == "" {
		return
	}
	if e.Filtros == nil {
		e.Filtros = map[string]string{}
	}
	e.Filtros[nombre] = valor
}

// deProyecto entiende lo que va detrás de /organización/proyecto.
func deProyecto(e *Enlace, t []string, q url.Values) bool {
	if len(t) == 0 {
		e.Clase = Proyecto
		return true
	}
	clase, resto := t[0], t[1:]
	n := len(resto)
	// lista es una página sin nada detrás.
	lista := func(c Clase) bool {
		e.Clase, e.Consulta = c, strings.TrimSpace(q.Get("q"))
		return true
	}
	numero := func(c Clase, s string) bool {
		e.Clase, e.ID = c, s
		return reNumero.MatchString(s)
	}
	id := func(c Clase, s string) bool {
		e.Clase, e.ID = c, s
		return reID.MatchString(s)
	}
	switch clase {
	case "archivo", "arbol", "crudo":
		return codigo(e, clase, resto, q)
	case "cambio":
		if n < 1 || n > 2 || !numero(Cambio, resto[0]) {
			return false
		}
		if n == 2 {
			e.Vista = resto[1]
			return e.Vista == "archivos" || e.Vista == "revision" || e.Vista == "pruebas" || e.Vista == "sugerencias"
		}
		e.Ruta = q.Get("archivo")
		return true
	case "comparar", "diff-rango":
		if n != 1 {
			return false
		}
		m := reRango.FindStringSubmatch(resto[0])
		if m == nil {
			return false
		}
		e.Clase, e.Ruta = Comparacion, strings.Trim(q.Get("ruta"), "/")
		desde, hasta := principal(m[1]), principal(m[3])
		e.Desde, e.Hasta, e.Tronco = m[2], m[4], desde
		if m[3] != "" && desde != hasta {
			e.TroncoHasta = hasta
			if hasta == "" {
				e.TroncoHasta = "principal"
			}
		}
		return true
	case "historia", "tronco":
		e.Clase = Cambios
		if clase == "historia" {
			e.Ruta = strings.Join(resto, "/")
		} else if n != 0 {
			return false
		}
		e.filtro("agente", q.Get("agente"))
		return true
	case "propuestas":
		if n == 0 {
			return lista(Propuestas)
		}
		if n > 2 || !numero(Propuesta, resto[0]) {
			return false
		}
		if n == 2 {
			e.Vista = resto[1]
			return e.Vista == "archivos" || e.Vista == "versiones" || e.Vista == "sugerencias"
		}
		e.Ruta = q.Get("archivo")
		return true
	case "issues":
		if n == 0 {
			return lista(Issues)
		}
		return n == 1 && numero(Issue, resto[0])
	case "discusiones":
		if n == 0 {
			e.filtro("categoria", q.Get("categoria"))
			return lista(Discusiones)
		}
		return n == 1 && numero(Discusion, resto[0])
	case "wiki":
		switch {
		case n == 0:
			return lista(Paginas)
		case resto[0] == "-" || resto[0] == "nueva":
			return false
		}
		e.Clase, e.ID = Pagina, resto[0]
		switch {
		case n == 1:
			return true
		case n == 2 && resto[1] == "historia":
			e.Vista = "historia"
			return true
		case n == 3 && resto[1] == "version":
			e.Revision = resto[2]
			return reNumero.MatchString(e.Revision)
		}
		return false
	case "tareas":
		switch {
		case n == 0:
			e.Clase = Tareas
			return true
		case resto[0] != "ejecuciones":
			return false
		case n == 1:
			e.Clase = Ejecuciones
			for _, k := range []string{"tarea", "estado", "quien", "cambio", "salio"} {
				e.filtro(k, strings.TrimSpace(q.Get(k)))
			}
			return true
		case n == 3 && resto[2] != "registro":
			return false
		case n > 3:
			return false
		}
		if n == 3 {
			e.Vista = "registro"
		}
		return id(Ejecucion, resto[1])
	case "verificacion":
		if n == 0 {
			e.Clase = Verificacion
			return true
		}
		e.Clase, e.ID = Prueba, strings.TrimSpace(q.Get("nombre"))
		return n == 1 && resto[0] == "prueba" && e.ID != ""
	case "buscar":
		e.Clase, e.Consulta = Busqueda, strings.TrimSpace(q.Get("q"))
		return n == 0
	case "versiones":
		if n == 0 {
			e.Clase = Versiones
			return true
		}
		e.Clase, e.ID = Version, resto[0]
		return n == 1 && resto[0] != "nueva" && resto[0] != "comparar" && !strings.HasPrefix(resto[0], "-")
	case "hitos":
		if n == 0 {
			e.Clase = Hitos
			return true
		}
		return n == 1 && id(Hito, resto[0])
	case "despliegues":
		return n == 1 && id(Despliegue, resto[0])
	case "incidentes":
		if n == 0 {
			e.Clase = Incidentes
			return true
		}
		if n == 2 && resto[1] == "informe" {
			e.Vista = "informe"
		} else if n != 1 {
			return false
		}
		return id(Incidente, resto[0])
	}
	return false
}

// principal es el nombre del tronco como lo pide la API: vacío para principal. «~» hace de «/» en las direcciones.
func principal(tronco string) string {
	if tronco == "principal" {
		return ""
	}
	return strings.ReplaceAll(tronco, "~", "/")
}

// codigo entiende «archivo|arbol|crudo/[tronco@N/]ruta».
func codigo(e *Enlace, clase string, resto []string, q url.Values) bool {
	if len(resto) > 0 {
		if m := reRef.FindStringSubmatch(resto[0]); m != nil {
			if m[1] != "" {
				e.Tronco = principal(m[1])
			}
			if m[2] != "tip" {
				e.Cambio = m[2]
			}
			resto = resto[1:]
		}
	}
	e.Clase, e.Ruta = Archivo, strings.Join(resto, "/")
	if clase == "arbol" {
		e.Clase = Carpeta
		return true
	}
	return e.Ruta != ""
}

// fragmento lee lo que va detrás de «#»: las líneas de un archivo, un comentario o el archivo (y las líneas) de un diff.
func fragmento(e *Enlace, f string) {
	if f == "" {
		return
	}
	if id, ok := strings.CutPrefix(f, "c-"); ok {
		if reID.MatchString(id) {
			e.Comentario = id
		}
		return
	}
	switch e.Clase {
	case Archivo:
		if m := reLineas.FindStringSubmatch(f); m != nil {
			e.Lineas = m[1]
			if m[2] != "" {
				e.Lineas += "-" + m[2]
			}
		}
	case Cambio, Propuesta, Comparacion:
		v, err := url.ParseQuery(f)
		if err != nil || v.Get("archivo") == "" || !limpio(v.Get("archivo")) {
			return
		}
		e.Ruta = v.Get("archivo")
		if l := v.Get("linea"); reEnDiff.MatchString(l) {
			e.Lineas = l
		}
	}
}
