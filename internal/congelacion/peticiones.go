package congelacion

// Pedir un pase (docs/diseno/VENTANAS-DE-CONGELACION.md). Las personas de la excepción lo abren solas (OpenPass); las demás que
// pueden meter cambios lo piden con su motivo, y lo aprueba o rechaza en la web otra persona que administra el proyecto. Pedir
// no da nada; aprobar es dar, así que queda para una persona sin token y nunca para quien lo pidió.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// MaxPending son las peticiones de pase sin decidir que caben en un proyecto, contando solo las que lista Requests.
const MaxPending = 20

// PassRequest es un pase pedido y sin decidir.
type PassRequest struct {
	ID      uuid.UUID
	Window  uuid.UUID
	UserID  uuid.UUID
	Handle  string
	Reason  string
	Created time.Time
	// FromOrg: la ventana es de toda la organización, y el pase solo lo aprueba un dueño de ella.
	FromOrg bool
}

// Requests son las peticiones sin decidir de las ventanas vivas del proyecto, la más antigua primero. Quién las ve lo decide
// quien llama.
func (s *Service) Requests(ctx context.Context, projectID uuid.UUID) ([]PassRequest, error) {
	rows, err := s.db().Query(ctx, `SELECT f.id, f.window_id, f.user_id, u.handle, f.reason, f.created_at, COALESCE(w.org_freeze_org = w.org_id, false)
FROM freeze_passes f JOIN users u ON u.id = f.user_id JOIN freeze_windows w ON w.id = f.window_id
WHERE f.project_id = $1 AND f.pending AND w.cancelled_at IS NULL AND w.ends_at > $2 ORDER BY f.created_at, f.id`, projectID, s.Now())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (PassRequest, error) {
		var x PassRequest
		err := r.Scan(&x.ID, &x.Window, &x.UserID, &x.Handle, &x.Reason, &x.Created, &x.FromOrg)
		return x, err
	})
}

// RequestPass pide un pase para la ventana window a nombre de quien llama, una persona que puede meter cambios.
func (s *Service) RequestPass(ctx context.Context, c accounts.Caller, p store.Project, window uuid.UUID, why string) (PassRequest, error) {
	if !c.Actor.IsHuman() || !s.az.Can(ctx, c.Actor, authz.ProjectLand, authz.ProjectRes(p)) {
		return PassRequest{}, refuse(accounts.KindForbidden, "Un pase lo pide una persona que pueda meter cambios en este proyecto; a sus agentes no les vale.")
	}
	reason, err := cleanReason(why)
	if err != nil {
		return PassRequest{}, refuse(accounts.KindInvalid, "Escribe para qué necesitas el pase (hasta %d caracteres).", MaxReason)
	}
	if s.PassUseless(ctx) {
		return PassRequest{}, refuse(accounts.KindConflict, "Aquí un pase no dejaría entrar nada: jig no distingue a las personas por su socket local. Para dejar entrar algo hay que quitar la ventana.")
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	now := s.Now().UTC()
	out := PassRequest{Window: window, UserID: c.Actor.ID, Handle: c.Actor.Handle, Reason: reason, Created: now}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "freeze:"+p.ID.String()); err != nil {
			return err
		}
		var exempt []uuid.UUID
		err := tx.QueryRow(ctx, `SELECT exempt FROM freeze_windows WHERE id = $1 AND project_id = $2 AND cancelled_at IS NULL AND ends_at > $3`,
			window, p.ID, now).Scan(&exempt)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(accounts.KindNotFound, "Esa ventana no existe, ya acabó o la quitaron.")
		}
		if err != nil {
			return err
		}
		for _, id := range exempt {
			if id == c.Actor.ID {
				return refuse(accounts.KindConflict, "No necesitas pedirlo: estás entre quienes abren su pase, en la página Congelación.")
			}
		}
		var mine, all int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE f.window_id = $2 AND f.user_id = $3), count(*)
FROM freeze_passes f JOIN freeze_windows w ON w.id = f.window_id
WHERE f.project_id = $1 AND f.pending AND w.cancelled_at IS NULL AND w.ends_at > $4`, p.ID, window, c.Actor.ID, now).Scan(&mine, &all); err != nil {
			return err
		}
		if mine > 0 {
			return refuse(accounts.KindConflict, "Ya lo pediste: espera a que lo decidan.")
		}
		if all >= MaxPending {
			return refuse(accounts.KindConflict, "Hay %d peticiones de pase sin decidir, que son el máximo.", MaxPending)
		}
		if err := tx.QueryRow(ctx, `INSERT INTO freeze_passes (project_id, window_id, user_id, reason, created_at, expires_at, pending)
VALUES ($1, $2, $3, $4, $5, $5, true) RETURNING id`, p.ID, window, c.Actor.ID, reason, now).Scan(&out.ID); err != nil {
			return err
		}
		return audit.Write(ctx, store.New(tx), audit.Event{OrgID: &p.OrgID, Action: audit.FreezePassRequested, ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.IP, Detail: map[string]any{"ventana": window.String(), "motivo": reason}}.By(c.Actor))
	})
	if err != nil {
		return PassRequest{}, err
	}
	s.askAdmins(ctx, p, out)
	s.passed(ctx, p.ID, PassEvent{ID: out.ID, Window: window, Handle: out.Handle, State: PassAsked, By: out.Handle})
	return out, nil
}

// decides dice si actor puede resolver una petición: una persona con su sesión, sin token, que administra el proyecto.
func (s *Service) decides(ctx context.Context, actor authz.Actor, p store.Project) bool {
	return actor.Token == nil && s.manages(ctx, actor, p)
}

const onlyDeciders = "Un pase pedido lo decide en la web una persona que administra el proyecto."

// ApprovePass abre el pase pedido: desde ahora y durante PassTTL.
func (s *Service) ApprovePass(ctx context.Context, c accounts.Caller, p store.Project, request uuid.UUID) (Pass, error) {
	if !s.decides(ctx, c.Actor, p) {
		return Pass{}, refuse(accounts.KindForbidden, onlyDeciders)
	}
	if s.PassUseless(ctx) {
		return Pass{}, refuse(accounts.KindConflict, "Aquí un pase no dejaría entrar nada: para dejar entrar algo hay que quitar la ventana.")
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	now := s.Now().UTC()
	out := Pass{Created: now}
	var user, window uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var starts, ends time.Time
		var fromOrg bool
		err := tx.QueryRow(ctx, `SELECT f.user_id, f.window_id, f.reason, u.handle, w.starts_at, w.ends_at, COALESCE(w.org_freeze_org = w.org_id, false)
FROM freeze_passes f JOIN freeze_windows w ON w.id = f.window_id JOIN users u ON u.id = f.user_id
WHERE f.id = $1 AND f.project_id = $2 AND f.pending AND w.cancelled_at IS NULL AND w.ends_at > $3 FOR UPDATE OF f`,
			request, p.ID, now).Scan(&user, &window, &out.Reason, &out.Handle, &starts, &ends, &fromOrg)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(accounts.KindNotFound, "Esa petición ya no está: la decidieron o la ventana acabó.")
		}
		if err != nil {
			return err
		}
		// Un proyecto no abre huecos en lo que puso su organización.
		if fromOrg && !s.ManagesOrg(ctx, c.Actor, p.OrgID) {
			return refuse(accounts.KindForbidden, "Esa congelación es de toda la organización: el pase lo aprueba un dueño de la organización.")
		}
		if user == c.Actor.ID {
			return refuse(accounts.KindForbidden, "Tu propio pase lo aprueba otra persona.")
		}
		u, err := store.New(tx).GetUser(ctx, user)
		if err != nil {
			return err
		}
		if who := authz.ActorOf(u); who.Disabled || !s.az.Can(ctx, who, authz.ProjectLand, authz.ProjectRes(p)) {
			return refuse(accounts.KindConflict, "@%s ya no puede meter cambios en este proyecto.", out.Handle)
		}
		if !(Window{Starts: starts, Ends: ends}).Open(now) {
			return refuse(accounts.KindConflict, "La ventana todavía no empezó: aprueba el pase cuando vaya a regir.")
		}
		out.Expires = now.Add(PassTTL)
		if ends.Before(out.Expires) {
			out.Expires = ends
		}
		if _, err := tx.Exec(ctx, `UPDATE freeze_passes SET pending = false, approved_by = $2, created_at = $3, expires_at = $4 WHERE id = $1`,
			request, c.Actor.ID, now, out.Expires); err != nil {
			return err
		}
		return audit.Write(ctx, store.New(tx), audit.Event{OrgID: &p.OrgID, Action: audit.FreezePass, ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.IP, Detail: map[string]any{"ventana": window.String(), "motivo": out.Reason, "hasta": out.Expires, "de": out.Handle}}.By(c.Actor))
	})
	if err != nil {
		return Pass{}, err
	}
	_, out.Pending = s.push(ctx, p.ID, window)
	s.passed(ctx, p.ID, PassEvent{ID: request, Window: window, Handle: out.Handle, State: PassApproved, By: c.Actor.Handle, Expires: out.Expires})
	s.tellProject(ctx, p, []uuid.UUID{user}, notify.KindPassRequest, "pase abierto "+request.String(), "Tienes un pase",
		"Vale hasta el "+When(out.Expires)+" para lo que hagas con tu cuenta.")
	return out, nil
}

// RejectPass descarta una petición. También puede retirarla quien la pidió.
func (s *Service) RejectPass(ctx context.Context, c accounts.Caller, p store.Project, request uuid.UUID) error {
	ctx = rls.WithOrg(ctx, p.OrgID)
	admin := s.decides(ctx, c.Actor, p)
	var user, window uuid.UUID
	var handle string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `DELETE FROM freeze_passes WHERE id = $1 AND project_id = $2 AND pending AND ($3 OR user_id = $4)
RETURNING user_id, window_id, (SELECT handle FROM users u WHERE u.id = freeze_passes.user_id)`,
			request, p.ID, admin, c.Actor.ID).Scan(&user, &window, &handle)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(accounts.KindNotFound, "No hay esa petición, o no te toca decidirla.")
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, store.New(tx), audit.Event{OrgID: &p.OrgID, Action: audit.FreezePassRejected, ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.IP, Detail: map[string]any{"peticion": request.String()}}.By(c.Actor))
	})
	if err == nil && user != c.Actor.ID {
		s.tellProject(ctx, p, []uuid.UUID{user}, notify.KindPassRequest, "pase rechazado "+request.String(), "No te dieron el pase",
			"La congelación sigue para ti. Habla con quien administra el proyecto si no puede esperar.")
	}
	if err == nil {
		state := PassRejected
		if user == c.Actor.ID {
			state = PassWithdrawn
		}
		s.passed(ctx, p.ID, PassEvent{ID: request, Window: window, Handle: handle, State: state, By: c.Actor.Handle})
	}
	return err
}

func (s *Service) askAdmins(ctx context.Context, p store.Project, r PassRequest) {
	ids, err := notify.Maintainers(ctx, store.New(s.db()), s.az, p)
	if err != nil {
		slog.WarnContext(ctx, "congelación: no se pudo avisar de un pase pedido", "proyecto", p.JigdProject, "error", err)
		return
	}
	var others []uuid.UUID
	for _, id := range ids {
		if id != r.UserID {
			others = append(others, id)
		}
	}
	s.tellProject(ctx, p, others, notify.KindPassRequest, "pase pedido "+r.ID.String(), "@"+r.Handle+" pide un pase para una congelación",
		"Motivo: "+r.Reason+". Se decide en la página Congelación.")
}

// tellProject deja un aviso del proyecto en la bandeja de cada cuenta que pueda ver su clase; el nombre del proyecto va detrás
// del título. Lo que falle se anota y no corta lo que ya se hizo.
func (s *Service) tellProject(ctx context.Context, p store.Project, users []uuid.UUID, kind notify.Kind, subject, title, body string) {
	if err := s.tell(ctx, p, users, kind, subject, title, body, "/congelacion", nil); err != nil {
		slog.WarnContext(ctx, "congelación: no se pudo dejar un aviso", "proyecto", p.JigdProject, "error", err)
	}
}

// tell es tellProject con la página del proyecto adonde lleva (empieza por /) y el @N, si lo hay.
func (s *Service) tell(ctx context.Context, p store.Project, users []uuid.UUID, kind notify.Kind, subject, title, body, page string, tx *int64) error {
	if len(users) == 0 {
		return nil
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	q := store.New(s.db())
	org, err := q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return err
	}
	name := org.Slug + "/" + p.Slug
	detail, err := json.Marshal(map[string]any{"correo": notify.CatReview})
	if err != nil {
		return err
	}
	title, href, k := title+" en "+name, "/"+name+page, string(kind)
	readers := notify.NewReader(q)
	for _, user := range users {
		sees, err := readers.UserSees(ctx, user, k, p.ID)
		if err != nil {
			return err
		}
		if !sees {
			continue
		}
		_, err = q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{UserID: user, ProjectID: &p.ID, Kind: k,
			Subject: subject, Title: title, Body: body, Href: href, Detail: detail})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = q.InsertNotification(ctx, store.InsertNotificationParams{UserID: user, ProjectID: &p.ID, Kind: k,
				Urgency: string(notify.Immediate), Subject: subject, Title: title, Body: body, Href: href, Tx: tx, Detail: detail})
		}
		if err != nil {
			return err
		}
	}
	return nil
}
