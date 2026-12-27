package terminal

// Lo que se escribe de memoria y aquí se llama de otra forma: otro verbo («issue crear»), la lista en singular
// («issue listar»), las palabras al revés («crear proyecto») o el verbo solo («cerrar»). Como lo de gh (de_gh.go), no son
// alias: no corre nada, solo dice cuál es la orden. Lo escrito no se repite.

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/terminalid"
)

var palabrasDeListar = []string{"listar", "lista", "list", "ls", "todos", "todas"}

var verbosDeOtraForma = map[string]string{
	"crear": "abrir", "create": "abrir", "nuevo": "abrir", "nueva": "abrir", "new": "abrir", "add": "abrir",
	"show": "ver", "view": "ver", "mostrar": "ver", "leer": "ver",
	"comment": "comentar", "close": "cerrar", "reopen": "reabrir", "edit": "editar",
	"merge": "unir", "fusionar": "unir", "mergear": "unir",
	"delete": "borrar", "eliminar": "borrar",
}

// frasesDeOtraForma son las que no salen de cambiar un verbo: cuál es la orden y lo que además hay que saber.
var frasesDeOtraForma = map[string]struct{ ruta, como string }{
	"propuesta aprobar":       {"propuesta revisar", "El visto bueno se da con --version V --visto-bueno."},
	"propuesta approve":       {"propuesta revisar", "El visto bueno se da con --version V --visto-bueno."},
	"propuesta rechazar":      {"propuesta revisar", "Para pedir cambios: --version V --pide-cambios --texto T. Para cerrarla sin unir es «propuesta cerrar»."},
	"propuesta pedir-cambios": {"propuesta revisar", "Se piden con --version V --pide-cambios --texto T."},
	"propuesta pedir":         {"propuesta revisar", "Para pedir cambios: --version V --pide-cambios --texto T. Para pedir a alguien que revise es «propuesta revisores --poner»."},
	"issue buscar":            {"buscar-issues", "Para un solo proyecto, proyecto:org/nombre dentro de la consulta, o «issues org/proyecto --buscar Q»."},
	"propuesta buscar":        {"buscar-issues", "Con is:propuesta en la consulta salen solo las propuestas."},
	"aviso leer":              {"aviso visto", ""},
	"aviso leido":             {"aviso visto", ""},
}

var sueltasDeOtraForma = map[string]string{
	"login": "entrar", "logout": "salir", "whoami": "quien",
	"inbox": "avisos", "notificaciones": "avisos", "notifications": "avisos",
}

// deOtraForma es el fallo que dice la orden de jh para `palabras`; nil si no se reconocen.
func deOtraForma(todas []orden, palabras []string) error {
	if len(palabras) == 0 {
		return nil
	}
	bajas := make([]string, len(palabras))
	for i, x := range palabras {
		bajas[i] = strings.ToLower(x)
	}
	es := func(ruta, como string) error {
		suya, ok := buscarOrden(todas, ruta)
		if !ok {
			return nil
		}
		que := "Aquí es «" + terminalid.Nombre + " " + ruta + "»."
		if como != "" {
			que += " " + como
		}
		return malLlamada(suya, que)
	}
	hay := func(ruta string) bool { _, ok := buscarOrden(todas, ruta); return ok }
	// La lista de algo se llama en plural («issues»); la de la cola, «cola ver».
	lista := func(cosa string) string {
		for _, ruta := range []string{cosa + "s", cosa + "es", cosa, cosa + " lista", cosa + " ver"} {
			if hay(ruta) {
				return ruta
			}
		}
		return ""
	}
	if len(bajas) >= 2 {
		a, b := bajas[0], bajas[1]
		if (a != palabras[0] || b != palabras[1]) && hay(a+" "+b) {
			return es(a+" "+b, "Las órdenes van en minúsculas.")
		}
		if f, ok := frasesDeOtraForma[a+" "+b]; ok {
			return es(f.ruta, f.como)
		}
		grupo, _ := comienzo(todas, []string{a})
		if grupo == 1 && slices.Contains(palabrasDeListar, b) {
			// «cosa ver» pide decir cuál: solo es la lista si no hay plural (la cola).
			if ruta := lista(a); ruta != "" {
				return es(ruta, "")
			}
		}
		if slices.Contains(palabrasDeListar, a) {
			if ruta := lista(b); ruta != "" {
				return es(ruta, "")
			}
		}
		if v := verbosDeOtraForma[b]; v != "" && hay(a+" "+v) {
			return es(a+" "+v, "")
		}
		if hay(b + " " + a) {
			return es(b+" "+a, "")
		}
		if v := verbosDeOtraForma[a]; v != "" && hay(b+" "+v) {
			return es(b+" "+v, "")
		}
	}
	primera := bajas[0]
	if primera != palabras[0] && hay(primera) {
		return es(primera, "Las órdenes van en minúsculas.")
	}
	if ruta := sueltasDeOtraForma[primera]; ruta != "" {
		return es(ruta, "")
	}
	// Un verbo suelto («cerrar», «comentar»): va detrás de aquello de lo que es.
	if grupo, _ := comienzo(todas, []string{primera}); grupo > 0 {
		return nil
	}
	verbo := primera
	if v := verbosDeOtraForma[verbo]; v != "" {
		verbo = v
	}
	var deQue []string
	for _, cosa := range []string{"issue", "propuesta", "proyecto", "cambio", "discusion", "hito", "etiqueta", "version"} {
		if hay(cosa + " " + verbo) {
			deQue = append(deQue, terminalid.Nombre+" "+cosa+" "+verbo)
		}
	}
	if len(deQue) == 0 {
		return nil
	}
	return uso("Falta decir de qué: " + strings.Join(deQue, ", ") + ". Detalle de una: " + terminalid.Nombre + " ayuda <orden>.")
}

// otrasOpciones son las que se escriben de memoria, con las de aquí que dicen lo mismo, por preferencia.
var otrasOpciones = map[string][]string{
	"body": {"texto"}, "comentario": {"texto", "comentar"}, "comment": {"comentar", "texto"},
	"mensaje": {"texto", "motivo"}, "message": {"texto", "motivo"}, "cuerpo": {"texto"},
	"descripcion": {"texto"}, "description": {"descripcion", "texto"}, "body-file": {"texto-de"}, "title": {"titulo"},
	"approve": {"visto-bueno"}, "aprobar": {"visto-bueno"}, "aprobado": {"visto-bueno"},
	"request-changes": {"pide-cambios"}, "pedir-cambios": {"pide-cambios"}, "pedir": {"pide-cambios"},
	"label": {"etiquetas", "etiqueta", "poner"}, "labels": {"etiquetas", "etiqueta", "poner"},
	"assignee": {"responsables", "responsable"}, "reason": {"motivo"}, "state": {"estado"}, "limit": {"limite"},
	"timeout": {"max"}, "plazo": {"max"}, "project": {"proyecto"}, "repo": {"proyecto"}, "en": {"proyecto"}, "search": {"buscar"}, "version-de": {"de"},
	"quitar": {"borrar"}, "remove": {"borrar", "quitar"}, "delete": {"borrar"},
}

// ordenesDeUnNumero son las que revisan lo que ya entró o quedó retenido: con el número de una propuesta no hacen nada.
var ordenesDeUnNumero = []string{"revisar", "aprobar", "rechazar"}

// siEraUnaPropuesta añade a un «no existe» o «no puedes» de esas órdenes qué orden va si el número es el de una propuesta:
// un cambio (@N), una aprobación retenida y una propuesta (#N) se revisan con órdenes distintas.
func (p *peticion) siEraUnaPropuesta(err error) error {
	var f *falla
	if !slices.Contains(ordenesDeUnNumero, p.orden) || len(p.args) < 2 || !errors.As(err, &f) ||
		(f.estado != http.StatusNotFound && f.estado != http.StatusForbidden) {
		return err
	}
	n, mal := numero(strings.TrimPrefix(p.args[1], "#"), "El número")
	if mal != nil { // «@12» o un identificador: no se confunde con una propuesta
		return err
	}
	otra := *f
	otra.msg += fmt.Sprintf(p.tr("\nSi %d es una propuesta, su visto bueno es otra orden: %s propuesta revisar %s %d --version V --visto-bueno (o --pide-cambios --texto T)."),
		n, terminalid.Nombre, linea(p.args[0]), n)
	return &otra
}

// pistaDeSobra dice dónde va lo que sobra, cuando se puede saber.
func pistaDeSobra(o orden, sueltos []string) string {
	if slices.ContainsFunc(sueltos, func(s string) bool { return slices.Contains(palabrasDeListar, s) }) && o.mas == 0 && strings.HasSuffix(o.ruta, "s") {
		return " «" + terminalid.Nombre + " " + o.ruta + "» ya lista: quita esa palabra."
	}
	switch o.args {
	case "<texto>", "<consulta>", "<nombre>": // una búsqueda: lo demás son palabras sueltas o el proyecto
		if slices.ContainsFunc(sueltos, reProyecto.MatchString) {
			switch {
			case slices.Contains(o.valores, "proyecto"):
				return " El proyecto va con --proyecto org/proyecto."
			case slices.Contains(o.valores, "en"):
				return " El proyecto va con --en org/proyecto."
			case o.args == "<consulta>":
				return " El proyecto va dentro de la consulta: proyecto:org/nombre."
			}
		}
		return " Si lo que buscas lleva espacios, va entre comillas."
	}
	switch {
	case slices.Contains(o.valores, "titulo") && slices.Contains(o.valores, "texto"):
		return " El título va en --titulo y el texto en --texto, entre comillas."
	case slices.Contains(o.valores, "texto"):
		return " Lo que escribes va en --texto, entre comillas (o --texto-de ARCHIVO)."
	}
	return ""
}
