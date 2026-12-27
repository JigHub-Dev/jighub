package proposals

// Traer lo nuevo del original a un derivado. No es una propuesta: entra como un cambio normal del derivado, a nombre de quien lo
// pide. Se apoya en lo mismo que comparar y proponer entre proyectos (fromSource, a tres vías) y en el `land` de siempre, que une
// con lo que haya entrado mientras tanto y retiene lo que toca una zona protegida. Con un choque no entra nada.
//
// Hasta qué @N del original está al día el derivado queda en upstream_pulls: de ahí parte la vez siguiente, y proponer de vuelta
// descuenta lo que vino del original (broughtInRange, withBrought).

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/candado"
	"jighub/internal/claves"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

// pullLogLimit es cuántos cambios del original se listan antes de traerlos.
const pullLogLimit = 30

// ClashError dice qué archivos cambiaron en los dos proyectos y no se pueden mezclar solos.
type ClashError struct {
	Paths []string
	msg   *Error
}

func clashError(paths []string) error {
	return &ClashError{Paths: paths, msg: diTexto1(textos.RevisionAgentesAldiaChoquePropuesta, strings.Join(paths, ", "))}
}

func (e *ClashError) Error() string { return e.msg.Msg }

// Unwrap la hace un error que se le enseña a la persona tal cual.
func (e *ClashError) Unwrap() error { return e.msg }

// PullResolve dice cómo resolver, en la máquina de quien pide, un choque al traer hasta el @to del original. En español, que es
// lo que leen la API, MCP y jh; la web usa PullResolveIn.
func PullResolve(to uint64) string { return PullResolveIn(idioma.Con(context.Background(), "es"), to) }

// PullResolveIn es PullResolve en el idioma de ctx.
func PullResolveIn(ctx context.Context, to uint64) string {
	return textos.RevisionAgentesAldiaComoResolver.T(ctx, to, to, to)
}

// pullClash es el choque al traer: a diferencia del de una propuesta, dice los pasos.
func pullClash(paths []string, to uint64) error {
	join := strings.Join(paths, ", ")
	return &ClashError{Paths: paths, msg: decir(func(ctx context.Context) string {
		return textos.RevisionAgentesAldiaChoqueTraer.T(ctx, join) + " " + PullResolveIn(ctx, to)
	})}
}

// excluded son las rutas que el derivado dejó fuera al traer de ese original entre sus @after (sin él) y @upto. ctx debe ver la
// organización del derivado.
func (s *Service) excluded(ctx context.Context, derived, origin uuid.UUID, after, upto uint64) ([]string, error) {
	return s.q.ListUpstreamExcluded(ctx, store.ListUpstreamExcludedParams{ProjectID: derived, OriginID: origin,
		After: int64(min(after, math.MaxInt64)), Upto: int64(min(upto, math.MaxInt64))})
}

// SyncedNow es hasta qué @N del original está al día según lo ya anotado. No escribe nada: es para quien solo mira.
func (s *Service) SyncedNow(ctx context.Context, derived, origin store.Project) (uint64, error) {
	return s.syncedAt(ctx, derived, origin, math.MaxInt64)
}

// PullState es cómo está un derivado respecto a su original.
type PullState struct {
	Synced  uint64 // hasta qué @N del original está al día; 0: no se sabe
	Waiting string // la aprobación de zona que retiene lo último que se trajo
}

// Synced dice hasta dónde está al día el derivado. ctx debe ver su organización. No autoriza nada.
func (s *Service) Synced(ctx context.Context, derived, origin store.Project) (PullState, error) {
	var st PullState
	held, err := s.q.ListHeldUpstreamPulls(ctx, store.ListHeldUpstreamPullsParams{ProjectID: derived.ID, OriginProjectID: origin.ID})
	if err != nil {
		return st, err
	}
	for _, row := range held {
		a, err := s.jig.Approval(ctx, derived.JigdProject, row.Approval)
		switch {
		case jigd.IsNotFound(err):
			err = s.q.DeleteUpstreamPull(ctx, store.DeleteUpstreamPullParams{ID: row.ID, ProjectID: derived.ID})
		case err != nil:
		case a.Tx != nil:
			err = s.q.SetUpstreamPullTx(ctx, store.SetUpstreamPullTxParams{ID: row.ID, ProjectID: derived.ID, Tx: int64(*a.Tx)})
		case a.State == "rejected":
			err = s.q.DeleteUpstreamPull(ctx, store.DeleteUpstreamPullParams{ID: row.ID, ProjectID: derived.ID})
		case a.State != "blocked": // una bloqueada no entró: se puede volver a traer
			st.Waiting = row.Approval
		}
		if err != nil {
			return st, err
		}
	}
	st.Synced, err = s.syncedAt(ctx, derived, origin, math.MaxInt64)
	return st, err
}

// syncedAt es hasta qué @N del original estaba al día el derivado en su @upto.
func (s *Service) syncedAt(ctx context.Context, derived, origin store.Project, upto uint64) (uint64, error) {
	spans, err := s.q.UpstreamSyncedTo(ctx, store.UpstreamSyncedToParams{ProjectID: derived.ID, OriginID: origin.ID, Upto: int64(min(upto, math.MaxInt64))})
	if err != nil {
		return 0, err
	}
	var n int64
	if tx := derived.OriginTx; tx != nil {
		n = max(n, *tx)
	}
	// Un tramo que empieza más adelante deja un hueco: lo de en medio sigue sin estar.
	for _, t := range spans {
		if t.FromTx <= n {
			n = max(n, t.ToTx)
		}
	}
	return uint64(n), nil
}

// broughtInRange dice, si src es un derivado de p, hasta qué @N de p estaba al día en el @From y en el @To del rango. Iguales
// (o 0, 0): en el rango no se trajo nada.
func (s *Service) broughtInRange(ctx context.Context, p store.Project, src SourceInput) (had, got uint64, err error) {
	d := src.Project
	// Lo traído se apunta con los @N de `principal`. Otro tronco numera sus cambios aparte y su rango solo lleva lo suyo.
	if d.OriginProjectID == nil || *d.OriginProjectID != p.ID || src.Trunk != "" {
		return 0, 0, nil
	}
	ctx = rls.WithOrg(ctx, d.OrgID) // lo traído es del derivado, que puede ser de otra organización
	if _, err := s.Synced(ctx, d, p); err != nil {
		return 0, 0, err
	}
	if had, err = s.syncedAt(ctx, d, p, src.From); err != nil {
		return 0, 0, err
	}
	if got, err = s.syncedAt(ctx, d, p, src.To); err != nil {
		return 0, 0, err
	}
	if tx := d.OriginTx; tx != nil && src.From < uint64(*tx) { // antes del corte, el derivado es el original en ese mismo @N
		had = src.From
	}
	if had == 0 || got <= had {
		return 0, 0, nil
	}
	return had, got, nil
}

// differing deja las rutas que no están igual en los dos árboles. Pueden ser miles de archivos, así que se comparan por el hash de
// su carpeta y solo se leen si jig no lo da.
func (s *Service) differing(ctx context.Context, theirs, up *listing, paths []string) ([]string, error) {
	var out []string
	for _, path := range paths {
		if err := udiff.ValidPath(path); err != nil {
			return nil, fail("%v", err)
		}
		a, inA, err := theirs.entry(ctx, path)
		if err != nil {
			return nil, err
		}
		b, inB, err := up.entry(ctx, path)
		if err != nil {
			return nil, err
		}
		switch {
		case !inA && !inB:
			continue
		case inA != inB:
			out = append(out, path)
			continue
		case a.Hash != nil && b.Hash != nil && a.Kind != "dir" && b.Kind != "dir":
			if *a.Hash != *b.Hash || a.Mode != b.Mode || a.Kind != b.Kind {
				out = append(out, path)
			}
			continue
		}
		mine, err := s.fileAt(ctx, 0, theirs.project, theirs.tx, path)
		if err != nil {
			return nil, err
		}
		brought, err := s.fileAt(ctx, len(mine.content), up.project, up.tx, path)
		if err != nil {
			return nil, err
		}
		if !mine.same(brought) {
			out = append(out, path)
		}
	}
	return out, nil
}

// listing es un árbol de un @N visto carpeta por carpeta; recuerda las que ya pidió.
type listing struct {
	s       *Service
	project string
	tx      uint64
	dirs    map[string]map[string]jigd.TreeEntry
}

func (l *listing) entry(ctx context.Context, path string) (jigd.TreeEntry, bool, error) {
	dir, name := "", path
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		dir, name = path[:i], path[i+1:]
	}
	entries, seen := l.dirs[dir]
	if !seen {
		var tree jigd.Tree
		err := tope.Heavy.Await(ctx, waitWeight(0), func() (err error) {
			tree, err = l.s.jig.Tree(ctx, l.project, l.tx, dir)
			return err
		})
		var said *jigd.Error
		// Que la carpeta no exista (o sea un archivo) es una respuesta: ahí no está la ruta.
		if err != nil && !(errors.As(err, &said) && (said.Code == "NotFound" || said.Code == "InvalidArgument")) {
			return jigd.TreeEntry{}, false, err
		}
		entries = make(map[string]jigd.TreeEntry, len(tree.Entries))
		for _, e := range tree.Entries {
			entries[e.Name] = e
		}
		if l.dirs == nil {
			l.dirs = map[string]map[string]jigd.TreeEntry{}
		}
		l.dirs[dir] = entries
	}
	e, ok := entries[name]
	return e, ok, nil
}

// withBrought devuelve la base de la que partió lo propio del derivado en una ruta: lo que tenía al empezar el rango (was) con lo
// que trajo del original entre sus @had y @got. loaded son los bytes ya en la mano. false: no se pueden mezclar.
func (s *Service) withBrought(ctx context.Context, loaded int, p store.Project, had, got uint64, path string, was file) (file, bool, error) {
	old, err := s.fileAt(ctx, loaded, p.JigdProject, had, path)
	if err != nil {
		return was, false, err
	}
	now, err := s.fileAt(ctx, loaded+len(old.content), p.JigdProject, got, path)
	if err != nil {
		return was, false, err
	}
	switch {
	case old.same(now) || was.same(now):
		return was, true, nil
	case was.same(old):
		return now, true, nil
	case !was.exists || !old.exists || !now.exists || isBinary(was.content) || isBinary(old.content) || isBinary(now.content):
		return was, false, nil
	}
	merged, ok := udiff.Merge3(ctx, string(old.content), string(was.content), string(now.content))
	if !ok {
		return was, false, nil
	}
	out := file{content: []byte(merged), exec: was.exec, exists: true}
	if was.exec == old.exec {
		out.exec = now.exec
	}
	return out, true, nil
}

// logAside es `log` sin retener la memoria apartada mientras jig contesta.
func (s *Service) logAside(ctx context.Context, project string, from, to uint64, limit int) (lr jigd.LogResult, err error) {
	err = tope.Heavy.Await(ctx, waitWeight(0), func() (err error) {
		lr, err = s.jig.Log(ctx, project, from, to, limit)
		return err
	})
	return lr, err
}

// PullFile es un archivo que entraría.
type PullFile struct {
	Path    string
	Op      string // add | modify | delete
	OldPath string // en un renombre, la ruta de antes
}

// Pull es lo que entraría al traer: el rango del original, sus cambios, los archivos y los choques.
type Pull struct {
	From, To, Tip uint64
	Waiting       string
	Changes       []jigd.Record // los más nuevos del rango
	Omitted       int           // cambios del rango que no se listan
	Files         []PullFile
	Clashes       []string
	// Config son los jig.toml (deciden qué órdenes ejecuta el servidor) que el tramo cambia, como quedarían.
	Config []ConfigChange
	// Foreign: el original es de otra organización, y sus jig.toml solo entran si se pide (PullRequest.WithConfig).
	Foreign  bool
	Excluded []string // los de este tramo que no entran
	Left     []string // los que se dejaron fuera antes y siguen distintos del original
	base     uint64   // punta del derivado contra la que se calculó
}

// ConfigChange es un jig.toml del derivado antes y después de traer.
type ConfigChange struct {
	Path          string
	Before, After string
}

// PreviewPull calcula lo que entraría sin escribir nada en el derivado. until corta el rango del original (0: su punta). Quien
// llama ya comprobó que la persona escribe en el derivado y lee el original.
func (s *Service) PreviewPull(ctx context.Context, derived, origin store.Project, until uint64) (Pull, error) {
	ctx, release, err := reserve(ctx, CurrentLimits().Total)
	if err != nil {
		return Pull{}, err
	}
	defer release()
	out, _, err := s.planPull(ctx, derived, origin, until, false)
	return out, err
}

// planPull calcula lo que entra. withConfig trae también los jig.toml de un original de otra organización.
func (s *Service) planPull(ctx context.Context, derived, origin store.Project, until uint64, withConfig bool) (Pull, []target, error) {
	var out Pull
	if derived.OriginProjectID == nil || *derived.OriginProjectID != origin.ID {
		return out, nil, diTexto(textos.RevisionAgentesAldiaNoEsElOriginal)
	}
	var st PullState
	err := tope.Heavy.Await(ctx, waitWeight(0), func() (err error) {
		st, err = s.Synced(ctx, derived, origin)
		return err
	})
	if err != nil {
		return out, nil, err
	}
	if st.Synced == 0 {
		return out, nil, diTexto(textos.RevisionAgentesAldiaSinCorte)
	}
	lr, err := s.logAside(ctx, origin.JigdProject, 0, 0, 1)
	if err != nil {
		return out, nil, err
	}
	out.From, out.To, out.Tip, out.Waiting = st.Synced, lr.Tip, lr.Tip, st.Waiting
	if until > out.From && until < out.Tip {
		out.To = until
	}
	out.Foreign = origin.OrgID != derived.OrgID
	if out.Left, err = s.leftOut(ctx, derived, origin, out.From); err != nil {
		return out, nil, err
	}
	if out.Waiting != "" || out.To <= out.From {
		return out, nil, nil
	}
	changes, err := s.logAside(ctx, origin.JigdProject, out.From+1, out.To, pullLogLimit)
	if err != nil {
		return out, nil, err
	}
	out.Changes = changes.Records
	for i := range out.Changes { // lo que se lista de cada uno; recién leídos, no hay caché que tocar
		out.Changes[i].Motive = mensaje.Titulo(out.Changes[i].Motive)
	}
	out.Omitted = max(int(out.To-out.From)-len(out.Changes), 0)
	mine, err := s.logAside(ctx, derived.JigdProject, 0, 0, 1)
	if err != nil {
		return out, nil, err
	}
	out.base = mine.Tip
	ts, err := s.fromSource(ctx, derived, out.base, SourceInput{Project: origin, From: out.From, To: out.To})
	var clashes []string
	var clash *ClashError
	var big *jigd.ContentTooLarge
	switch {
	case errors.As(err, &clash):
		clashes = clash.Paths
	case errors.As(err, &big):
		return out, nil, diTexto2(textos.RevisionAgentesAldiaArchivoGrande, big.Path, size(int64(CurrentLimits().FileBytes)))
	case err != nil:
		return out, nil, pullError(err)
	}
	for _, t := range ts {
		if isJigConfig(t.path) {
			out.Config = append(out.Config, ConfigChange{Path: t.path, Before: string(t.base), After: string(t.next)})
		}
	}
	// Los de otra organización no entran sin pedirlo: sin [approval], su check correría sin que nadie lo aprobara. Se apartan
	// antes de mirar los choques, para que no frenen lo demás.
	if out.Foreign && !withConfig {
		for _, c := range out.Config {
			out.Excluded = append(out.Excluded, c.Path)
		}
		for _, path := range clashes {
			if isJigConfig(path) {
				out.Excluded = append(out.Excluded, path)
			}
		}
		ts = slices.DeleteFunc(ts, func(t target) bool { return isJigConfig(t.path) })
		clashes = slices.DeleteFunc(slices.Clone(clashes), isJigConfig)
	}
	if len(clashes) > 0 {
		out.Clashes = clashes
		return out, nil, nil
	}
	// Lo que viene es de otros: las rutas que una propuesta rechaza (p. ej. un `Jig.toml`) tampoco entran por aquí.
	paths := make([]Change, len(ts))
	loaded := 0
	for i, t := range ts {
		paths[i] = Change{Path: t.path, OldPath: t.oldPath, Op: t.op}
		loaded += len(t.base) + len(t.next)
	}
	if err := s.refusePaths(ctx, textos.RevisionTroncoNoSePuedeTraer.En(idioma.ES), derived.JigdProject, out.base, paths, loaded); err != nil {
		return out, nil, pullError(err)
	}
	for _, t := range ts {
		out.Files = append(out.Files, PullFile{Path: t.path, Op: t.op, OldPath: t.oldPath})
	}
	return out, ts, nil
}

// leftOut son los jig.toml que se dejaron fuera antes y siguen sin ser los del original en @synced.
func (s *Service) leftOut(ctx context.Context, derived, origin store.Project, synced uint64) ([]string, error) {
	var left []string
	err := tope.Heavy.Await(ctx, waitWeight(0), func() (err error) {
		left, err = s.excluded(ctx, derived.ID, origin.ID, 0, math.MaxInt64)
		return err
	})
	if err != nil || len(left) == 0 {
		return nil, err
	}
	lr, err := s.logAside(ctx, derived.JigdProject, 0, 0, 1)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, path := range left {
		theirs, err := s.fileAt(ctx, 0, origin.JigdProject, synced, path)
		if err != nil {
			return nil, err
		}
		mine, err := s.fileAt(ctx, len(theirs.content), derived.JigdProject, lr.Tip, path)
		if err != nil {
			return nil, err
		}
		if !mine.same(theirs) {
			out = append(out, path)
		}
	}
	return out, nil
}

// pullWords quita de los topes y avisos compartidos con las propuestas la palabra que aquí no toca.
var pullWords = strings.NewReplacer("Una propuesta admite", "Traer admite", "una propuesta admite", "traer admite", // idioma: no
	"Lo que toca esta propuesta", "Lo que toca este tramo", "de la misma propuesta", "de lo que entra", // idioma: no
	"hazla por partes", "prueba hasta un @N anterior", "traer nada entre estos proyectos", "traer nada de este original") // idioma: no

// pullWordsEN es pullWords sobre los mismos avisos en inglés.
var pullWordsEN = strings.NewReplacer("A proposal takes up to", "Pulling takes up to", "a proposal takes up to", "pulling takes up to", // idioma: no
	"What a proposal touches", "What this range touches", "of the same proposal", "of what comes in", "split it into parts", "try up to an earlier @N") // idioma: no

func pullError(err error) error {
	var said *Error
	if !errors.As(err, &said) {
		return err
	}
	out := &Error{Msg: pullWords.Replace(said.Msg), Retry: said.Retry}
	if say := said.Dicho; say != nil {
		out.Dicho = func(ctx context.Context) string {
			if idioma.Actual(ctx) == idioma.ES {
				return pullWords.Replace(say(ctx))
			}
			return pullWordsEN.Replace(say(ctx))
		}
	}
	return out
}

// isJigConfig dice si la ruta es, o está dentro de, algo que el disco de alguien tomaría por jig.toml: decide qué órdenes
// ejecuta el servidor.
func isJigConfig(p string) bool {
	return slices.ContainsFunc(strings.Split(p, "/"), func(seg string) bool { return udiff.CanonicalName(seg) == "jig.toml" })
}

// PullRequest es la orden de traer el rango From..To que la persona vio.
type PullRequest struct {
	From, To                    uint64
	Agent, Human, Motive, Notes string
	// Allowed vuelve a mirar, con los datos de ese momento, que quien pide escribe en el derivado y lee el original. Se llama
	// justo antes de entrar; su error corta sin entrar nada.
	Allowed func(context.Context) error
	// AllowSecrets son las rutas confirmadas en el aviso de claves (claves.Stop).
	AllowSecrets []string
	// WithConfig: quien pide quiere también los jig.toml de un original de otra organización (Pull.Config).
	WithConfig bool
	// Hold aparta el sitio que va a ocupar en el espacio del derivado; done dice si al final entró.
	Hold func(ctx context.Context, bytes int64) (done func(entered bool), err error)
}

// Pulled es lo que pasó al traer.
type Pulled struct {
	Tx       uint64
	Approval string   // retenido por una zona protegida
	Excluded []string // jig.toml del original que no entraron
	Nothing  bool     // no entra ningún cambio: solo queda al día
	// Confirmed es lo que hubo que confirmar porque aquí lo ve gente que no ve el original; nil: nada.
	Confirmed *claves.Stop
}

var errPullOnlyConfig = diTexto(textos.RevisionAgentesAldiaSoloConfig)

var errPullMoved = diTexto(textos.RevisionAgentesAldiaCambioMientras)

// ApplyPull entra en el derivado lo nuevo del original como un solo cambio.
func (s *Service) ApplyPull(ctx context.Context, derived, origin store.Project, in PullRequest) (Pulled, error) {
	var none Pulled
	ctx, release, err := reserve(ctx, CurrentLimits().Total) // antes del cerrojo: con él tomado no se espera memoria
	if err != nil {
		return none, err
	}
	defer release()
	// Uno a la vez por derivado: dos envíos del mismo botón no entran dos veces.
	lock, err := candado.Intentar(ctx, s.pool, "jighub:traer:"+derived.ID.String())
	if errors.Is(err, candado.ErrLleno) {
		return none, diTexto(textos.RevisionAgentesAldiaDemasiadas)
	}
	if err != nil {
		return none, err
	}
	if lock == nil {
		return none, diTexto(textos.RevisionAgentesAldiaYaTrayendo)
	}
	defer lock.Soltar(context.WithoutCancel(ctx))
	if err := in.Allowed(ctx); err != nil {
		return none, err
	}
	plan, ts, err := s.planPull(ctx, derived, origin, in.To, in.WithConfig)
	switch {
	case err != nil:
		return none, err
	case plan.Waiting != "":
		return none, diTexto1(textos.RevisionAgentesAldiaEsperaAprobacion, plan.Waiting)
	case plan.From != in.From || plan.To != in.To:
		return none, errPullMoved
	case len(plan.Clashes) > 0:
		return none, pullClash(plan.Clashes, plan.To)
	case len(ts) == 0 && len(plan.Excluded) > 0: // no entra nada: tampoco se da por traído
		return none, errPullOnlyConfig
	}
	row := store.InsertUpstreamPullParams{ProjectID: derived.ID, OriginProjectID: origin.ID, FromTx: int64(plan.From), ToTx: int64(plan.To),
		Contributors: []string{}, Excluded: append([]string{}, plan.Excluded...)}
	if len(plan.Excluded) > 0 { // el historial no da por traído lo que no entró
		in.Motive += " (sin jig.toml)" // idioma: no (queda en el historial de jig)
	}
	row.Motive = in.Motive
	if len(ts) == 0 {
		if err := in.Allowed(ctx); err != nil {
			return none, err
		}
		tx := int64(plan.base)
		row.Tx = &tx
		if _, err := s.q.InsertUpstreamPull(ctx, row); err != nil {
			return none, err
		}
		return Pulled{Nothing: true}, nil
	}
	// Si el derivado lo lee alguien que no lee el original, las claves nuevas se confirman antes de que entren.
	var confirmed *claves.Stop
	switch more, err := claves.MoreReaders(ctx, s.q, origin, derived); {
	case err != nil:
		return none, err
	case more:
		var incoming []claves.Incoming
		for _, t := range ts {
			if t.op != "delete" {
				incoming = append(incoming, claves.Incoming{Path: t.path, Old: t.base, New: t.next})
			}
		}
		if confirmed, err = claves.ReviewIncoming(jigd.Ref("", plan.To), incoming, in.AllowSecrets); err != nil {
			return none, err
		}
	}
	files := make([]jigd.LandFile, len(ts))
	var bytes int
	for i, t := range ts {
		files[i] = jigd.LandFile{Path: t.path, Content: t.next, Exec: t.exec, Delete: t.op == "delete"}
		bytes += len(t.next)
	}
	// Quienes escribieron lo que viene no lo aprueban si una zona lo retiene.
	var authors []string
	err = tope.Heavy.Await(ctx, waitWeight(bytes), func() (err error) {
		authors, err = s.sourceAuthors(ctx, SourceInput{Project: origin, From: plan.From, To: plan.To})
		return err
	})
	if err != nil {
		return none, err
	}
	row.Contributors = append(row.Contributors, authors...)
	done, err := in.Hold(ctx, int64(bytes))
	if err != nil {
		return none, err
	}
	entered := false
	defer func() { done(entered) }()
	tope.Heavy.Yield(ctx, waitWeight(bytes)) // se va a esperar a jig
	// Desde aquí no lo corta la petición: o queda apuntado lo que entró o no entra.
	work := context.WithoutCancel(ctx)
	// Antes del land: si jig lo retiene, quién no puede aprobarlo ya está apuntado aunque no se llegue a anotar nada más.
	id, err := s.q.InsertUpstreamPull(work, row)
	if err != nil {
		return none, err
	}
	forget := func() {
		if err := s.q.DeleteUpstreamPull(work, store.DeleteUpstreamPullParams{ID: id, ProjectID: derived.ID}); err != nil {
			slog.ErrorContext(work, "no se pudo quitar lo apuntado de algo que no entró", "proyecto", derived.ID, "error", err)
		}
	}
	if err := in.Allowed(ctx); err != nil {
		forget()
		return none, err
	}
	refused := false // Gate cortó antes de mandar el `land`
	gate := func() error {
		err := in.Allowed(work)
		refused = refused || err != nil
		return err
	}
	landed, err := s.jig.Land(work, jigd.LandInput{Project: derived.JigdProject, Base: plan.base, Files: files, Motive: in.Motive, Notes: in.Notes,
		Task: "Traer lo nuevo del original", Agent: in.Agent, Human: in.Human, Gate: gate}) // idioma: no (queda en el historial de jig)
	if err != nil {
		// Solo se quita lo apuntado si consta que nada entró ni quedó retenido: jig contestó que no, o la petición no salió. Ante
		// la duda se queda: quitarlo dejaría a quien escribió en el original aprobar lo suyo.
		var said *jigd.Error
		no := errors.As(err, &said) && !said.NotJig && !jigd.MaybeDone(err)
		if no || refused || jigd.NeverSent(err) {
			forget()
		}
		if c, ok := jigd.ConflictOf(err); ok {
			paths := make([]string, len(c.Conflicts))
			for i, x := range c.Conflicts {
				paths[i] = x.Path
			}
			return none, pullClash(paths, plan.To)
		}
		return none, err
	}
	entered = true // lo retenido también ocupa sitio
	out := Pulled{Tx: landed.Tx, Excluded: plan.Excluded}
	switch {
	case landed.IsPending():
		out = Pulled{Approval: landed.Approval, Excluded: plan.Excluded}
		err = s.q.SetUpstreamPullApproval(work, store.SetUpstreamPullApprovalParams{ID: id, ProjectID: derived.ID, Approval: landed.Approval})
	case landed.NothingToLand:
		entered = false
		out = Pulled{Nothing: true, Excluded: plan.Excluded}
		err = s.q.SetUpstreamPullTx(work, store.SetUpstreamPullTxParams{ID: id, ProjectID: derived.ID, Tx: int64(max(landed.Tx, plan.base))})
	default:
		err = s.q.SetUpstreamPullTx(work, store.SetUpstreamPullTxParams{ID: id, ProjectID: derived.ID, Tx: int64(landed.Tx)})
	}
	if err != nil { // lo que haya entrado, entró: no se le pide repetir
		slog.ErrorContext(work, "no se pudo apuntar lo traído del original", "proyecto", derived.ID, "hasta", plan.To, "error", err)
	}
	out.Confirmed = confirmed
	return out, nil
}
