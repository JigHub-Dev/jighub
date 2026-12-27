package terminal

// Las etiquetas de git tras «jh subir»: cada una queda como marcador fijo en el @N que tiene justo su contenido. jig no las
// lleva, así que el @N se saca de su registro, que guarda el SHA de cada confirmación subida. La que no tiene un @N así se
// nombra con el motivo. Se puede repetir: los marcadores que ya están no se tocan.

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// maxEtiquetasPorVez son las que se ponen en una vez: cada una es una petición. Repetir sigue con las que falten.
const maxEtiquetasPorVez = 200

var (
	reNoDeMarcador = regexp.MustCompile(`[^a-z0-9._-]`)
	reMarcador     = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
)

// nombreDeMarcador es el de una etiqueta como lo admite jig, con la regla de la migración: minúsculas, «._-» y empezando
// por letra («1.0» queda «v1.0»). «» si no queda nada que sirva.
func nombreDeMarcador(etiqueta string) string {
	n := reNoDeMarcador.ReplaceAllString(strings.ToLower(etiqueta), "-")
	if n != "" && (n[0] < 'a' || n[0] > 'z') {
		n = "v" + n
	}
	n = n[:min(len(n), 64)]
	if !reMarcador.MatchString(n) {
		return ""
	}
	return n
}

type etiquetaDeGit struct {
	nombre, commit string // commit «»: apunta a un archivo o un árbol
	enRama         bool   // su confirmación está en la historia que se sube
}

// etiquetasDeGit son las del repositorio, de la más nueva a la más vieja.
func (p *peticion) etiquetasDeGit(r repoLocal) ([]etiquetaDeGit, error) {
	out, err := salidaGit(p.ctx, r.raiz, "for-each-ref", "--sort=-creatordate",
		"--format=%(refname:strip=2)%09%(objecttype)%09%(objectname)%09%(*objecttype)%09%(*objectname)", "refs/tags/")
	if err != nil {
		return nil, err
	}
	// --merged solo admite etiquetas de confirmaciones: las demás no salen.
	dentro, err := salidaGit(p.ctx, r.raiz, "for-each-ref", "--merged="+r.sha, "--format=%(refname:strip=2)", "refs/tags/")
	if err != nil {
		return nil, err
	}
	enRama := map[string]bool{}
	for l := range strings.Lines(dentro) {
		enRama[strings.TrimRight(l, "\n")] = true
	}
	var v []etiquetaDeGit
	for l := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(l, "\n"), "\t")
		for len(f) < 5 {
			f = append(f, "")
		}
		e := etiquetaDeGit{nombre: f[0], enRama: enRama[f[0]]}
		switch {
		case f[1] == "commit":
			e.commit = f[2]
		case f[3] == "commit":
			e.commit = f[4]
		}
		v = append(v, e)
	}
	return v, nil
}

// porPaginaDeLog es lo más que jig da de su registro de una vez.
const porPaginaDeLog = 1000

// cambiosDeOrigen es en qué @N quedó cada confirmación subida. Lee el registro por tramos, del más nuevo al más viejo, y
// para en cuanto están todas las que se buscan.
func (p *peticion) cambiosDeOrigen(remoto, proyecto string, buscan []string) (map[string]uint64, error) {
	m := map[string]uint64{}
	tramo := []string{}
	for {
		raw, err := p.jigNeutro(append([]string{"--server", remoto, "--project", proyecto, "log"}, append(tramo, "-n", strconv.Itoa(porPaginaDeLog))...)...)
		if err != nil {
			return nil, err
		}
		var r struct {
			Records []struct {
				Tx     uint64 `json:"tx"`
				Origen string `json:"origin_commit"`
				Git    string `json:"git_commit"`
			} `json:"records"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, errors.New("jig contestó un registro que no se entiende")
		}
		var desde uint64
		for _, x := range r.Records {
			sha := x.Origen
			if sha == "" {
				sha = x.Git
			}
			if sha != "" {
				m[sha] = x.Tx
			}
			if desde == 0 || x.Tx < desde {
				desde = x.Tx
			}
		}
		if desde <= 1 || !slices.ContainsFunc(buscan, func(c string) bool { return m[c] == 0 }) {
			return m, nil
		}
		tramo = []string{"@1..@" + strconv.FormatUint(desde-1, 10)}
	}
}

// marcadoresDe son los que el proyecto ya tiene, por nombre.
func (p *peticion) marcadoresDe(ruta string) (map[string]uint64, error) {
	hay := map[string]uint64{}
	q := url.Values{"limit": {"100"}}
	for range 100 {
		datos, err := p.api(http.MethodGet, ruta, q, nil)
		if err != nil {
			return nil, err
		}
		var pag pagina[struct {
			Name string `json:"name"`
			Tx   uint64 `json:"tx"`
		}]
		if json.Unmarshal(datos, &pag) != nil {
			return nil, fallo(salidaServidor, ilegibleRespuesta)
		}
		for _, m := range pag.Data {
			hay[strings.ToLower(m.Name)] = m.Tx
		}
		if pag.NextCursor == nil || *pag.NextCursor == "" || *pag.NextCursor == q.Get("cursor") {
			break
		}
		q.Set("cursor", *pag.NextCursor)
	}
	return hay, nil
}

// etiquetasSubidas es lo que se cuenta de las etiquetas al terminar.
type etiquetasSubidas struct {
	Puestas []string            `json:"placed,omitempty"`   // «v1.0 (@5)»
	Ya      int                 `json:"existing,omitempty"` // marcadores que ya estaban
	Fuera   map[string][]string `json:"left_out,omitempty"` // motivo → etiquetas
	Faltan  int                 `json:"pending,omitempty"`  // para la siguiente vez
	Fallo   string              `json:"error,omitempty"`
}

func (e *etiquetasSubidas) deja(motivo, etiqueta string) {
	if e.Fuera == nil {
		e.Fuera = map[string][]string{}
	}
	e.Fuera[motivo] = append(e.Fuera[motivo], linea(etiqueta))
}

// ponerEtiquetas deja las etiquetas de git como marcadores del proyecto. nil: no hay etiquetas. Nada de esto hace fallar la
// subida, que ya está hecha: lo que falle se dice.
func (p *peticion) ponerEtiquetas(r repoLocal, remoto string, destino proyectoSubido) *etiquetasSubidas {
	etiquetas, err := p.etiquetasDeGit(r)
	if err != nil {
		return &etiquetasSubidas{Fallo: "No se pudieron leer las etiquetas de git."}
	}
	if len(etiquetas) == 0 {
		return nil
	}
	res := &etiquetasSubidas{}
	ruta := "/api/v1/projects/" + url.PathEscape(destino.Org) + "/" + url.PathEscape(destino.Slug) + "/markers"
	hay, err := p.marcadoresDe(ruta)
	if err != nil {
		res.Fallo = err.Error()
		return res
	}
	var cambios map[string]uint64 // se pide solo si hay algo que poner
	deQuien := map[string]string{}
	puestas := 0
	for _, e := range etiquetas {
		nombre := nombreDeMarcador(e.nombre)
		switch {
		case nombre == "":
			res.deja("el nombre no sirve de marcador", e.nombre)
			continue
		case deQuien[nombre] != "":
			res.deja("su nombre de marcador queda igual que el de otra etiqueta", e.nombre)
			continue
		case e.commit == "":
			res.deja("no apunta a una confirmación", e.nombre)
			continue
		}
		deQuien[nombre] = e.nombre
		if _, ya := hay[nombre]; ya {
			res.Ya++
			continue
		}
		if !e.enRama {
			res.deja("apunta a algo que no está en la rama subida ("+linea(r.rama)+")", e.nombre)
			continue
		}
		if puestas >= maxEtiquetasPorVez {
			res.Faltan++
			continue
		}
		if cambios == nil {
			var buscan []string
			for _, x := range etiquetas {
				if x.enRama {
					buscan = append(buscan, x.commit)
				}
			}
			if cambios, err = p.cambiosDeOrigen(remoto, destino.JigProject, buscan); err != nil {
				res.Fallo = err.Error()
				return res
			}
		}
		tx := p.cambioDeEtiqueta(r, cambios, e.commit, res, e.nombre)
		if tx == 0 {
			continue
		}
		motivo := "Etiqueta de git «" + e.nombre + "»"
		if _, err := p.api(http.MethodPost, ruta, nil, map[string]any{"name": nombre, "kind": "fixed", "tx": tx, "reason": motivo}); err != nil {
			var f *falla
			if errors.As(err, &f) && f.estado >= 400 && f.estado < 500 && f.estado != http.StatusForbidden && f.estado != http.StatusUnauthorized && f.estado != http.StatusTooManyRequests {
				res.deja(linea(f.msg), e.nombre)
				continue
			}
			res.Fallo = err.Error() // sin permiso o sin servidor, las demás tampoco entrarían
			return res
		}
		puestas++
		res.Puestas = append(res.Puestas, linea(nombre)+" (@"+strconv.FormatUint(tx, 10)+")")
	}
	return res
}

// cambioDeEtiqueta es el @N con justo el contenido de esa confirmación; 0 si no lo hay, y queda anotado por qué.
func (p *peticion) cambioDeEtiqueta(r repoLocal, cambios map[string]uint64, commit string, res *etiquetasSubidas, etiqueta string) uint64 {
	if tx := cambios[commit]; tx != 0 {
		return tx
	}
	// Está en la historia sin @N propio: llegó dentro de una fusión, o no cambió nada respecto de la anterior.
	arbol, err := salidaGit(p.ctx, r.raiz, "rev-parse", commit+"^{tree}")
	if err == nil {
		principal, errPrincipal := salidaGit(p.ctx, r.raiz, "log", "--first-parent", "--format=%H %T", r.sha, "--")
		if errPrincipal == nil {
			for l := range strings.Lines(principal) {
				sha, t, _ := strings.Cut(strings.TrimSpace(l), " ")
				if t == arbol && cambios[sha] != 0 {
					return cambios[sha]
				}
			}
		}
	}
	res.deja("ningún @N tiene justo su contenido (llegó dentro de una fusión o junto con otros cambios)", etiqueta)
	return 0
}

// lineas es lo que se dice de las etiquetas al terminar.
func (e *etiquetasSubidas) lineas(proyecto string) []string {
	if e == nil {
		return nil
	}
	var out []string
	if len(e.Puestas) > 0 {
		out = append(out, fmt.Sprintf("Etiquetas de git puestas como marcadores (%d): %s", len(e.Puestas), algunas(e.Puestas, 10)))
	}
	for _, motivo := range slices.Sorted(maps.Keys(e.Fuera)) {
		out = append(out, fmt.Sprintf("Etiquetas sin marcador (%d), %s: %s", len(e.Fuera[motivo]), motivo, algunas(e.Fuera[motivo], 10)))
	}
	if e.Faltan > 0 {
		out = append(out, fmt.Sprintf("Faltan %d etiquetas por poner: repite la misma orden.", e.Faltan))
	}
	if e.Fallo != "" {
		out = append(out, fmt.Sprintf("No se pusieron todas las etiquetas: %s\nRepite la misma orden, o ponlas con «jh marcador crear %s <nombre> --cambio @N --motivo T».", limpiar(e.Fallo), proyecto))
	}
	return out
}
