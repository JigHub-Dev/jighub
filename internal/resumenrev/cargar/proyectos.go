package cargar

// La comparación de dos proyectos, o de un derivado con su original (internal/comparar). jig no la cuenta: la lista de archivos
// la da comparar.Walk y las líneas se cuentan aquí, solo en los archivos que se leen. Lo que parece una clave va tapado, como en
// su diff.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"

	"jighub/internal/codeowners"
	"jighub/internal/comparar"
	"jighub/internal/jigd"
	"jighub/internal/resumenrev"
	"jighub/internal/symbols"
)

// ProjectsJD es lo que se pide a jig entre dos proyectos; lo cumple *jigd.Client.
type ProjectsJD interface {
	JD
	comparar.Jig
}

// Projects resume qué tiene pair.Head respecto de pair.Base; res es lo que dio comparar.Walk de ese par. Los permisos de los dos
// lados los comprobó quien llama. Los responsables son los del CODEOWNERS de Base (el derivado no se quita a sus revisores) y las
// zonas, las de Base: es donde entraría lo que se le proponga.
func Projects(ctx context.Context, jd ProjectsJD, pair comparar.Pair, res comparar.Result) (resumenrev.ReviewDigest, error) {
	var none resumenrev.ReviewDigest
	files := make([]resumenrev.File, len(res.Files))
	for i, c := range res.Files {
		// Un movido sin cambios y un cambio de permisos no tienen nada que leer.
		files[i] = resumenrev.File{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Uncounted: c.Edited || !c.ModeOnly && c.Op != comparar.OpRename}
	}
	held, count := 0, 0
	for _, i := range order(files) {
		f := &files[i]
		if !f.Uncounted {
			continue
		}
		if count >= maxRead || held >= maxBytes {
			f.Unread = whyMany
			continue
		}
		count++
		t, n, err := comparar.ReadTexts(ctx, jd, pair, cmp.Or(f.OldPath, f.Path), f.Path, symbols.MaxBytes)
		var big *jigd.ContentTooLarge
		switch {
		case errors.As(err, &big):
			f.Unread = whyBig
			continue
		case errors.Is(err, comparar.ErrNoFile) || jigd.IsNotFound(err) || jigd.IsUnsupportedFile(err):
			f.Unread = whyUnread
			continue
		case err != nil:
			return none, err
		}
		held += n
		f.Old, f.New, f.Binary, f.Unread = t.Old, t.New, t.Binary, t.Why
		if t.Counted {
			f.Added, f.Removed, f.Uncounted = t.Added, t.Removed, false
		}
	}
	base := pair.Base
	bctx := jigd.WithTrunk(ctx, base.Trunk)
	var owners *codeowners.File
	var unread string
	if base.Tx > 0 {
		var err error
		if owners, unread, err = readOwners(bctx, jd, base.Project.JigdProject, base.Tx, base.Tx); err != nil {
			return none, err
		}
	}
	zones, unknown := askZones(bctx, jd, base.Project.JigdProject, files, base.Trunk == "")
	out := resumenrev.Build(files, resumenrev.Facts{Owners: owners, Zones: zones})
	out.OwnersUnknown, out.ZonesUnknown = unread, unknown
	out.Project, out.With = pair.Head.Path(), base.Path()
	out.From, out.To, out.FromTrunk, out.ToTrunk = base.Tx, pair.Head.Tx, base.Trunk, pair.Head.Trunk
	out.Truncated = slices.Clone(res.Truncated)
	uncounted := 0
	for _, f := range files {
		if f.Uncounted {
			uncounted++
		}
	}
	if uncounted > 0 {
		out.Truncated = append(out.Truncated, "Las líneas +/- cuentan solo lo que se leyó: faltan las de "+strconv.Itoa(uncounted)+" archivo(s).") // idioma: no (va en resumen.json, que leen los agentes)
	}
	return out, ctx.Err()
}
