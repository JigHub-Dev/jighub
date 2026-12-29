// Package searchwatch guarda búsquedas de código de una persona y le avisa cuando aparece algo nuevo en los proyectos que puede
// leer (docs/diseno/BUSQUEDAS-GUARDADAS.md). Busca en el índice de texto, que ponen al día los trabajos de siempre.
package searchwatch

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/codesearch"
	"jighub/internal/diferido"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/trunks"
)

const (
	MaxPerUser = 20 // búsquedas guardadas por cuenta
	// MaxTotalPerUser cuenta todas las de la cuenta, también las que un token acotado no ve: sin él, tokens de distintos
	// proyectos sumarían 20 cada uno.
	MaxTotalPerUser = 100

	every          = 5 * time.Minute  // cada cuánto se vuelve a mirar una búsqueda
	perSweep       = 20               // búsquedas por pasada
	sweepWall      = 45 * time.Second // lo que dura como mucho una pasada
	perSearch      = 200              // proyectos que se repasan de una búsqueda por pasada
	looksPerSearch = 20               // de ellos, en cuántos se busca (los que tienen el índice en un @N nuevo)
	lookLimit      = 3 * time.Second  // plazo de buscar en un proyecto
	noticesPerUser = 10               // avisos por cuenta y pasada; lo demás queda para la siguiente
	maxLines       = codesearch.DefaultMaxMatches
	maxPrints      = 4000 // coincidencias que se recuerdan por búsqueda y proyecto
	printSize      = 8
)

var (
	ErrLimit = errors.New(textos.CodigoBuscaSavedLimit.T(idioma.Con(context.Background(), string(idioma.ES)), MaxPerUser))
	// ErrFull es el tope total. No dice cuántas hay: quien pide puede no ver algunas.
	ErrFull     = errors.New(textos.CodigoBuscaSavedFull.T(idioma.Con(context.Background(), string(idioma.ES)), MaxTotalPerUser))
	ErrNotFound = idioma.NuevoError(textos.CodigoBuscaSavedMissing)
	ErrPerson   = idioma.NuevoError(textos.CodigoBuscaSavedPeople)
	ErrToken    = idioma.NuevoError(textos.CodigoBuscaSavedToken)
)

// Mensaje es lo que la web enseña de un error de las búsquedas guardadas o de su consulta, en el idioma de ctx.
func Mensaje(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, ErrLimit):
		return textos.CodigoBuscaSavedLimit.T(ctx, MaxPerUser)
	case errors.Is(err, ErrFull):
		return textos.CodigoBuscaSavedFull.T(ctx, MaxTotalPerUser)
	case errors.Is(err, ErrGoal):
		return textos.CodigoBuscaGoalRange.T(ctx, MaxGoal)
	}
	return codesearch.Mensaje(ctx, err)
}

// Search es una búsqueda guardada.
type Search struct {
	ID        uuid.UUID
	Query     string
	Regex     bool
	Case      bool
	Word      bool
	CreatedAt time.Time
	Off       bool // apagada: el token con el que se guardó se revocó o venció
}

// Title es la consulta como se enseña: con las claves reconocidas tapadas.
func (s Search) Title() string { return claves.Redact(s.Query) }

// Paused dice que ahora no se mira: es una expresión regular y la instalación las tiene apagadas.
func (s Search) Paused() bool { return s.Regex && !codesearch.RegexOn() }

type Service struct {
	pool *pgxpool.Pool
	q    store.Querier
	jd   codesearch.TreeReader
	// scope es el del token con el que se pide (For); nil sin token.
	scope *authz.TokenScope
}

// New arma el servicio. jd solo hace falta para Sweep.
func New(pool *pgxpool.Pool, q store.Querier, jd codesearch.TreeReader) *Service {
	return &Service{pool: pool, q: q, jd: jd}
}

// List son las búsquedas guardadas de una persona.
func (s *Service) List(ctx context.Context, user uuid.UUID) ([]Search, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, query, regex, match_case, whole_word, created_at, off_at IS NOT NULL FROM code_searches
		WHERE user_id = $1 ORDER BY created_at, id`, user)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Search])
	if err != nil {
		return nil, err
	}
	shown := list[:0]
	for _, x := range list {
		ok, err := s.within(ctx, s.q, x.Query)
		if err != nil {
			return nil, err
		}
		if ok {
			shown = append(shown, x)
		}
	}
	return shown, nil
}

// parsed es una búsqueda lista para mirar.
type parsed struct {
	trunk string // el tronco de versión que se vigila ("" es principal)
	rng   codesearch.Range
	m     *codesearch.Matcher
	filt  codesearch.Filters
}

// parse lee la consulta como /buscar/codigo. Los errores de la consulta son los de codesearch (QueryError, SyntaxError…).
func parse(ctx context.Context, in Search) (parsed, error) {
	noTrunk, trunk := codesearch.SplitTrunk(in.Query)
	rest, rng := codesearch.SplitRange(noTrunk)
	pat, filt := codesearch.ParseQuery(rest)
	if !in.Regex {
		pat = codesearch.Unquote(pat)
	}
	switch {
	case len(in.Query) > 2*codesearch.MaxPattern || !utf8.ValidString(in.Query) || strings.ContainsRune(in.Query, 0):
		return parsed{}, codesearch.NuevoQueryError(textos.CodigoBuscaBadChars.T, idioma.Texto{})
	case filt.TooBig:
		return parsed{}, codesearch.NuevoQueryError(textos.CodigoBuscaTooManyFilters.T, idioma.Texto{})
	case strings.TrimSpace(pat) == "":
		return parsed{}, codesearch.NuevoQueryError(textos.CodigoBuscaNoText.T, idioma.Texto{})
	}
	m, err := codesearch.CompileFor(ctx, codesearch.Options{Pattern: pat, Regex: in.Regex, CaseSensitive: in.Case, Word: in.Word})
	if err != nil {
		return parsed{}, err
	}
	if err := codesearch.Check(m, 0, filt); err != nil {
		return parsed{}, err
	}
	if _, _, err := codesearch.Select(ctx, filt, nil); err != nil { // un lenguaje que no existe
		return parsed{}, err
	}
	if trunk != "" {
		switch {
		case trunks.ValidTrunkName(trunk) != nil:
			return parsed{}, codesearch.NuevoQueryError(textos.CodigoBuscaBadTrunkName.T, textos.CodigoBuscaTrunkOnly)
		case !strings.Contains(rng.Project, "/"):
			return parsed{}, codesearch.NuevoQueryError(textos.CodigoBuscaTrunkProject.T, textos.CodigoBuscaTrunkExample)
		case filt.ByAuthor():
			return parsed{}, codesearch.NuevoQueryError(textos.CodigoBuscaTrunkNoAgent.T, textos.CodigoBuscaRemoveFilter)
		}
	}
	return parsed{trunk: trunk, rng: rng, m: m, filt: filt}, nil
}

// Add guarda una búsqueda. Guardar otra igual devuelve la que había. Lo que ya coincide no avisa: el primer pase solo lo apunta.
func (s *Service) Add(ctx context.Context, user uuid.UUID, in Search) (Search, error) {
	in.Query = strings.TrimSpace(in.Query)
	u, err := s.q.GetUser(ctx, user)
	if err != nil {
		return Search{}, err
	}
	if !authz.ActorOf(u).IsHuman() {
		return Search{}, ErrPerson
	}
	if _, err := parse(ctx, in); err != nil {
		return Search{}, err
	}
	// Antes de mirar lo guardado: así ni el «ya la tenías» ni el tope dicen nada de las que el token no ve.
	if ok, err := s.within(ctx, s.q, in.Query); err != nil {
		return Search{}, err
	} else if !ok {
		return Search{}, ErrScope
	}
	// Guardada con un token, la pasada de fondo no alcanza más que él (internal/diferido).
	limit, err := diferido.Of(ctx, s.pool, user, s.scope)
	if errors.Is(err, diferido.ErrNoLimit) {
		return Search{}, ErrToken
	} else if err != nil {
		return Search{}, err
	}
	reopened := false // estaba apagada
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('searchwatch:' || $1::text, 0))`, user); err != nil {
			return err
		}
		const same = `SELECT id, created_at, off_at IS NOT NULL, token_kind, token_ref, token_perms, token_projects, token_orgs
			FROM code_searches WHERE user_id = $1 AND md5(query) = md5($2) AND regex = $3 AND match_case = $4 AND whole_word = $5`
		var off bool
		var old diferido.Limit
		err := tx.QueryRow(ctx, same, user, in.Query, in.Regex, in.Case, in.Word).Scan(&in.ID, &in.CreatedAt, &off,
			&old.Kind, &old.Ref, &old.Perms, &old.Projects, &old.Orgs)
		if err == nil {
			reopened = off
			return s.again(ctx, tx, user, in.ID, off, old, limit)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		n, err := s.count(ctx, tx, user)
		if err != nil {
			return err
		}
		if n >= MaxPerUser {
			return ErrLimit
		}
		var total int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM code_searches WHERE user_id = $1`, user).Scan(&total); err != nil {
			return err
		}
		if total >= MaxTotalPerUser {
			return ErrFull
		}
		return tx.QueryRow(ctx, `INSERT INTO code_searches (user_id, query, regex, match_case, whole_word, token_kind, token_ref,
			token_perms, token_projects, token_orgs) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id, created_at`,
			user, in.Query, in.Regex, in.Case, in.Word, limit.Kind, limit.Ref, limit.Perms, limit.Projects, limit.Orgs).Scan(&in.ID, &in.CreatedAt)
	})
	if err == nil && reopened {
		// Lo que entró mientras estaba apagada no se avisa de golpe: se vuelve a apuntar lo que hay.
		_, err = s.pool.Exec(rls.Maintenance(ctx, "búsquedas guardadas: al volver a encender una se olvida lo apuntado"), // idioma: no
			`DELETE FROM code_search_state WHERE search_id = $1`, in.ID)
	}
	return in, err
}

// again es guardar otra vez una que ya existía. Con un límite sano no cambia nada: quien la guarda de nuevo no lo ensancha. Una
// sesión le quita el límite; si estaba apagada o su token ya no vale, pasa a quien la guarda ahora.
func (s *Service) again(ctx context.Context, tx pgx.Tx, user, id uuid.UUID, off bool, old, mine diferido.Limit) error {
	if !off {
		if old.Kind == "" {
			return nil
		}
		if mine.Kind != "" {
			_, alive, err := diferido.Actors(ctx, tx, time.Now(), authz.Actor{ID: user}, old)
			if err != nil || alive {
				return err
			}
		}
	}
	_, err := tx.Exec(ctx, `UPDATE code_searches SET off_at = NULL, checked_at = 'epoch', cursor = '', token_kind = $2,
		token_ref = $3, token_perms = $4, token_projects = $5, token_orgs = $6 WHERE id = $1`,
		id, mine.Kind, mine.Ref, mine.Perms, mine.Projects, mine.Orgs)
	return err
}

// limitedTo dice con qué límites se mira la búsqueda; off, que no se mira porque su token se revocó o venció (queda anotado).
func (s *Service) limitedTo(ctx context.Context, id uuid.UUID, owner authz.Actor) (within []authz.Actor, off bool, err error) {
	var l diferido.Limit
	if err := s.pool.QueryRow(ctx, `SELECT off_at IS NOT NULL, token_kind, token_ref, token_perms, token_projects, token_orgs
		FROM code_searches WHERE id = $1`, id).Scan(&off, &l.Kind, &l.Ref, &l.Perms, &l.Projects, &l.Orgs); err != nil || off {
		return nil, true, err
	}
	within, alive, err := diferido.Actors(ctx, s.pool, time.Now(), owner, l)
	if err != nil {
		return nil, false, err
	}
	if !alive {
		_, err := s.pool.Exec(ctx, `UPDATE code_searches SET off_at = now() WHERE id = $1`, id)
		return nil, true, err
	}
	return within, false, nil
}

// Remove borra una búsqueda guardada de la persona.
func (s *Service) Remove(ctx context.Context, user, id uuid.UUID) error {
	if err := s.reachable(ctx, user, id); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM code_searches WHERE id = $1 AND user_id = $2`, id, user)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

type due struct {
	ID     uuid.UUID
	User   uuid.UUID
	Query  string
	Regex  bool
	Case   bool
	Word   bool
	Cursor string  // por qué proyecto va el repaso ("organización/nombre"); "" desde el principio
	Goal   *int    // la meta: con ella se avisa cuando las coincidencias suben
	Sample []int64 // los @N anteriores que faltan por contar
}

// Sweep mira las búsquedas que llevan más sin mirar. Corre en mantenimiento: qué proyectos se miran lo decide el permiso de
// ahora de cada persona.
func (s *Service) Sweep(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT id, user_id, query, regex, match_case, whole_word, cursor, goal,
		CASE WHEN sample_until > now() THEN sample ELSE '{}' END FROM code_searches
		WHERE checked_at <= now() - make_interval(secs => $1) AND off_at IS NULL ORDER BY checked_at LIMIT $2`, every.Seconds(), perSweep)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return err
	}
	wall := time.Now().Add(sweepWall)
	sent := map[uuid.UUID]int{}
	for _, d := range list {
		if time.Now().After(wall) || ctx.Err() != nil {
			break
		}
		cursor, err := s.check(ctx, d, wall, sent)
		if err != nil {
			slog.Warn("búsquedas guardadas: no se pudo mirar", "busqueda", d.ID, "error", err)
			cursor = d.Cursor
		}
		if _, err := s.pool.Exec(ctx, `UPDATE code_searches SET checked_at = now(), cursor = $2 WHERE id = $1`, d.ID, cursor); err != nil {
			return err
		}
	}
	return ctx.Err()
}

type state struct {
	tx     uint64
	seen   []byte
	primed bool // seen es la lista entera de lo que había: lo que no esté es nuevo
	cut    bool // hay más coincidencias que el tope: de este proyecto no se avisa
}

// check repasa los proyectos de una búsqueda y devuelve por dónde seguir.
func (s *Service) check(ctx context.Context, d due, wall time.Time, sent map[uuid.UUID]int) (string, error) {
	// Como en los demás avisos: el permiso de la cuenta, sin la sesión ni la red de nadie.
	ctx = authz.WithoutOrigin(authz.WithSession(ctx, nil))
	u, err := s.q.GetUser(ctx, d.User)
	if err != nil {
		return "", err
	}
	actor := authz.ActorOf(u)
	if actor.Disabled || !actor.IsHuman() || authz.CodeRestricted() && !authz.MayReachJigd(ctx, actor) {
		return "", nil
	}
	within, off, err := s.limitedTo(ctx, d.ID, actor)
	if err != nil {
		return d.Cursor, err
	}
	if off {
		return "", nil
	}
	in := Search{Query: d.Query, Regex: d.Regex, Case: d.Case, Word: d.Word}
	if in.Paused() {
		return d.Cursor, nil
	}
	p, err := parse(ctx, in)
	var syntax *codesearch.SyntaxError
	var query *codesearch.QueryError
	var lang *codesearch.UnknownLangError
	if errors.As(err, &syntax) || errors.As(err, &query) || errors.As(err, &lang) {
		return "", nil // se guardó con otras reglas: ya no se puede buscar
	}
	if err != nil {
		return d.Cursor, err
	}
	p.rng.After = d.Cursor
	targets, more, err := codesearch.Targets(ctx, authz.New(s.q), s.q, actor, p.rng, perSearch)
	if err != nil {
		return d.Cursor, err
	}
	readers := notify.NewReader(s.q)
	last, looks := d.Cursor, 0
	for _, t := range targets {
		if looks >= looksPerSearch || time.Now().After(wall) || ctx.Err() != nil {
			return last, nil
		}
		if ok, err := diferido.AllRead(ctx, s.q, within, t.Project.ID); err != nil {
			return last, err
		} else if !ok { // fuera de lo que alcanza su token: ni se mira ni se apunta
			last = t.Name()
			continue
		}
		looked, err := s.look(ctx, d, p, t, readers, sent)
		if errors.Is(err, codesearch.ErrBusy) {
			return last, nil
		}
		if err != nil {
			slog.Warn("búsquedas guardadas: no se pudo mirar el proyecto", "busqueda", d.ID, "proyecto", t.Name(), "error", err)
		}
		if looked {
			looks++
		}
		if p.rng.Project != "" && len(d.Sample) > 0 {
			s.backfill(ctx, d, p, t, wall)
		}
		last = t.Name()
	}
	if more {
		return last, nil
	}
	return "", nil
}

// look mira un proyecto si su punta es un @N que la búsqueda no ha mirado. looked dice si llegó a buscar.
func (s *Service) look(ctx context.Context, d due, p parsed, t codesearch.Target, readers *notify.Reader, sent map[uuid.UUID]int) (looked bool, err error) {
	project := t.Project.ID
	pctx := rls.WithOrg(ctx, t.Project.OrgID)
	var tip uint64
	if p.trunk == "" {
		index, err := s.q.GetIndexState(pctx, project)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		tip = uint64(max(index.IndexedTip, 0))
	} else { // la punta de otro tronco se le pregunta a jig
		if tip, err = s.trunkTip(pctx, t, p.trunk); err != nil {
			return false, err
		}
		pctx = jigd.WithTrunk(pctx, p.trunk)
	}
	if tip == 0 {
		return false, nil
	}
	var old state
	var oldTx int64
	var counted bool
	err = s.pool.QueryRow(pctx, `SELECT tx, seen, primed, cut, counted FROM code_search_state WHERE search_id = $1 AND project_id = $2`,
		d.ID, project).Scan(&oldTx, &old.seen, &old.primed, &old.cut, &counted)
	known := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	old.tx = uint64(oldTx)
	if known && old.tx == tip && counted {
		return false, nil
	}

	held := codesearch.Enter(pctx)
	defer codesearch.Leave(held)
	if err := codesearch.Refused(held); err != nil {
		return false, err
	}
	mem, release, err := tope.Heavy.Reserve(held, min(int64(codesearch.MemoryPerSearch), tope.Heavy.Max()))
	if err != nil {
		return false, codesearch.ErrBusy // sin memoria: en la pasada siguiente
	}
	defer release()
	seen, err := codesearch.LookIn(mem, s.pool, s.jd, t, tip, p.m, p.filt, maxLines, lookLimit)
	if err != nil || seen.Retry {
		return true, err
	}

	next := state{tx: tip, seen: old.seen, primed: old.primed, cut: old.cut}
	fresh := 0
	switch {
	case seen.Skip:
	case seen.Cut: // con la lista cortada no se sabe qué es nuevo: al volver a caber se apunta sin avisar
		next.seen, next.primed, next.cut = nil, false, true
	default:
		next.cut = false
		next.seen, fresh = merge(old.seen, seen.Files)
		if !old.primed {
			fresh = 0 // lo que ya había
		}
		next.primed = true
	}
	var count, prev Count
	var had, risen bool
	if !seen.Skip {
		count = countOf(seen)
		if prev, had, err = s.lastCount(pctx, d.ID, project, tip); err != nil {
			return true, err
		}
		// Contra una cifra parcial no se sabe si subió.
		risen = d.Goal != nil && had && !prev.Partial && count.Lines > prev.Lines
	}
	if fresh > 0 || risen {
		// El permiso se vuelve a preguntar justo antes de decir nada.
		ok, err := readers.UserSees(ctx, d.User, string(notify.KindSearch), project)
		if err != nil || !ok {
			return true, err
		}
		if sent[d.User] >= noticesPerUser {
			return true, nil // sin apuntar: avisa en una pasada siguiente
		}
	}
	// El recuento va con lo apuntado: si el aviso espera a otra pasada, la subida se sigue viendo entonces.
	if !seen.Skip {
		if err := s.note(ctx, pctx, d.ID, project, tip, count, prev, had); err != nil {
			return true, err
		}
	}
	// Primero se apunta hasta dónde se miró: si el aviso falla se pierde uno, pero no se repite sin fin.
	if next.seen == nil {
		next.seen = []byte{}
	}
	if _, err := s.pool.Exec(pctx, `INSERT INTO code_search_state (search_id, project_id, tx, seen, primed, cut, counted)
		VALUES ($1, $2, $3, $4, $5, $6, true) ON CONFLICT (search_id, project_id)
		DO UPDATE SET tx = EXCLUDED.tx, seen = EXCLUDED.seen, primed = EXCLUDED.primed, cut = EXCLUDED.cut, counted = true`,
		d.ID, project, int64(next.tx), next.seen, next.primed, next.cut); err != nil {
		return true, err
	}
	if fresh == 0 && !risen {
		return true, nil
	}
	sent[d.User]++
	var from, to int
	if risen {
		from, to = prev.Lines, count.Lines
	}
	return true, s.notify(ctx, d, t, tip, fresh, from, to)
}

// trunkTip es la punta de un tronco del proyecto; 0 si no lo tiene o no se puede preguntar.
func (s *Service) trunkTip(ctx context.Context, t codesearch.Target, name string) (uint64, error) {
	jd, ok := s.jd.(interface {
		Trunks(ctx context.Context, project string) (jigd.TrunksResult, error)
	})
	if !ok || t.Project.JigdDoubtMs != nil || t.Project.JigdUnlinkedName != nil {
		return 0, nil
	}
	res, err := jd.Trunks(ctx, t.Project.JigdProject)
	if err != nil {
		return 0, err
	}
	info, found := res.Find(name)
	if !found {
		return 0, nil
	}
	return info.Tip, nil
}

// merge devuelve lo que se recuerda tras un pase (lo de ahora primero, y después lo de antes, para que un archivo que falte un
// rato del índice no vuelva como nuevo) y cuántas coincidencias de ahora no estaban. La huella es de la ruta, el texto de la
// línea y cuántas iguales van antes en el archivo: mover una línea no la hace nueva.
func merge(old []byte, files []codesearch.FileResult) (kept []byte, fresh int) {
	was := make(map[string]bool, len(old)/printSize)
	for i := 0; i+printSize <= len(old); i += printSize {
		was[string(old[i:i+printSize])] = true
	}
	now := map[string]bool{}
	add := func(p string) {
		if len(now) < maxPrints && !now[p] {
			now[p] = true
			kept = append(kept, p...)
		}
	}
	for _, f := range files {
		if f.Found == nil {
			continue
		}
		times := map[string]int{}
		for _, block := range f.Found.Blocks {
			for _, l := range block {
				if !l.Hit {
					continue
				}
				text := strings.TrimSpace(l.Text)
				sum := sha256.Sum256([]byte(f.Path + "\x00" + text + "\x00" + strconv.Itoa(times[text])))
				times[text]++
				p := string(sum[:printSize])
				if !was[p] && !now[p] {
					fresh++
				}
				add(p)
			}
		}
	}
	for i := 0; i+printSize <= len(old); i += printSize {
		add(string(old[i : i+printSize]))
	}
	return kept, fresh
}

// notify avisa de las líneas nuevas o, con to > from, de que las coincidencias subieron en una búsqueda con meta.
func (s *Service) notify(ctx context.Context, d due, t codesearch.Target, tx uint64, fresh, from, to int) error {
	in := Search{Query: d.Query, Regex: d.Regex, Case: d.Case, Word: d.Word}
	title, href := Notice(in, t.Org, t.Project.Slug, tx, fresh)
	if to > from {
		title = RiseTitle(in, t.Org, t.Project.Slug, tx, from, to)
	}
	subject := "búsqueda " + d.ID.String() // idioma: no
	_, err := s.q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{
		UserID: d.User, ProjectID: &t.Project.ID, Kind: string(notify.KindSearch), Subject: subject, Title: title, Href: href, Detail: []byte("{}"),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{
			UserID: d.User, ProjectID: &t.Project.ID, Kind: string(notify.KindSearch), Urgency: string(notify.Immediate), Subject: subject,
			Title: title, Href: href, Detail: []byte("{}"),
		})
	}
	return err
}

// shortTitle es la consulta, tapada y recortada para el título de un aviso.
func shortTitle(in Search) string {
	shown := in.Title()
	if r := []rune(shown); len(r) > 60 {
		shown = string(r[:59]) + "…"
	}
	return shown
}

// RiseTitle es el título del aviso de que una búsqueda con meta subió.
func RiseTitle(in Search, org, project string, tx uint64, from, to int) string {
	return "«" + shortTitle(in) + "» sube de " + strconv.Itoa(from) + " a " + strconv.Itoa(to) + " líneas en " + org + "/" + project + // idioma: no
		" (@" + strconv.FormatUint(tx, 10) + ")"
}

// Notice es el título y el enlace del aviso. Una consulta con una clave reconocida va tapada en el título y no va en el enlace.
func Notice(in Search, org, project string, tx uint64, fresh int) (title, href string) {
	shown := shortTitle(in)
	n := "@" + strconv.FormatUint(tx, 10)
	what := "Aparece «" + shown + "»" // idioma: no
	if fresh > 1 {
		what = "«" + shown + "»: " + strconv.Itoa(fresh) + " líneas nuevas" // idioma: no
	}
	title = what + " en " + org + "/" + project + " (" + n + ")" // idioma: no
	if in.Title() != in.Query {
		return title, "/ajustes/busquedas"
	}
	noTrunk, trunk := codesearch.SplitTrunk(in.Query)
	rest, _ := codesearch.SplitRange(noTrunk)
	v := url.Values{"q": {rest}, "modo": {"texto"}, "en": {n}}
	if trunk != "" {
		v.Set("tronco", trunk)
		v.Set("en", trunk+n)
	}
	for key, on := range map[string]bool{"re": in.Regex, "may": in.Case, "pal": in.Word} {
		if on {
			v.Set(key, "1")
		}
	}
	return title, "/" + url.PathEscape(org) + "/" + url.PathEscape(project) + "/buscar?" + v.Encode()
}

// Export son las búsquedas guardadas de una persona, para «mis datos».
func Export(ctx context.Context, pool *pgxpool.Pool, user uuid.UUID) ([]byte, error) {
	var out []byte
	err := pool.QueryRow(ctx, `SELECT coalesce(json_agg(json_build_object('consulta', query, 'expresion_regular', regex,
		'mayusculas', match_case, 'palabra_completa', whole_word, 'meta', goal, 'creada', created_at) ORDER BY created_at), '[]')
		FROM code_searches WHERE user_id = $1`, user).Scan(&out)
	return out, err
}
