package enlaceweb

import (
	"regexp"
	"slices"
	"strings"
)

// reTramo es «ruta:12» o «ruta:12-30».
var reTramo = regexp.MustCompile(`^(.+):([1-9][0-9]{0,8})(?:-([1-9][0-9]{0,8}))?$`)

// conNombre son las palabras que piden otra detrás: «issue 7», «pagina inicio».
var conNombre = []string{"buscar", "despliegue", "discusion", "ejecucion", "hito", "incidente", "issue", "pagina", "propuesta", "version"}

// LlevaNombre dice si lo que se abre con esa palabra necesita otra detrás.
func LlevaNombre(que string) bool { return slices.Contains(conNombre, que) }

// Nombrado entiende lo que se nombra en la terminal o en una herramienta: que es «», «@12», «v1@3..@9», «#7», «issues», una ruta
// (con «:3-9») o una palabra de LlevaNombre, y entonces cual es su número o su nombre. cambio y tronco fijan la ruta.
func Nombrado(proyecto, que, cual, cambio, tronco string) (Enlace, bool) {
	e := Enlace{Proyecto: proyecto, Tronco: principal(tronco)}
	if !reProyecto.MatchString(proyecto) {
		return Enlace{}, false
	}
	con := func(c Clase) (Enlace, bool) {
		e.Clase = c
		return e, true
	}
	numerado := func(c Clase, s string) (Enlace, bool) {
		s = strings.TrimPrefix(s, "#")
		if !reNumero.MatchString(s) {
			return Enlace{}, false
		}
		e.ID = s
		return con(c)
	}
	nombrado := func(c Clase) (Enlace, bool) {
		if cual == "" || cual == "." || cual == ".." || strings.Contains(cual, "/") || !limpio(cual) {
			return Enlace{}, false
		}
		e.ID = cual
		return con(c)
	}
	switch que {
	case "issue":
		return numerado(Issue, cual)
	case "propuesta":
		return numerado(Propuesta, cual)
	case "discusion":
		return numerado(Discusion, cual)
	case "pagina":
		return nombrado(Pagina)
	case "ejecucion":
		return nombrado(Ejecucion)
	case "version":
		return nombrado(Version)
	case "hito":
		return nombrado(Hito)
	case "despliegue":
		return nombrado(Despliegue)
	case "incidente":
		return nombrado(Incidente)
	case "buscar":
		if cual == "" || !limpio(cual) {
			return Enlace{}, false
		}
		e.Consulta = cual
		return con(Busqueda)
	}
	if cual != "" || !limpio(que) {
		return Enlace{}, false
	}
	switch que {
	case "":
		return con(Proyecto)
	case "issues":
		return con(Issues)
	case "propuestas":
		return con(Propuestas)
	case "discusiones":
		return con(Discusiones)
	case "versiones":
		return con(Versiones)
	case "verificacion":
		return con(Verificacion)
	}
	if strings.HasPrefix(que, "#") {
		return numerado(Issue, que)
	}
	if desde, hasta, rango := strings.Cut(que, ".."); rango {
		a, at, okA := punto(desde)
		b, bt, okB := punto(hasta)
		if okA && okB {
			if at == "" {
				at = tronco
			}
			if bt == "" {
				bt = at
			}
			e.Desde, e.Hasta, e.Tronco = a, b, principal(at)
			if principal(at) != principal(bt) {
				e.TroncoHasta = bt
			}
			return con(Comparacion)
		}
	}
	if n, t, ok := punto(que); ok {
		e.ID = n
		if t != "" {
			e.Tronco = principal(t)
		}
		return con(Cambio)
	}
	ruta, desde, hasta := que, "", ""
	if m := reTramo.FindStringSubmatch(que); m != nil {
		ruta, desde, hasta = m[1], m[2], m[3]
	}
	if ruta == "." {
		ruta = ""
	}
	ruta = strings.TrimPrefix(ruta, "./")
	carpeta := ruta == "" || strings.HasSuffix(ruta, "/")
	e.Ruta = strings.Trim(ruta, "/")
	if slices.Contains(strings.Split(e.Ruta, "/"), "..") {
		return Enlace{}, false
	}
	if cambio != "" {
		n := strings.TrimPrefix(cambio, "@")
		if !reNumero.MatchString(n) {
			return Enlace{}, false
		}
		e.Cambio = n
	}
	if carpeta {
		return con(Carpeta)
	}
	e.Lineas = desde
	if hasta != "" && hasta != desde {
		e.Lineas += "-" + hasta
	}
	return con(Archivo)
}

// punto lee «@N» o «tronco@N».
func punto(s string) (n, tronco string, ok bool) {
	tronco, n, ok = strings.Cut(s, "@")
	if !ok || !reNumero.MatchString(n) {
		return "", "", false
	}
	return n, tronco, true
}
