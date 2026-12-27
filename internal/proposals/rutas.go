package proposals

import (
	"context"
	"path"
	"strings"

	"golang.org/x/text/unicode/norm"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/reglaclaves"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

// Qué rutas puede escribir una versión (B8). Es la única comprobación y va en el servicio: vale igual para la web, la API,
// /mcp, las sugerencias y la puesta al día, y «Unir» la repite sobre la punta. Lo que se borra no se mira.
//
// La subida de archivos del navegador enseña además sus propios avisos archivo por archivo (internal/web/code_subir.go).

// pathProblem es por qué una ruta no se puede escribir.
type pathProblem struct {
	Path, Why string
	dicho     saying // Why en el idioma de quien lo lee
}

// saying es un motivo que se dice en el idioma de ctx; nil es que no hay ninguno.
type saying func(context.Context) string

func says(t idioma.Texto) saying { return t.T }

func says1[A any](t idioma.Con1[A], a A) saying {
	return func(ctx context.Context) string { return t.T(ctx, a) }
}

func says2[A, B any](t idioma.Con2[A, B], a A, b B) saying {
	return func(ctx context.Context) string { return t.T(ctx, a, b) }
}

// es es el motivo en español, que es lo que leen la API, MCP y jh.
func (s saying) es() string {
	if s == nil {
		return ""
	}
	return s(idioma.Con(context.Background(), "es"))
}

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
func (t *pathTree) check(ctx context.Context, p string) (why saying, exists bool, err error) {
	segs := strings.Split(p, "/")
	dir := ""
	for i, seg := range segs {
		d, err := t.dir(ctx, dir)
		if err != nil {
			return nil, false, err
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
				return nil, false, err
			}
		}
		if ok && !gone {
			switch {
			case e.Kind == "symlink":
				return says1(textos.RevisionTroncoRutaEsEnlace, here), false, nil
			case !last:
				return says1(textos.RevisionTroncoRutaNoEsCarpeta, here), false, nil
			case e.Kind == "dir":
				return says1(textos.RevisionTroncoRutaYaHayCarpeta, here), false, nil
			}
			return nil, true, nil
		}
		// Desde aquí todo es nuevo. Los nombres se miran solo en lo nuevo: lo que ya está en el proyecto se puede modificar.
		if why := newNames(segs, i); why != nil {
			return why, false, nil
		}
		for _, other := range d.byFold[udiff.FoldPath(seg)] {
			if other == seg {
				continue
			}
			full := path.Join(dir, other)
			gone, err := t.gone(ctx, full, d.byName[other])
			if err != nil {
				return nil, false, err
			}
			if !gone {
				return says1(textos.RevisionTroncoRutaSoloCambiaLetras, full), false, nil
			}
		}
		return nil, false, nil
	}
	return nil, false, nil
}

// maxDepth es cuántos tramos admite una ruta nueva: cada carpeta que existe es una petición a jigd.
const maxDepth = 64

// pathName es lo que no se admite en una ruta, haya lo que haya en el proyecto.
func pathName(rule reglaclaves.Rule, p string) string { return pathNameSaying(rule, p).es() }

func pathNameSaying(rule reglaclaves.Rule, p string) saying {
	if err := udiff.ValidPath(p); err != nil {
		return func(ctx context.Context) string { return udiff.Mensaje(ctx, err) }
	}
	if rule.Blocks(p) {
		return func(context.Context) string { return rule.Why(p) } // si no, la propuesta se crearía y fallaría al unirla
	}
	return nil
}

// newNames es lo que no se admite en los tramos que la propuesta crea: los de segs desde from.
func newNames(segs []string, from int) saying {
	if len(segs) > maxDepth {
		return says1(textos.RevisionTroncoRutaDemasiadasCarpetas, maxDepth)
	}
	for _, seg := range segs[from:] {
		// «jig.toml» tal cual se puede proponer; sus variantes no: en el disco de quien mantiene serían ese archivo, que
		// decide qué órdenes se ejecutan, sin que jig ni jighub lo traten como tal.
		switch {
		case seg != "jig.toml" && udiff.CanonicalName(seg) == "jig.toml":
			return says1(textos.RevisionTroncoRutaComoJigToml, seg)
		case strings.TrimSpace(seg) != seg:
			return says(textos.RevisionTroncoRutaConEspacio)
		case strings.HasSuffix(seg, "."):
			return says(textos.RevisionTroncoRutaConPunto)
		}
	}
	return nil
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
		if why := pathNameSaying(rule, p); why != nil {
			out = append(out, pathProblem{c.Path, why.es(), why})
			continue
		}
		why, exists, err := t.check(ctx, p)
		if err != nil {
			return nil, err
		}
		if why != nil {
			out = append(out, pathProblem{c.Path, why.es(), why})
			continue
		}
		// Entre las propias rutas de la propuesta. Dos archivos que ya estaban así en el proyecto no son cosa de ella.
		w := written{p, exists}
		folded := udiff.FoldPath(p)
		if o, ok := files[folded]; ok && !(o.exists && exists) {
			why = says1(textos.RevisionTroncoRutaChocaPropuesta, o.path)
		} else if o, ok := dirs[folded]; ok {
			why = says1(textos.RevisionTroncoRutaEsCarpetaPropuesta, o.path)
		}
		for dir := path.Dir(p); why == nil && dir != "."; dir = path.Dir(dir) {
			key := udiff.FoldPath(dir)
			if o, ok := files[key]; ok {
				why = says2(textos.RevisionTroncoRutaNecesitaCarpeta, dir, o.path)
			} else if o, ok := dirs[key]; ok && o.path != dir && !(o.exists && exists) {
				why = says2(textos.RevisionTroncoRutaCarpetasCasiIguales, dir, o.path)
			} else if !ok {
				dirs[key] = written{dir, exists}
			}
		}
		if why != nil {
			out = append(out, pathProblem{c.Path, why.es(), why})
			continue
		}
		files[folded] = w
	}
	return out, nil
}

// checkPaths rechaza la versión entera si alguna de sus rutas no se puede escribir.
func (s *Service) checkPaths(ctx context.Context, project string, tx uint64, changes []Change, loaded int) error {
	return s.refusePaths(ctx, textos.RevisionPropuestasNoSePuedeProponer.En(idioma.ES), project, tx, changes, loaded)
}

// refusePaths es checkPaths diciendo con lead qué es lo que no se puede hacer («Traer» no es proponer).
func (s *Service) refusePaths(ctx context.Context, lead, project string, tx uint64, changes []Change, loaded int) error {
	bad, err := s.pathProblems(ctx, project, tx, changes, loaded)
	if err != nil || len(bad) == 0 {
		return err
	}
	const shown = 5
	return decir(func(c context.Context) string {
		var msg []string
		for _, b := range bad[:min(len(bad), shown)] {
			msg = append(msg, textos.RevisionTroncoRutaConMotivo.T(c, b.Path, b.dicho(c)))
		}
		if n := len(bad) - shown; n > 0 {
			msg = append(msg, textos.RevisionTroncoRutasMas.T(c, n))
		}
		return leadIn(c, lead) + " " + strings.Join(msg, " ")
	})
}

// leadIn es lead en el idioma de ctx; llega en español porque es lo que leen la API, MCP y jh.
func leadIn(ctx context.Context, lead string) string {
	for _, t := range []idioma.Texto{textos.RevisionPropuestasNoSePuedeProponer, textos.RevisionPropuestasNoSePuedeAplicar, textos.RevisionTroncoNoSePuedeTraer} {
		if t.En(idioma.ES) == lead {
			return t.T(ctx)
		}
	}
	return lead
}
