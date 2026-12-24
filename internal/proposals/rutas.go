package proposals

import (
	"context"
	"fmt"
	"path"
	"strings"

	"golang.org/x/text/unicode/norm"

	"jighub/internal/jigd"
	"jighub/internal/reglaclaves"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

// Qué rutas puede escribir una versión (B8). Es la única comprobación y va en el servicio: vale igual para la web, la API,
// /mcp, las sugerencias y la puesta al día, y «Unir» la repite sobre la punta. Lo que se borra no se mira.
//
// La subida de archivos del navegador enseña además sus propios avisos archivo por archivo (internal/web/code_subir.go).

// pathProblem es por qué una ruta no se puede escribir.
type pathProblem struct{ Path, Why string }

// pathTree es el árbol de @tx contra el que se comprueban las rutas: cada carpeta se pide una vez.
type pathTree struct {
	s       *Service
	project string
	tx      uint64
	loaded  int             // bytes que tiene en la mano quien comprueba (readHolding)
	deleted map[string]bool // lo que la propia propuesta borra o mueve: no choca con nada
	dirs    map[string]*pathDir
}

type pathDir struct {
	byName map[string]jigd.TreeEntry
	byFold map[string][]string // nombre plegado -> nombres
}

func (t *pathTree) dir(ctx context.Context, dir string) (*pathDir, error) {
	if d, ok := t.dirs[dir]; ok {
		return d, nil
	}
	var tr jigd.Tree
	err := tope.Heavy.Await(ctx, waitWeight(t.loaded), func() (err error) {
		tr, err = t.s.jig.Tree(ctx, t.project, t.tx, dir)
		return err
	})
	if err != nil && !(dir == "" && jigd.IsNotFound(err)) { // un proyecto vacío no tiene raíz
		return nil, err
	}
	d := &pathDir{byName: map[string]jigd.TreeEntry{}, byFold: map[string][]string{}}
	for _, e := range tr.Entries {
		d.byName[e.Name] = e
		f := udiff.FoldPath(e.Name)
		d.byFold[f] = append(d.byFold[f], e.Name)
	}
	t.dirs[dir] = d
	return d, nil
}

// gone dice si la entrada desaparece con la propuesta: el archivo o enlace se borra, o la carpeta se queda sin archivos. De
// una carpeta solo cuentan los borrados de lo que sigue en el árbol: la punta puede haber cambiado desde la base.
func (t *pathTree) gone(ctx context.Context, full string, e jigd.TreeEntry) (bool, error) {
	if e.Kind != "dir" {
		return t.deleted[full], nil
	}
	n := 0
	for p := range t.deleted {
		if !strings.HasPrefix(p, full+"/") {
			continue
		}
		ok, err := t.has(ctx, p)
		if err != nil {
			return false, err
		}
		if ok {
			n++
		}
	}
	return e.Files > 0 && n >= e.Files, nil
}

// has dice si el árbol tiene un archivo o enlace justo en p. Solo pide carpetas que existen.
func (t *pathTree) has(ctx context.Context, p string) (bool, error) {
	segs := strings.Split(p, "/")
	dir := ""
	for i, seg := range segs {
		d, err := t.dir(ctx, dir)
		if err != nil {
			return false, err
		}
		e, ok := d.byName[seg]
		switch {
		case !ok:
			return false, nil
		case i == len(segs)-1:
			return e.Kind != "dir", nil
		case e.Kind != "dir":
			return false, nil
		}
		dir = path.Join(dir, seg)
	}
	return false, nil
}

// check mira una ruta contra el árbol. exists dice si ya hay un archivo exactamente en ella.
func (t *pathTree) check(ctx context.Context, p string) (why string, exists bool, err error) {
	segs := strings.Split(p, "/")
	dir := ""
	for i, seg := range segs {
		d, err := t.dir(ctx, dir)
		if err != nil {
			return "", false, err
		}
		here := path.Join(dir, seg)
		last := i == len(segs)-1
		e, ok := d.byName[seg]
		if ok && !last && e.Kind == "dir" { // se entra aunque la propuesta borre lo de dentro
			dir = here
			continue
		}
		gone := false
		if ok {
			if gone, err = t.gone(ctx, here, e); err != nil {
				return "", false, err
			}
		}
		if ok && !gone {
			switch {
			case e.Kind == "symlink":
				return fmt.Sprintf("«%s» es un enlace simbólico en el proyecto: no se escribe encima ni dentro.", here), false, nil
			case !last:
				return fmt.Sprintf("«%s» es un archivo, no una carpeta.", here), false, nil
			case e.Kind == "dir":
				return fmt.Sprintf("Ya hay una carpeta llamada «%s».", here), false, nil
			}
			return "", true, nil
		}
		// Desde aquí todo es nuevo. Los nombres se miran solo en lo nuevo: lo que ya está en el proyecto se puede modificar.
		if why := newNames(segs, i); why != "" {
			return why, false, nil
		}
		for _, other := range d.byFold[udiff.FoldPath(seg)] {
			if other == seg {
				continue
			}
			full := path.Join(dir, other)
			gone, err := t.gone(ctx, full, d.byName[other])
			if err != nil {
				return "", false, err
			}
			if !gone {
				return fmt.Sprintf("En el proyecto ya está «%s», que solo se diferencia en mayúsculas o acentos: en macOS y Windows serían lo mismo.", full), false, nil
			}
		}
		return "", false, nil
	}
	return "", false, nil
}

// maxDepth es cuántos tramos admite una ruta nueva: cada carpeta que existe es una petición a jigd.
const maxDepth = 64

// pathName es lo que no se admite en una ruta, haya lo que haya en el proyecto.
func pathName(rule reglaclaves.Rule, p string) string {
	if err := udiff.ValidPath(p); err != nil {
		return err.Error()
	}
	if rule.Blocks(p) {
		return rule.Why(p) // si no, la propuesta se crearía y fallaría al unirla
	}
	return ""
}

// newNames es lo que no se admite en los tramos que la propuesta crea: los de segs desde from.
func newNames(segs []string, from int) string {
	if len(segs) > maxDepth {
		return fmt.Sprintf("Tiene demasiadas carpetas: una ruta nueva admite hasta %d niveles.", maxDepth)
	}
	for _, seg := range segs[from:] {
		// «jig.toml» tal cual se puede proponer; sus variantes no: en el disco de quien mantiene serían ese archivo, que
		// decide qué órdenes se ejecutan, sin que jig ni jighub lo traten como tal.
		switch {
		case seg != "jig.toml" && udiff.CanonicalName(seg) == "jig.toml":
			return fmt.Sprintf("«%s» se confunde con jig.toml, que decide qué órdenes se ejecutan: usa exactamente «jig.toml» u otro nombre.", seg)
		case strings.TrimSpace(seg) != seg:
			return "Una carpeta o el archivo empieza o termina con un espacio."
		case strings.HasSuffix(seg, "."):
			return "Una carpeta o el archivo termina con un punto, que Windows quita."
		}
	}
	return ""
}

// pathProblems comprueba, contra el árbol de @tx, las rutas que escriben los cambios.
func (s *Service) pathProblems(ctx context.Context, project string, tx uint64, changes []Change, loaded int) ([]pathProblem, error) {
	t := &pathTree{s: s, project: project, tx: tx, loaded: loaded, deleted: map[string]bool{}, dirs: map[string]*pathDir{}}
	rule := reglaclaves.For(ctx, s.jig, project)
	for _, c := range changes {
		if c.Op == "delete" {
			t.deleted[norm.NFC.String(c.Path)] = true
		}
		if c.OldPath != "" {
			t.deleted[norm.NFC.String(c.OldPath)] = true
		}
	}
	type written struct {
		path   string
		exists bool
	}
	files := map[string]written{} // ruta plegada de cada archivo que se escribe
	dirs := map[string]written{}  // ruta plegada de cada una de sus carpetas
	var out []pathProblem
	for _, c := range changes {
		if c.Op == "delete" {
			continue
		}
		p := norm.NFC.String(c.Path) // una versión guardada puede venir en NFD; jig y el árbol van en NFC
		if why := pathName(rule, p); why != "" {
			out = append(out, pathProblem{c.Path, why})
			continue
		}
		why, exists, err := t.check(ctx, p)
		if err != nil {
			return nil, err
		}
		if why != "" {
			out = append(out, pathProblem{c.Path, why})
			continue
		}
		// Entre las propias rutas de la propuesta. Dos archivos que ya estaban así en el proyecto no son cosa de ella.
		w := written{p, exists}
		folded := udiff.FoldPath(p)
		if o, ok := files[folded]; ok && !(o.exists && exists) {
			why = fmt.Sprintf("Choca con «%s», de la misma propuesta: solo se diferencian en mayúsculas o acentos.", o.path)
		} else if o, ok := dirs[folded]; ok {
			why = fmt.Sprintf("Es un archivo, pero «%s/» es una carpeta de la misma propuesta.", o.path)
		}
		for dir := path.Dir(p); why == "" && dir != "."; dir = path.Dir(dir) {
			key := udiff.FoldPath(dir)
			if o, ok := files[key]; ok {
				why = fmt.Sprintf("Necesita la carpeta «%s/», pero «%s» es un archivo de la misma propuesta.", dir, o.path)
			} else if o, ok := dirs[key]; ok && o.path != dir && !(o.exists && exists) {
				why = fmt.Sprintf("Las carpetas «%s/» y «%s/» de la misma propuesta solo se diferencian en mayúsculas o acentos.", dir, o.path)
			} else if !ok {
				dirs[key] = written{dir, exists}
			}
		}
		if why != "" {
			out = append(out, pathProblem{c.Path, why})
			continue
		}
		files[folded] = w
	}
	return out, nil
}

// checkPaths rechaza la versión entera si alguna de sus rutas no se puede escribir.
func (s *Service) checkPaths(ctx context.Context, project string, tx uint64, changes []Change, loaded int) error {
	return s.refusePaths(ctx, "No se puede proponer.", project, tx, changes, loaded)
}

// refusePaths es checkPaths diciendo con lead qué es lo que no se puede hacer («Traer» no es proponer).
func (s *Service) refusePaths(ctx context.Context, lead, project string, tx uint64, changes []Change, loaded int) error {
	bad, err := s.pathProblems(ctx, project, tx, changes, loaded)
	if err != nil || len(bad) == 0 {
		return err
	}
	const shown = 5
	var msg []string
	for _, b := range bad[:min(len(bad), shown)] {
		msg = append(msg, fmt.Sprintf("«%s»: %s", b.Path, b.Why))
	}
	if n := len(bad) - shown; n > 0 {
		msg = append(msg, fmt.Sprintf("Y %d rutas más.", n))
	}
	return fail("%s %s", lead, strings.Join(msg, " "))
}
