package searchwatch

// La evolución de una búsqueda guardada: cuántas líneas y archivos coinciden en cada proyecto a lo largo de sus @N. La anota el
// mismo pase que avisa (el primer recuento y cada cambio), la ve solo quien la guardó y solo de los proyectos que puede leer al
// mirarla (docs/diseno/BUSQUEDAS-GUARDADAS.md). El @N es de cada proyecto: las series no se suman en el tiempo.

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/hojacsv"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

const (
	// MaxGoal es la meta más alta que se admite.
	MaxGoal = 1_000_000

	maxPoints       = 200                  // puntos por búsqueda y proyecto
	maxSearchPoints = 5000                 // puntos por búsqueda entre todos sus proyectos; la última cifra de cada uno no se borra
	keepPoints      = 365 * 24 * time.Hour // los más viejos se borran al anotar otro

	SamplePoints   = 8         // @N anteriores que se cuentan en una muestra
	SampleDefault  = 200       // cuántos @N hacia atrás llega si no se dice desde dónde
	samplesPerPass = 3         // de una búsqueda, en cada pasada
	sampleLife     = time.Hour // lo que sigue pendiente una muestra que no sale
)

var (
	// ErrGoal es una meta fuera de rango.
	ErrGoal = errors.New(textos.CodigoBuscaGoalRange.T(idioma.Con(context.Background(), string(idioma.ES)), MaxGoal))
	// ErrSampleScope es pedir la muestra de una búsqueda que no nombra un proyecto.
	ErrSampleScope = idioma.NuevoError(textos.CodigoBuscaSampleScope)
	// ErrSampling es pedir otra muestra con una pendiente.
	ErrSampling = idioma.NuevoError(textos.CodigoBuscaSampling)
	// ErrSampleFrom es un desde que no deja nada que contar.
	ErrSampleFrom = idioma.NuevoError(textos.CodigoBuscaSampleFrom)
	// ErrSampleOff es pedir la muestra de una búsqueda apagada.
	ErrSampleOff = idioma.NuevoError(textos.CodigoBuscaSampleOff)
	// ErrSampleRegex es pedir la muestra de una expresión regular con ellas apagadas.
	ErrSampleRegex = idioma.NuevoError(textos.CodigoBuscaSampleRegex)
)

// Count es el recuento de un proyecto en un @N.
type Count struct {
	Tx      uint64
	At      time.Time // cuándo se anotó, no cuándo entró el cambio
	Lines   int
	Files   int
	Partial bool // al menos tantas
}

// Series son los recuentos de un proyecto, por @N.
type Series struct {
	Project string // «organización/proyecto»
	SeenTx  uint64 // el último @N mirado; 0 si no consta
	Points  []Count
}

// Last es la cifra de ahora.
func (s Series) Last() Count {
	if len(s.Points) == 0 {
		return Count{}
	}
	return s.Points[len(s.Points)-1]
}

// Evolution es la de una búsqueda, con los proyectos que quien mira puede leer ahora.
type Evolution struct {
	Search   Search
	Goal     *int
	Sampling int // @N anteriores que faltan por contar
	// Sampleable dice que se le puede pedir una muestra hacia atrás: ceñida a un proyecto y encendida.
	Sampleable bool
	Series     []Series
}

// Now es la suma de las cifras de ahora.
func (e Evolution) Now() (lines, files int, partial bool) {
	for _, s := range e.Series {
		c := s.Last()
		lines, files, partial = lines+c.Lines, files+c.Files, partial || c.Partial
	}
	return lines, files, partial
}

// Met dice que hay meta y lo mirado no la pasa. Con cifras parciales o sin nada mirado no se puede decir.
func (e Evolution) Met() bool {
	lines, _, partial := e.Now()
	return e.Goal != nil && len(e.Series) > 0 && !partial && lines <= *e.Goal
}

// Summary es la frase con la cifra de ahora y la meta.
func (e Evolution) Summary() string {
	if len(e.Series) == 0 {
		return textos.CodigoBuscaNoCounts.En(idioma.ES)
	}
	lines, files, partial := e.Now()
	with := 0
	for _, s := range e.Series {
		if s.Last().Lines > 0 {
			with++
		}
	}
	out := plural(lines, "línea", "líneas") + " en " + plural(files, "archivo", "archivos") + " de " + // idioma: no
		plural(with, "proyecto", "proyectos") + " (mirados: " + strconv.Itoa(len(e.Series)) + ")" // idioma: no
	if partial {
		out = "al menos " + out // idioma: no
	}
	if e.Goal != nil {
		out += ". Meta: " + strconv.Itoa(*e.Goal) + " líneas" // idioma: no
		if e.Met() {
			out += ", cumplida" // idioma: no
		}
	}
	return out + "."
}

// SummaryIn es Summary en el idioma de ctx, para la web.
func (e Evolution) SummaryIn(ctx context.Context) string {
	if idioma.Actual(ctx) == idioma.ES {
		return e.Summary()
	}
	if len(e.Series) == 0 {
		return textos.CodigoBuscaNoCounts.T(ctx)
	}
	lines, files, partial := e.Now()
	with := 0
	for _, s := range e.Series {
		if s.Last().Lines > 0 {
			with++
		}
	}
	out := textos.CodigoBuscaSummary.T(ctx, textos.CodigoBuscaLines.T(ctx, lines), textos.CodigoBuscaFiles.T(ctx, files),
		textos.CodigoBuscaProjects.T(ctx, with)) + textos.CodigoBuscaChecked.T(ctx, len(e.Series))
	if partial {
		out = textos.CodigoBuscaAtLeast.T(ctx, out)
	}
	if e.Goal != nil {
		out += textos.CodigoBuscaGoal.T(ctx, textos.CodigoBuscaLines.T(ctx, *e.Goal))
		if e.Met() {
			out += textos.CodigoBuscaGoalMet.T(ctx)
		}
	}
	return out + "."
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// CSV escribe una fila por punto. No lleva la consulta.
func (e Evolution) CSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"proyecto", "cambio", "anotado", "lineas", "archivos", "parcial"})
	for _, s := range e.Series {
		for _, c := range s.Points {
			_ = cw.Write([]string{hojacsv.Celda(s.Project), strconv.FormatUint(c.Tx, 10), c.At.UTC().Format(time.RFC3339),
				strconv.Itoa(c.Lines), strconv.Itoa(c.Files), strconv.FormatBool(c.Partial)})
		}
	}
	cw.Flush()
	return cw.Error()
}

// own es la búsqueda id de user tal como la ve quien pide; la de otro y la que su token no alcanza no existen.
func (s *Service) own(ctx context.Context, user, id uuid.UUID) (e Evolution, err error) {
	x := &e.Search
	err = s.pool.QueryRow(ctx, `SELECT id, query, regex, match_case, whole_word, created_at, off_at IS NOT NULL, goal,
		CASE WHEN sample_until > now() THEN cardinality(sample) ELSE 0 END FROM code_searches WHERE id = $1 AND user_id = $2`,
		id, user).Scan(&x.ID, &x.Query, &x.Regex, &x.Case, &x.Word, &x.CreatedAt, &x.Off, &e.Goal, &e.Sampling)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, ErrNotFound
	}
	if err != nil {
		return e, err
	}
	_, rng := codesearch.SplitRange(x.Query)
	e.Sampleable = rng.Project != "" && !x.Off && !x.Paused()
	ok, err := s.within(ctx, s.q, x.Query)
	if err == nil && !ok {
		err = ErrNotFound
	}
	return e, err
}

// Evolution es la de una búsqueda de user, con lo que actor puede leer ahora: de un proyecto que perdió no salen ni cifras.
func (s *Service) Evolution(ctx context.Context, actor authz.Actor, user, id uuid.UUID) (Evolution, error) {
	e, err := s.own(ctx, user, id)
	if err != nil {
		return Evolution{}, err
	}
	if authz.CodeRestricted() && !authz.MayReachJigd(ctx, actor) {
		return e, nil
	}
	all := rls.Maintenance(ctx, "búsquedas guardadas: la evolución de una persona mira varias organizaciones; se filtra por cuenta y por lo que puede leer") // idioma: no
	type row struct {
		Project uuid.UUID
		Tx      int64
		At      time.Time
		Lines   int
		Files   int
		Partial bool
		Seen    int64
	}
	rows, err := s.pool.Query(all, `SELECT c.project_id, c.tx, c.at, c.lines, c.files, c.partial, coalesce(st.tx, 0)
		FROM code_search_counts c JOIN code_searches cs ON cs.id = c.search_id
		LEFT JOIN code_search_state st ON st.search_id = c.search_id AND st.project_id = c.project_id AND st.counted
		WHERE cs.id = $1 AND cs.user_id = $2 ORDER BY c.project_id, c.tx`, id, user)
	if err != nil {
		return Evolution{}, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil || len(list) == 0 {
		return e, err
	}
	ids := make([]uuid.UUID, 0)
	for _, r := range list {
		if len(ids) == 0 || ids[len(ids)-1] != r.Project {
			ids = append(ids, r.Project)
		}
	}
	names, err := s.readableNames(all, actor, ids)
	if err != nil {
		return Evolution{}, err
	}
	at := map[uuid.UUID]int{}
	for _, r := range list {
		name := names[r.Project]
		if name == "" {
			continue
		}
		i, ok := at[r.Project]
		if !ok {
			i, at[r.Project] = len(e.Series), len(e.Series)
			e.Series = append(e.Series, Series{Project: name, SeenTx: uint64(r.Seen)})
		}
		e.Series[i].Points = append(e.Series[i].Points, Count{Tx: uint64(r.Tx), At: r.At, Lines: r.Lines, Files: r.Files, Partial: r.Partial})
	}
	slices.SortFunc(e.Series, func(a, b Series) int { return strings.Compare(a.Project, b.Project) })
	return e, nil
}

// SetGoal pone o quita (nil) la meta de una búsqueda. Con meta, se avisa cuando las coincidencias de un proyecto suben.
func (s *Service) SetGoal(ctx context.Context, user, id uuid.UUID, goal *int) error {
	if goal != nil && (*goal < 0 || *goal > MaxGoal) {
		return ErrGoal
	}
	if _, err := s.own(ctx, user, id); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE code_searches SET goal = $3 WHERE id = $1 AND user_id = $2`, id, user, goal)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Sample deja pedidos los recuentos de hasta SamplePoints cambios anteriores, entre since (0: SampleDefault hacia atrás) y el
// último mirado. Los cuenta el trabajo de fondo, con el límite con el que se guardó la búsqueda. Devuelve cuántos son.
func (s *Service) Sample(ctx context.Context, actor authz.Actor, user, id uuid.UUID, since uint64) (int, error) {
	e, err := s.own(ctx, user, id)
	if err != nil {
		return 0, err
	}
	if e.Search.Off {
		return 0, ErrSampleOff
	}
	p, err := parse(ctx, e.Search)
	if err != nil {
		return 0, err
	}
	if p.rng.Project == "" {
		return 0, ErrSampleScope
	}
	if e.Search.Paused() {
		return 0, ErrSampleRegex
	}
	if authz.CodeRestricted() && !authz.MayReachJigd(ctx, actor) {
		return 0, ErrNotFound
	}
	targets, _, err := codesearch.Targets(ctx, authz.New(s.q), s.q, actor, p.rng, 1)
	if err != nil {
		return 0, err
	}
	if len(targets) != 1 {
		return 0, ErrNotFound
	}
	var tip int64
	err = s.pool.QueryRow(rls.WithOrg(ctx, targets[0].Project.OrgID), `SELECT tx FROM code_search_state
		WHERE search_id = $1 AND project_id = $2 AND counted`, id, targets[0].Project.ID).Scan(&tip)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrSampleFrom // todavía sin primer pase
	}
	if err != nil {
		return 0, err
	}
	list := spread(since, uint64(tip))
	if len(list) == 0 {
		return 0, ErrSampleFrom
	}
	tag, err := s.pool.Exec(ctx, `UPDATE code_searches SET sample = $3, sample_until = now() + make_interval(secs => $4),
		checked_at = 'epoch' WHERE id = $1 AND user_id = $2 AND (cardinality(sample) = 0 OR sample_until <= now())`,
		id, user, list, sampleLife.Seconds())
	if err == nil && tag.RowsAffected() == 0 {
		return 0, ErrSampling
	}
	return len(list), err
}

// spread son hasta SamplePoints cambios repartidos entre since y el anterior a tip, del más nuevo al más viejo.
func spread(since, tip uint64) []int64 {
	if since == 0 {
		since = 1
		if tip > SampleDefault {
			since = tip - SampleDefault
		}
	}
	if tip < 2 || since >= tip {
		return nil
	}
	span := tip - since // cuántos cambios hay de since a tip-1
	n := min(span, SamplePoints)
	out := make([]int64, 0, n)
	for i := uint64(1); i <= n; i++ {
		out = append(out, int64(tip-span*i/n))
	}
	return out
}

// backfill cuenta los cambios pendientes de la muestra en el proyecto t, ya autorizado.
func (s *Service) backfill(ctx context.Context, d due, p parsed, t codesearch.Target, wall time.Time) {
	pctx := rls.WithOrg(ctx, t.Project.OrgID)
	for i, tx := range d.Sample {
		if i >= samplesPerPass || time.Now().After(wall) || ctx.Err() != nil {
			return
		}
		seen, err := s.lookBack(pctx, p, t, uint64(tx))
		if errors.Is(err, codesearch.ErrBusy) || errors.Is(err, codesearch.ErrSearch) || err == nil && seen.Retry {
			return // en la pasada siguiente
		}
		switch {
		case err != nil: // ese @N no se puede mirar: se salta
			slog.Warn("búsquedas guardadas: no se pudo contar un cambio anterior", "busqueda", d.ID, "proyecto", t.Name(), "cambio", tx, "error", err)
		case !seen.Skip:
			c := countOf(seen)
			if _, err := s.pool.Exec(pctx, `INSERT INTO code_search_counts (search_id, project_id, tx, lines, files, partial)
				VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`, d.ID, t.Project.ID, tx, c.Lines, c.Files, c.Partial); err != nil {
				slog.Warn("búsquedas guardadas: no se pudo anotar un recuento", "busqueda", d.ID, "error", err)
				return
			}
			// Los topes valen también para la muestra: un proyecto sin cambios no pasa por note.
			if err := s.trim(ctx, pctx, d.ID, t.Project.ID); err != nil {
				slog.Warn("búsquedas guardadas: no se pudo recortar los recuentos", "busqueda", d.ID, "error", err)
			}
		}
		if _, err := s.pool.Exec(ctx, `UPDATE code_searches SET sample = array_remove(sample, $2::bigint) WHERE id = $1`, d.ID, tx); err != nil {
			slog.Warn("búsquedas guardadas: no se pudo avanzar la muestra", "busqueda", d.ID, "error", err)
			return
		}
	}
}

// lookBack busca en un cambio anterior, con el mismo gasto que un pase.
func (s *Service) lookBack(ctx context.Context, p parsed, t codesearch.Target, tx uint64) (codesearch.Watched, error) {
	held := codesearch.Enter(ctx)
	defer codesearch.Leave(held)
	if err := codesearch.Refused(held); err != nil {
		return codesearch.Watched{}, err
	}
	mem, release, err := tope.Heavy.Reserve(held, min(int64(codesearch.MemoryPerSearch), tope.Heavy.Max()))
	if err != nil {
		return codesearch.Watched{}, codesearch.ErrBusy
	}
	defer release()
	if p.trunk != "" {
		mem = jigd.WithTrunk(mem, p.trunk)
	}
	return codesearch.LookIn(mem, s.pool, s.jd, t, tx, p.m, p.filt, maxLines, lookLimit)
}

// countOf son las cifras de un pase.
func countOf(seen codesearch.Watched) Count {
	c := Count{Partial: seen.Cut}
	for _, f := range seen.Files {
		if f.Found != nil && f.Found.Matches > 0 {
			c.Files++
			c.Lines += f.Found.Matches
		}
	}
	return c
}

// lastCount es el recuento anotado más reciente hasta tx; ok dice si hay alguno.
func (s *Service) lastCount(ctx context.Context, search, project uuid.UUID, tx uint64) (c Count, ok bool, err error) {
	var at int64
	err = s.pool.QueryRow(ctx, `SELECT tx, lines, files, partial FROM code_search_counts
		WHERE search_id = $1 AND project_id = $2 AND tx <= $3 ORDER BY tx DESC LIMIT 1`, search, project, int64(tx)).
		Scan(&at, &c.Lines, &c.Files, &c.Partial)
	if errors.Is(err, pgx.ErrNoRows) {
		return Count{}, false, nil
	}
	c.Tx = uint64(at)
	return c, err == nil, err
}

// note anota el recuento de tx si es el primero o cambia, y recorta (trim). ctx es el del trabajo de fondo; pctx, el de la
// organización del proyecto.
func (s *Service) note(ctx, pctx context.Context, search, project uuid.UUID, tx uint64, c, prev Count, had bool) error {
	// Un tronco que volvió atrás (proyecto rehecho en jig): lo de más adelante ya no es su historia.
	if _, err := s.pool.Exec(pctx, `DELETE FROM code_search_counts WHERE search_id = $1 AND project_id = $2 AND tx > $3`,
		search, project, int64(tx)); err != nil {
		return err
	}
	if had && prev.Lines == c.Lines && prev.Files == c.Files && prev.Partial == c.Partial {
		return nil
	}
	if _, err := s.pool.Exec(pctx, `INSERT INTO code_search_counts (search_id, project_id, tx, lines, files, partial)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (search_id, project_id, tx)
		DO UPDATE SET lines = EXCLUDED.lines, files = EXCLUDED.files, partial = EXCLUDED.partial, at = now()`,
		search, project, int64(tx), c.Lines, c.Files, c.Partial); err != nil {
		return err
	}
	return s.trim(ctx, pctx, search, project)
}

// trim borra lo que pasa de la retención y de los topes de una búsqueda; la última cifra de cada proyecto se queda.
func (s *Service) trim(ctx, pctx context.Context, search, project uuid.UUID) error {
	if _, err := s.pool.Exec(pctx, `DELETE FROM code_search_counts WHERE search_id = $1 AND project_id = $2
		AND tx < (SELECT max(tx) FROM code_search_counts WHERE search_id = $1 AND project_id = $2)
		AND (at < now() - make_interval(secs => $3) OR tx <= (SELECT tx FROM code_search_counts
			WHERE search_id = $1 AND project_id = $2 ORDER BY tx DESC OFFSET $4 LIMIT 1))`,
		search, project, keepPoints.Seconds(), maxPoints); err != nil {
		return err
	}
	// El tope entre todos los proyectos borra lo más viejo, nunca la última cifra de cada uno.
	_, err := s.pool.Exec(ctx, `DELETE FROM code_search_counts WHERE search_id = $1 AND (project_id, tx) IN (
		SELECT project_id, tx FROM (SELECT project_id, tx, at, row_number() OVER (PARTITION BY project_id ORDER BY tx DESC) AS r
			FROM code_search_counts WHERE search_id = $1) x
		WHERE r > 1 ORDER BY at, tx LIMIT greatest((SELECT count(*) FROM code_search_counts WHERE search_id = $1) - $2, 0))`,
		search, maxSearchPoints)
	return err
}
