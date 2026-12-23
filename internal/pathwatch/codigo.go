package pathwatch

// «Avisarme si cambia esta función o estas líneas» (docs/diseno/AVISOS-DE-CODIGO.md). Como los avisos de ruta, pero siguiendo lo
// pedido a través de los cambios del tronco principal. Es solo de personas y el permiso se comprueba al avisar.

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

const (
	MaxCodePerProject = 20  // funciones y tramos de una persona en un proyecto
	MaxCodeTotal      = 100 // en la instalación (o la organización, con RLS)
	stepsPerPass      = 20  // cambios que se siguen de una vez; lo demás, en la pasada siguiente
	noticesPerPass    = 10  // avisos por cuenta y pasada; lo demás queda sin apuntar y avisa después
)

var (
	ErrCodeLimit = errors.New("llegaste al tope de funciones y líneas seguidas (" + strconv.Itoa(MaxCodePerProject) + " por proyecto y " + strconv.Itoa(MaxCodeTotal) + " en total): quita alguna antes de añadir otra")
	ErrNoCode    = errors.New("no puedes ver el código de este proyecto")
)

// Code es una función o un tramo que alguien sigue.
type Code struct {
	ID     uuid.UUID
	Path   string
	Symbol string // «Tipo.nombre» o «nombre»; vacío si son líneas
	From   int
	To     int
	Lost   bool // ya no se puede seguir: avisa cualquier cambio del archivo
	Users  bool // el aviso dice quién la usa
}

// CodeService sigue funciones y líneas. Src puede ser nil para listar y quitar.
type CodeService struct {
	pool *pgxpool.Pool
	q    store.Querier
	src  Source
}

// NewCode crea el servicio.
func NewCode(pool *pgxpool.Pool, q store.Querier, src Source) *CodeService {
	return &CodeService{pool: pool, q: q, src: src}
}

func symbolName(symbol, scope string) string {
	if scope != "" {
		return scope + "." + symbol
	}
	return symbol
}

// List son las funciones y tramos que la persona sigue en el proyecto.
func (s *CodeService) List(ctx context.Context, project, user uuid.UUID) ([]Code, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, path, CASE WHEN scope = '' THEN symbol ELSE scope || '.' || symbol END, from_line, to_line, lost, with_users
		FROM code_watches WHERE project_id = $1 AND user_id = $2 ORDER BY path, from_line, id`, project, user)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Code])
}

// mayCode dice si la persona puede llegar al código cuando el código está cerrado.
func (s *CodeService) mayCode(ctx context.Context, user uuid.UUID) (bool, error) {
	if !authz.CodeRestricted() {
		return true, nil
	}
	u, err := s.q.GetUser(ctx, user)
	if err != nil {
		return false, err
	}
	return authz.MayReachJigd(ctx, authz.ActorOf(u)), nil
}

// Add empieza a seguir lo pedido desde tip. Quien llama ya comprobó que la persona lee el proyecto. Repetirlo no añade otra.
func (s *CodeService) Add(ctx context.Context, p store.Project, user uuid.UUID, in CodeSpec, tip uint64) (Code, error) {
	rel, err := Clean(in.Path)
	if err != nil {
		return Code{}, err
	}
	in.Path, in.Symbol = rel, strings.TrimSpace(in.Symbol)
	if in.Symbol == "" && in.From == 0 || len(in.Symbol) > 250 {
		return Code{}, ErrSpec
	}
	if in.Users && in.Symbol == "" {
		return Code{}, ErrUsers
	}
	ok, err := s.mayCode(ctx, user)
	if err != nil {
		return Code{}, err
	}
	if !ok {
		return Code{}, ErrNoCode
	}
	data, found, err := read(ctx, s.src, p.JigdProject, tip, rel)
	if err != nil {
		return Code{}, err
	}
	if !found {
		return Code{}, ErrNotThere
	}
	m, err := locate(data, in)
	if err != nil {
		return Code{}, err
	}
	out := Code{Path: m.Path, From: m.From, To: m.To, Users: in.Users}
	if m.Symbol != "" {
		out.Symbol = symbolName(m.Symbol, m.Scope)
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('codewatch:' || $1::text, 0))`, user); err != nil {
			return err
		}
		// De una función solo hay una; de las líneas, una por tramo.
		err := tx.QueryRow(ctx, `SELECT id FROM code_watches WHERE project_id = $1 AND user_id = $2 AND path = $3 AND symbol = $4 AND scope = $5
			AND NOT lost AND (symbol <> '' OR from_line = $6 AND to_line = $7) LIMIT 1`,
			p.ID, user, m.Path, m.Symbol, m.Scope, m.From, m.To).Scan(&out.ID)
		if err == nil { // repetirlo cambia si se quiere saber quién la usa
			_, err = tx.Exec(ctx, `UPDATE code_watches SET with_users = $2 WHERE id = $1`, out.ID, in.Users)
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO code_watches (project_id, user_id, path, symbol, scope, from_line, to_line, tx, with_users)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`, p.ID, user, m.Path, m.Symbol, m.Scope, m.From, m.To, int64(tip), in.Users).Scan(&out.ID); err != nil {
			return err
		}
		var here, total int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE project_id = $2), count(*) FROM code_watches WHERE user_id = $1`,
			user, p.ID).Scan(&here, &total); err != nil {
			return err
		}
		if here > MaxCodePerProject || total > MaxCodeTotal {
			return ErrCodeLimit
		}
		return nil
	})
	if err != nil {
		return Code{}, err
	}
	return out, nil
}

// Remove deja de seguir una; false si no era de esa persona en ese proyecto.
func (s *CodeService) Remove(ctx context.Context, project, user, id uuid.UUID) (bool, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM code_watches WHERE id = $1 AND project_id = $2 AND user_id = $3`, id, project, user)
	return tag.RowsAffected() > 0, err
}

type codeWatch struct {
	ID            uuid.UUID
	User          uuid.UUID
	Path          string
	Symbol, Scope string
	From, To      int
	Lost          bool
	Tx            int64
	Users         bool
}

// Sweep mira los proyectos con código seguido, primero los que llevan más sin mirar.
func (s *CodeService) Sweep(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT project_id FROM code_watches GROUP BY project_id ORDER BY min(checked_at) LIMIT $1`, perSweep)
	if err != nil {
		return err
	}
	projects, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	sent, searched := map[uuid.UUID]int{}, map[uuid.UUID]int{}
	for _, id := range projects {
		if err := s.check(ctx, id, sent, searched); err != nil {
			slog.Warn("avisos de código: no se pudo mirar el proyecto", "proyecto", id, "error", err)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE code_watches SET checked_at = now() WHERE project_id = $1`, id); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *CodeService) check(ctx context.Context, project uuid.UUID, sent, searched map[uuid.UUID]int) error {
	var upTo int64
	err := s.pool.QueryRow(ctx, `SELECT touch_tip FROM trunk_index_state WHERE project_id = $1`, project).Scan(&upTo)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT id, user_id, path, symbol, scope, from_line, to_line, lost, tx, with_users
		FROM code_watches WHERE project_id = $1 AND tx < $2 ORDER BY checked_at, id`, project, upTo)
	if err != nil {
		return err
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[codeWatch])
	if err != nil || len(due) == 0 {
		return err
	}
	p, err := s.q.GetProjectByID(ctx, project)
	if err != nil {
		return err
	}
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return nil
	}
	readers := notify.NewReader(s.q)
	var failed []error
	for _, w := range due {
		if sent[w.User] >= noticesPerPass {
			continue
		}
		told, err := s.follow(ctx, readers, p, w, upTo, searched)
		if told {
			sent[w.User]++
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// passed es lo que dio de sí seguir una marca en una pasada.
type passed struct {
	at       mark
	upTo     int64
	n, last  int64 // cambios de otros que avisan, y el último
	moved    bool
	lostHere bool // se perdió en esta pasada
}

// advance sigue la marca por los cambios que tocaron su archivo, en orden. Los propios también la mueven, pero no avisan.
func (s *CodeService) advance(ctx context.Context, p store.Project, w codeWatch, upTo int64) (passed, error) {
	out := passed{at: mark{Path: w.Path, Symbol: w.Symbol, Scope: w.Scope, From: w.From, To: w.To, Lost: w.Lost}, upTo: upTo}
	cur := w.Tx
	for n := 0; ; n++ {
		var tx int64
		var quiet bool
		// No avisan lo propio (con el nombre de ahora o de antes), lo de agentes silenciados ni la historia traída.
		err := s.pool.QueryRow(ctx, `SELECT i.tx, (i.kind = 'import'
				OR lower(coalesce(i.human, '')) = lower(u.handle) OR lower(i.agent) = lower(u.handle)
				OR EXISTS (SELECT 1 FROM renamed_names r WHERE r.kind = 'user' AND r.subject = u.id AND r.slug IN (lower(coalesce(i.human, '')), lower(i.agent)))
				OR EXISTS (SELECT 1 FROM muted_agents m WHERE m.user_id = u.id AND m.agent IN (i.agent, coalesce(i.human, ''))))
			FROM path_touch t JOIN trunk_index i ON i.project_id = t.project_id AND i.tx = t.tx, users u
			WHERE u.id = $4 AND t.project_id = $1 AND t.tx > $2 AND t.tx <= $3 AND t.path = $5 ORDER BY t.tx LIMIT 1`,
			p.ID, cur, upTo, w.User, out.at.Path).Scan(&tx, &quiet)
		if errors.Is(err, pgx.ErrNoRows) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		if n >= stepsPerPass {
			out.upTo = cur
			return out, nil
		}
		got := fateChanged // de un archivo entero, cualquier cambio cuenta
		if !out.at.Lost {
			if out.at, got, err = step(ctx, s.src, p.JigdProject, uint64(tx), out.at); err != nil {
				return out, err
			}
		}
		cur = tx
		if got == fateSame {
			continue
		}
		if got == fateLost {
			out.lostHere = true
		}
		if quiet {
			continue
		}
		out.n, out.last = out.n+1, tx
		out.moved = out.moved || got == fateMoved
	}
}

// follow sigue una marca, apunta por dónde va y avisa si toca. told dice si dejó un aviso.
func (s *CodeService) follow(ctx context.Context, readers *notify.Reader, p store.Project, w codeWatch, upTo int64, searched map[uuid.UUID]int) (told bool, err error) {
	got, err := s.advance(ctx, p, w, upTo)
	if err != nil {
		return false, err
	}
	// Primero se apunta hasta dónde se miró: si el aviso falla se pierde uno, pero no se repite sin fin.
	tag, err := s.pool.Exec(ctx, `UPDATE code_watches SET tx = $3, path = $4, from_line = $5, to_line = $6, lost = $7 WHERE id = $1 AND tx = $2`,
		w.ID, w.Tx, got.upTo, got.at.Path, got.at.From, got.at.To, got.at.Lost)
	if err != nil || tag.RowsAffected() == 0 || got.n == 0 {
		return false, err
	}
	ok, err := readers.UserSees(ctx, w.User, string(notify.KindPath), p.ID)
	if err != nil || !ok {
		return false, err
	}
	if ok, err = s.mayCode(ctx, w.User); err != nil || !ok {
		return false, err
	}
	level, err := s.q.GetSubscriptionLevel(ctx, store.GetSubscriptionLevelParams{UserID: w.User, ProjectID: p.ID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if level == string(notify.LevelSilent) {
		return false, nil
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return false, err
	}
	title, href := codeNotice(org.Slug+"/"+p.Slug, w, got)
	subject := "codigo " + w.ID.String()
	body, detail := "", []byte("{}")
	if w.Users && w.Symbol != "" {
		if searched[w.User] < usesPerPass {
			searched[w.User]++
			body, detail = s.usedBy(ctx, w.User, p, w, got)
		} else {
			body = "No miré quién la usa: hubo demasiados avisos a la vez."
		}
	}
	_, err = s.q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{
		UserID: w.User, ProjectID: &p.ID, Kind: string(notify.KindPath), Subject: subject, Title: title, Body: body, Href: href, Detail: detail,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{
			UserID: w.User, ProjectID: &p.ID, Kind: string(notify.KindPath), Urgency: string(notify.Immediate), Subject: subject,
			Title: title, Body: body, Href: href, Detail: detail,
		})
	}
	return err == nil, err
}

// codeNotice es el título y el enlace del aviso. Cuando no se pudo seguir, lo dice.
func codeNotice(project string, w codeWatch, got passed) (title, href string) {
	name := what(w.Symbol, w.Scope, w.From, w.To)
	switch {
	case got.lostHere:
		title = "No pude seguir " + name + " de " + w.Path + ": desde ahora te aviso por cualquier cambio de " + got.at.Path
	case w.Lost:
		title = "Cambió " + got.at.Path + ", donde seguías " + name
	case got.moved && got.at.Path != w.Path:
		title = "Se movió " + name + " de " + w.Path + " a " + got.at.Path
	default:
		title = "Cambió " + name + " de " + w.Path
	}
	tx := strconv.FormatInt(got.last, 10)
	if got.n == 1 {
		return title + " en " + project + " (@" + tx + ")", "/" + project + "/cambio/" + tx
	}
	segs := strings.Split(got.at.Path, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return title + " en " + project + ": " + strconv.FormatInt(got.n, 10) + " cambios, el último @" + tx,
		"/" + project + "/historia/" + strings.Join(segs, "/")
}

// ExportCode son las funciones y líneas que sigue una persona, para «mis datos».
func ExportCode(ctx context.Context, pool *pgxpool.Pool, user uuid.UUID) ([]byte, error) {
	var out []byte
	err := pool.QueryRow(ctx, `SELECT coalesce(json_agg(json_build_object('proyecto_id', w.project_id, 'archivo', w.path, 'nombre', w.symbol,
			'desde', w.from_line, 'hasta', w.to_line) ORDER BY p.slug, w.path, w.from_line), '[]')
		FROM code_watches w JOIN projects p ON p.id = w.project_id WHERE w.user_id = $1`, user).Scan(&out)
	return out, err
}
