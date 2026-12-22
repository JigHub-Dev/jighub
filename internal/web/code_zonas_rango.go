package web

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Zonas protegidas de un rango (/comparar): se miran TODOS sus archivos, y si alguno queda sin mirar la página lo dice. Una
// página sin zonas y sin aviso tiene que significar que ninguna ruta del rango cae en una.

// RangeZones es lo que se sabe de las zonas protegidas que toca un rango.
type RangeZones struct {
	Groups    []ZoneGroup
	Unchecked int    // archivos del rango sin mirar
	Note      string // qué quedó sin mirar y por qué; "" si se miraron todos o el proyecto no protege ninguna zona
	Pending   bool   // todavía se están mirando
}

// rangeStat es lo que se guarda de un rango: el recuento (rangeHead) y sus zonas.
type rangeStat struct {
	jigd.Diff
	Zones RangeZones
}

// Lasts: un resultado con archivos sin mirar se guarda poco, para volver a intentarlo.
func (r rangeStat) Lasts() time.Duration {
	if r.Zones.Unchecked > 0 {
		return zoneScanRetry
	}
	return 0
}

const (
	zoneScanTime  = 2 * time.Minute // lo que tienen, juntos, el diff de un rango y las preguntas por zona
	zoneScanRetry = time.Minute
)

// rangeFile es lo que hace falta de un archivo del rango: su ruta y, si es un renombre, la de antes.
type rangeFile struct{ path, old string }

// rangeZonePlan dice si hay que mirar las zonas de un rango. key distingue en la caché las zonas vigentes ("" si no se miran) y
// note, por qué no se miran cuando hay que decirlo.
func (s *Server) rangeZonePlan(ctx context.Context, p store.Project) (key, note string) {
	pol, err := s.zonePolicy(ctx, p)
	switch {
	case err != nil:
		return "", "No se pudieron leer las zonas protegidas del proyecto: no se miró ningún archivo de este rango."
	case !pol.Enabled || len(pol.Zones) == 0:
		return "", ""
	case jigd.TrunkOf(ctx) != "": // la política de zonas que se enseña es la de principal
		return "", "En otro tronco no se miran las zonas protegidas: no se miró ningún archivo de este rango."
	}
	return zonesHash(pol), ""
}

// compareStat cuenta el rango @a..@b y, con zones, mira las de todos sus archivos.
func (s *Server) compareStat(ctx context.Context, p store.Project, a, b uint64, rel string, zones bool) (rangeStat, error) {
	if a == b {
		return rangeStat{}, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), zoneScanTime)
	defer cancel()
	head, files, err := s.rangeList(ctx, p, a, b, rel, zones)
	out := rangeStat{Diff: head}
	if err != nil || !zones {
		return out, err
	}
	out.Zones = s.scanZones(ctx, p, files, head.Matching)
	return out, nil
}

// rangeList da la cabecera del recuento y, con zones, las rutas de todos los archivos. Sin zonas que mirar basta la cabecera
// (StatHead); con ellas la lista se pide ENTERA (sin `limit`): de una recortada no se pueden mirar.
func (s *Server) rangeList(ctx context.Context, p store.Project, a, b uint64, rel string, zones bool) (jigd.Diff, []rangeFile, error) {
	if !zones {
		d, err := s.jd.StatHead(ctx, p.JigdProject, jigd.RangeSpec(a, b), rel, maxZoneChecks+1)
		return rangeHead(d), nil, err
	}
	d, err := s.jd.DiffRange(ctx, p.JigdProject, a, b, rel, true)
	if err != nil {
		return jigd.Diff{}, nil, err
	}
	head := rangeHead(d)
	if len(d.Files) < head.Matching { // jig recortó la lista: por páginas (`all`) llega entera
		// Si fallan las páginas se mira lo que haya y el resto se cuenta como sin mirar.
		if all, err := s.jd.DiffPath(ctx, p.JigdProject, jigd.RangeSpec(a, b), rel); err == nil && len(all.Files) > len(d.Files) {
			d.Files = all.Files
		}
	}
	files := make([]rangeFile, len(d.Files))
	for i, f := range d.Files {
		files[i] = rangeFile{path: f.Path, old: f.OldPath}
	}
	return head, files, nil
}

// scanZones pregunta por las zonas de cada archivo (las dos rutas de un renombre). total son los archivos del rango, estén o no
// en files.
func (s *Server) scanZones(ctx context.Context, p store.Project, files []rangeFile, total int) RangeZones {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.path, f.old)
	}
	ans := s.askZones(ctx, p, paths, zoneScanTime)
	hits := make([]*ZoneNote, len(files))
	checked := 0
	for i, f := range files {
		complete := true
		for _, pth := range []string{f.path, f.old} {
			complete = complete && !ans.Unknown(pth)
			if n := ans.Note(pth); n != nil {
				if hits[i] == nil {
					hits[i] = &ZoneNote{}
				}
				hits[i].Zones = appendNew(hits[i].Zones, n.Zones...)
				hits[i].Rules = appendNew(hits[i].Rules, n.Rules...)
			}
		}
		if hits[i] != nil {
			slices.Sort(hits[i].Zones)
		}
		if complete {
			checked++
		}
	}
	out := RangeZones{Groups: groupZones(hits), Unchecked: max(total-checked, 0)}
	if out.Unchecked > 0 {
		why := ans.Why
		if why == "" {
			why = "jig no dio la lista entera"
		}
		out.Note = uncheckedNote(out.Unchecked, total, why)
	}
	return out
}

// groupZones agrupa por zona los archivos que caen en alguna (nil es un archivo sin zona).
func groupZones(hits []*ZoneNote) (groups []ZoneGroup) {
	idx := map[string]int{}
	for _, n := range hits {
		if n == nil {
			continue
		}
		key := strings.Join(n.Zones, "\x00")
		i, seen := idx[key]
		if !seen {
			i = len(groups)
			idx[key] = i
			groups = append(groups, ZoneGroup{Note: ZoneNote{Zones: n.Zones}})
		}
		groups[i].Files++
		groups[i].Note.Rules = appendNew(groups[i].Note.Rules, n.Rules...)
	}
	return groups
}

func uncheckedNote(n, total int, why string) string {
	verbo := " quedaron"
	if n == 1 {
		verbo = " quedó"
	}
	return strconv.Itoa(n) + " de " + plural(total, "archivo", "archivos") + verbo + " sin mirar (" + why +
		"): puede haber zonas protegidas que aquí no se ven."
}
