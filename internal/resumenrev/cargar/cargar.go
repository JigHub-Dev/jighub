// Package cargar lee de jig y de una propuesta lo que internal/resumenrev necesita para resumir, con sus topes. Quién puede
// verlo y la memoria que cuesta los decide quien llama (la API y la web).
package cargar

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"jighub/internal/codeowners"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/resumenrev"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

const (
	maxRead   = 60      // archivos cuyo contenido se lee
	maxBytes  = 8 << 20 // y lo que pesan antes y después, juntos
	maxOwners = 256 << 10
	maxZones  = 100 // rutas por las que se pregunta la zona
	zonesTime = 10 * time.Second
)

// Por qué no se miró por dentro un archivo (not_analyzed).
const (
	whyMany   = "el cambio pasa de lo que se mira por dentro (60 archivos, 8 MB)" // idioma: no
	whyBig    = "pesa demasiado"                                                  // idioma: no
	whyUnread = "no se pudo leer"                                                 // idioma: no
)

// JD es lo que se pide a jig; lo cumple *jigd.Client.
type JD interface {
	DiffStat(ctx context.Context, project string, tx uint64) (jigd.Diff, error)
	DiffRange(ctx context.Context, project string, from, to uint64, path string, stat bool) (jigd.Diff, error)
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
	ApprovalPolicy(ctx context.Context, project string) (jigd.ApprovalPolicy, error)
	ZoneFor(ctx context.Context, project, path string) (jigd.ZoneFor, error)
}

// Change resume el cambio @tx. ctx dice de qué tronco (jigd.WithTrunk); principal, si es el principal, el único del que se
// saben las zonas. Que no exista @tx es jigd.IsNotFound.
func Change(ctx context.Context, jd JD, project string, tx uint64, principal bool) (resumenrev.ReviewDigest, error) {
	d, err := jd.DiffStat(ctx, project, tx)
	if err == nil && d.Next != nil {
		d, err = jd.DiffRange(ctx, project, tx-1, tx, "", true)
	}
	if err != nil {
		return resumenrev.ReviewDigest{}, err
	}
	out, err := digest(ctx, jd, project, d, side{ctx, tx - 1}, side{ctx, tx}, principal)
	out.Change = tx
	return out, err
}

// Range resume la diferencia neta de @from a @to, con from menor que to.
func Range(ctx context.Context, jd JD, project string, from, to uint64, principal bool) (resumenrev.ReviewDigest, error) {
	d, err := jd.DiffRange(ctx, project, from, to, "", true)
	if err != nil {
		return resumenrev.ReviewDigest{}, err
	}
	out, err := digest(ctx, jd, project, d, side{ctx, from}, side{ctx, to}, principal)
	out.From, out.To = from, to
	return out, err
}

// side es un punto del que se lee: el @N y el contexto que dice de qué tronco.
type side struct {
	ctx context.Context
	tx  uint64
}

func digest(ctx context.Context, jd JD, project string, d jigd.Diff, from, to side, principal bool) (resumenrev.ReviewDigest, error) {
	files := make([]resumenrev.File, len(d.Files))
	for i, f := range d.Files {
		files[i] = resumenrev.File{Path: f.Path, OldPath: f.OldPath, Op: f.Op, Added: f.Added, Removed: f.Removed, Binary: f.Binary}
	}
	if err := read(jd, project, files, from, to); err != nil {
		return resumenrev.ReviewDigest{}, err
	}
	// Quien debía revisar es quien lo decía antes del cambio: el propio cambio no se quita a sus revisores.
	owners, unread, err := readOwners(from.ctx, jd, project, from.tx, to.tx)
	if err != nil {
		return resumenrev.ReviewDigest{}, err
	}
	zones, unknown := askZones(ctx, jd, project, files, principal)
	out := resumenrev.Build(files, resumenrev.Facts{Owners: owners, Zones: zones})
	out.OwnersUnknown, out.ZonesUnknown = unread, unknown
	return out, nil
}

// order es en qué orden se gastan los topes de lectura: primero el código, que es lo que se compara por definiciones.
func order(files []resumenrev.File) []int {
	n := min(len(files), resumenrev.MaxRows)
	var out, rest []int
	for i := range n {
		f := files[i]
		switch {
		case f.Binary || f.Op == "rename" && f.Added+f.Removed == 0 && !f.Uncounted: // nada que comparar
		case symbols.LangOf(f.Path) != "" && !resumenrev.Generated(f.Path):
			out = append(out, i)
		default:
			rest = append(rest, i)
		}
	}
	return append(out, rest...)
}

// read pone en files el contenido de antes (from) y de después (to), o por qué no está.
func read(jd JD, project string, files []resumenrev.File, from, to side) error {
	held, count := 0, 0
	one := func(s side, path string) (data []byte, why string, err error) {
		data, _, err = jd.ReadFile(s.ctx, project, s.tx, path, symbols.MaxBytes)
		var big *jigd.ContentTooLarge
		switch {
		case errors.As(err, &big):
			return nil, whyBig, nil
		case jigd.IsNotFound(err) || jigd.IsUnsupportedFile(err):
			return nil, whyUnread, nil
		case err != nil:
			return nil, "", err
		}
		if data == nil {
			data = []byte{}
		}
		held += len(data)
		return data, "", nil
	}
	for _, i := range order(files) {
		f := &files[i]
		if count >= maxRead || held >= maxBytes {
			f.Unread = whyMany
			continue
		}
		count++
		var err error
		// @0 es el árbol vacío; para jig, tx 0 sería la punta.
		if f.Op != "add" && from.tx > 0 {
			was := f.Path
			if f.OldPath != "" {
				was = f.OldPath
			}
			if f.Old, f.Unread, err = one(from, was); err != nil {
				return err
			}
		}
		if f.Op != "delete" && f.Unread == "" {
			if f.New, f.Unread, err = one(to, f.Path); err != nil {
				return err
			}
		}
		if f.Unread != "" {
			f.Old, f.New = nil, nil
		}
	}
	return nil
}

// readOwners lee el CODEOWNERS de @from (o de @to si no había nada antes). unread dice por qué no se usa uno que existe.
func readOwners(ctx context.Context, jd JD, project string, from, to uint64) (file *codeowners.File, unread string, err error) {
	if from == 0 {
		from = to
	}
	b, info, err := jd.ReadFile(ctx, project, from, "CODEOWNERS", maxOwners)
	var big *jigd.ContentTooLarge
	switch {
	case jigd.IsNotFound(err):
		return nil, "", nil
	case errors.As(err, &big) || jigd.IsUnsupportedFile(err) || err == nil && int64(len(b)) < info.Size:
		return nil, "CODEOWNERS pesa demasiado o no se puede leer", nil // idioma: no
	case err != nil:
		return nil, "", err
	}
	f := codeowners.Parse(string(b))
	if f.Cut {
		return nil, f.CutWhy, nil
	}
	return f, "", nil
}

// askZones pregunta qué zonas de hoy retienen cada ruta. unknown dice que no se supo de alguna: nunca se calla como «no hay».
func askZones(ctx context.Context, jd JD, project string, files []resumenrev.File, principal bool) (zones map[string][]string, unknown string) {
	if !principal {
		return nil, "las zonas que se saben preguntar son las de principal" // idioma: no
	}
	const failed = "no se pudieron leer las zonas del proyecto" // idioma: no
	pol, err := jd.ApprovalPolicy(ctx, project)
	if err != nil {
		slog.WarnContext(ctx, "resumen de revisión: política de aprobación", "error", err)
		return nil, failed
	}
	if !pol.Enabled || len(pol.Zones) == 0 {
		return nil, ""
	}
	ctx, cancel := context.WithTimeout(ctx, zonesTime)
	defer cancel()
	zones = map[string][]string{}
	asked := map[string]bool{}
	for _, f := range files[:min(len(files), resumenrev.MaxRows)] {
		for _, p := range []string{f.Path, f.OldPath} {
			if p == "" || asked[p] {
				continue
			}
			if len(asked) >= maxZones {
				return zones, "solo se preguntó la zona de las primeras 100 rutas" // idioma: no
			}
			asked[p] = true
			z, err := jd.ZoneFor(ctx, project, p)
			if err != nil {
				slog.WarnContext(ctx, "resumen de revisión: zona de una ruta", "error", err)
				return zones, failed
			}
			if !z.Held {
				continue
			}
			for _, hit := range z.Zones {
				if !slices.Contains(zones[p], hit.Zone) {
					zones[p] = append(zones[p], hit.Zone)
				}
			}
		}
	}
	return zones, ""
}

// Proposal resume la versión actual de pr contra la base de la que salió. props es el servicio de propuestas, que guarda lo que
// sube y lee la base.
func Proposal(ctx context.Context, jd JD, props *proposals.Service, p store.Project, pr proposals.Proposal) (resumenrev.ReviewDigest, error) {
	var none resumenrev.ReviewDigest
	list, err := props.Files(ctx, pr, 0)
	if err != nil {
		return none, err
	}
	binary := map[string]bool{}
	for _, c := range list {
		binary[c.Path] = c.Binary
	}
	base, sides, _, err := props.Sides(ctx, p, pr, func(path string) bool { return !binary[path] }, maxRead, symbols.MaxBytes, maxBytes)
	if err != nil {
		return none, err
	}
	// Un renombre llega de Sides como un borrado y un alta.
	before, after := map[string][]byte{}, map[string][]byte{}
	for _, s := range sides {
		if s.Before != nil {
			before[s.Path] = s.Before
		}
		if s.After != nil {
			after[s.Path] = s.After
		}
	}
	files := make([]resumenrev.File, len(list))
	for i, c := range list {
		f := resumenrev.File{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Added: c.Added, Removed: c.Removed, Binary: c.Binary}
		if !c.Binary {
			had, has := true, true
			if c.Op != "add" {
				was := c.Path
				if c.OldPath != "" {
					was = c.OldPath
				}
				f.Old, had = before[was]
			}
			if c.Op != "delete" {
				f.New, has = after[c.Path]
			}
			if !had || !has {
				f.Old, f.New, f.Unread = nil, nil, whyUnread+" o pasa de los topes (60 archivos, 8 MB, 1 MB cada uno)" // idioma: no
			}
		}
		files[i] = f
	}
	out, err := overProposal(ctx, jd, p, base, files)
	if err != nil {
		return none, err
	}
	out.Proposal, out.Version, out.BaseTx = pr.Number, pr.Rev, pr.BaseTx
	return out, nil
}

// overProposal resume files con el CODEOWNERS de base, el @N del que salió la propuesta, y las zonas de hoy.
func overProposal(ctx context.Context, jd JD, p store.Project, base uint64, files []resumenrev.File) (resumenrev.ReviewDigest, error) {
	ctx = jigd.WithTrunk(ctx, jigd.Principal)
	var owners *codeowners.File
	var unread, unknown string
	var zones map[string][]string
	// En duda o desenlazado, hoy puede haber en ese nombre el código de otro proyecto.
	if base == 0 || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		unread, unknown = "no hay base de la que leer CODEOWNERS", "no se pudieron leer las zonas del proyecto" // idioma: no
	} else {
		var err error
		if owners, unread, err = readOwners(ctx, jd, p.JigdProject, base, base); err != nil {
			return resumenrev.ReviewDigest{}, err
		}
		zones, unknown = askZones(ctx, jd, p.JigdProject, files, true)
	}
	out := resumenrev.Build(files, resumenrev.Facts{Owners: owners, Zones: zones})
	out.OwnersUnknown, out.ZonesUnknown = unread, unknown
	return out, nil
}
