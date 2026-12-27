package congelacion

// Con un jigd que anuncie `freeze_windows`, jighub le pasa sus ventanas y es jig quien manda: frena también el socket local, un
// solo tronco y las reversiones del verificador. La verdad de qué ventanas hay sigue aquí; esto las iguala allí, al poner, quitar
// o abrir un pase y, si jig no contesta, desde la cola (jobs.FreezeSyncArgs). Sin ese anuncio no se le envía nada.
//
// A jig no le llegan las personas que pueden saltarse una ventana, sino las que tienen un pase abierto ahora, por su identidad
// verificada (el `sub` de su token, que es su cuenta). Por el socket local jig no las distingue: no va ninguna.
//
// Con `freeze_except`, la ventana de todo el proyecto deja fuera los troncos de las propuestas: se pueden subir versiones, no
// unirlas. Sin esa capacidad jig los cierra también. Las ya puestas sin `except` se vuelven a poner cuando aparece.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Jigd es lo que se le pide a jig sobre las ventanas; lo cumple *jigd.Client.
type Jigd interface {
	FreezeWindows(ctx context.Context) (bool, error)
	FreezeExcept(ctx context.Context) (bool, error)
	Freezes(ctx context.Context, project string) ([]jigd.JigFreeze, error)
	SetFreeze(ctx context.Context, project string, f jigd.JigFreeze) (jigd.JigFreeze, error)
	RemoveFreeze(ctx context.Context, project string, id uint64) error
}

// Enforcement es quién aplica las ventanas en esta instalación.
type Enforcement int

// Los tres casos.
const (
	OnlyJighub Enforcement = iota // jigd no sabe de ventanas, o no hay jigd
	ByJig
	Unknown // jigd no ha contestado nunca
)

const (
	pushTimeout    = 5 * time.Second // lo que espera una persona a que jig la tome antes de dejarlo a la cola
	maxJigReason   = 500             // bytes: el tope de `reason` en jig
	maxJigErrorLen = 300
)

const (
	proposalTrunks = "propuesta/*"                                                                            // lo que una ventana de todo el proyecto deja fuera en jig
	proposalsNote  = " Los troncos de las propuestas siguen abiertos: se pueden subir versiones, no unirlas." // idioma: no (sin uso: se pinta EntregaAPropuestasSiguen)
)

// Enforcement pregunta quién las aplica.
func (s *Service) Enforcement(ctx context.Context) Enforcement {
	if s.Jig == nil {
		return OnlyJighub
	}
	on, err := s.Jig.FreezeWindows(ctx)
	switch {
	case err != nil:
		return Unknown
	case on:
		return ByJig
	}
	return OnlyJighub
}

// PassUseless dice si un pase no serviría: jig aplica las ventanas y por el socket local no sabe quién pide.
func (s *Service) PassUseless(ctx context.Context) bool {
	return !s.ByNetwork && s.Enforcement(ctx) == ByJig
}

// ProposalsOpen dice si una ventana de todo el proyecto deja subir versiones de propuestas: jig las deja fuera y, por red, sabe
// además dar `land` solo en ellas. Lo que no se puede saber no se promete.
func (s *Service) ProposalsOpen(ctx context.Context) bool {
	if s.Enforcement(ctx) != ByJig {
		return false
	}
	if ok, err := s.Jig.FreezeExcept(ctx); err != nil || !ok {
		return false
	}
	if !s.ByNetwork {
		return true
	}
	if s.TrunkScope == nil {
		return false
	}
	ok, err := s.TrunkScope(ctx)
	return err == nil && ok
}

// jigRow es una ventana con lo que jig tiene de ella.
type jigRow struct {
	id                  uuid.UUID
	trunk, reason       string
	starts, ends        time.Time
	cancelled, removing bool
	jigID               *int64
	jigExempt           []string
	passes              []string // cuentas con un pase abierto, ordenadas y sin repetir
}

// want son las identidades que jig tiene que dejar pasar ahora.
func (s *Service) want(r jigRow) []string {
	if !s.ByNetwork || r.passes == nil {
		return []string{}
	}
	return r.passes
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// jigReason es el motivo dentro del tope de jig, sin partir una letra.
func jigReason(in string) string {
	if len(in) <= maxJigReason {
		return in
	}
	cut := maxJigReason - len("…")
	for cut > 0 && !utf8.RuneStart(in[cut]) {
		cut--
	}
	return in[:cut] + "…"
}

func (r jigRow) shape(exempt, except []string) jigd.JigFreeze {
	return jigd.JigFreeze{Trunk: r.trunk, Except: except, FromMs: r.starts.UnixMilli(), UntilMs: r.ends.UnixMilli(), Exempt: exempt,
		Reason: jigReason(r.reason)}
}

// except son los patrones que jig tiene que dejar fuera de esta ventana, si su jigd los entiende.
func (r jigRow) except(understood bool) []string {
	if !understood || r.trunk != "" {
		return []string{}
	}
	return []string{proposalTrunks}
}

// same dice si f es esta ventana. No basta con el identificador guardado: un jig restaurado puede volver a darlo a otra.
func (r jigRow) same(f jigd.JigFreeze) bool {
	want := r.shape(nil, nil)
	return f.Trunk == want.Trunk && f.FromMs == want.FromMs && f.UntilMs == want.UntilMs && f.Reason == want.Reason
}

const jigCols = `SELECT w.id, w.trunk, w.reason, w.starts_at, w.ends_at, w.cancelled_at IS NOT NULL, w.jig_removing, w.jig_id, w.jig_exempt,
  ARRAY(SELECT DISTINCT u.handle FROM freeze_passes f JOIN users u ON u.id = f.user_id WHERE f.window_id = w.id AND f.expires_at > $1 ORDER BY u.handle)::text[]
FROM freeze_windows w WHERE w.ends_at > $1 AND `

func (s *Service) jigRows(ctx context.Context, where string, arg any) ([]jigRow, error) {
	rows, err := s.db().Query(ctx, jigCols+where, s.Now(), arg)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(x pgx.CollectableRow) (jigRow, error) {
		var r jigRow
		err := x.Scan(&r.id, &r.trunk, &r.reason, &r.starts, &r.ends, &r.cancelled, &r.removing, &r.jigID, &r.jigExempt, &r.passes)
		return r, err
	})
}

// lock serializa, dentro del proceso, lo que se le manda a jig de un proyecto. Entre dos procesos no hace falta: una ventana
// repetida la quita la pasada siguiente.
func (s *Service) lock(project uuid.UUID) func() {
	v, _ := s.locks.LoadOrStore(project, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// JigErrorIn es un Window.JigError, que se guarda en español, en el idioma de ctx.
func JigErrorIn(ctx context.Context, stored string) string {
	if stored == textos.EntregaETroncoYaNoEnJig.En(idioma.ES) {
		return textos.EntregaETroncoYaNoEnJig.T(ctx)
	}
	if why, ok := strings.CutPrefix(stored, textos.EntregaEJigNoAcepto.T(textos.EntregaAES(), "")); ok {
		return textos.EntregaEJigNoAcepto.T(ctx, why)
	}
	return stored
}

// refusedForGood dice si repetir la misma petición a jig no la va a arreglar.
func refusedForGood(err error) (string, bool) {
	var e *jigd.Error
	if !errors.As(err, &e) || e.NotJig {
		return "", false
	}
	switch e.Code {
	case "NotFound":
		return textos.EntregaETroncoYaNoEnJig.En(idioma.ES), true
	case "InvalidArgument":
		msg := []rune(textos.EntregaEJigNoAcepto.T(textos.EntregaAES(), e.Message))
		if len(msg) > maxJigErrorLen {
			msg = msg[:maxJigErrorLen]
		}
		return string(msg), true
	}
	return "", false
}

// Sync iguala en jig las ventanas de un proyecto. Sin error y con jig que no las conoce, no hace nada.
func (s *Service) Sync(ctx context.Context, projectID uuid.UUID) error {
	switch s.Enforcement(ctx) {
	case OnlyJighub:
		return nil
	case Unknown:
		return fmt.Errorf("%w: no se sabe si aplica las ventanas", jigd.ErrUnavailable) // idioma: no (error interno)
	}
	// Pone jig al día con lo que jighub ya decidió: no actúa por nadie.
	ctx = authz.AsSystem(rls.Maintenance(ctx, "pasar a jig las ventanas de congelación")) // idioma: no (etiqueta interna de la base)
	defer s.lock(projectID)()
	p, err := store.New(s.db()).GetProjectByID(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// En duda o desligada, ese nombre en jig puede ser de otro proyecto.
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil || accounts.Replaced(p.JigdProject) {
		return nil
	}
	rows, err := s.jigRows(ctx, `w.project_id = $2 AND (w.cancelled_at IS NULL OR w.jig_removing OR w.jig_id IS NOT NULL)
ORDER BY (w.cancelled_at IS NULL), w.starts_at, w.id`, projectID) // primero las quitadas
	if err != nil || len(rows) == 0 {
		return err
	}
	listed, err := s.Jig.Freezes(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	understood, err := s.Jig.FreezeExcept(ctx)
	if err != nil {
		return fmt.Errorf("%w: no se sabe si deja fuera las propuestas", jigd.ErrUnavailable) // idioma: no (error interno)
	}
	have := map[uint64]jigd.JigFreeze{}
	for _, f := range listed {
		have[f.ID] = f
	}
	owner := map[uint64]uuid.UUID{}
	for _, r := range rows {
		if r.jigID != nil {
			owner[uint64(*r.jigID)] = r.id
		}
	}
	remove := func(f jigd.JigFreeze) error {
		if err := s.Jig.RemoveFreeze(ctx, p.JigdProject, f.ID); err != nil && !jigd.IsMissing(err) {
			return err
		}
		delete(have, f.ID)
		return nil
	}
	one := func(r jigRow) error {
		var mine []jigd.JigFreeze
		for id, f := range have {
			if of, taken := owner[id]; (!taken || of == r.id) && r.same(f) {
				mine = append(mine, f)
			}
		}
		slices.SortFunc(mine, func(a, b jigd.JigFreeze) int { return int(a.ID) - int(b.ID) })
		if r.cancelled {
			for _, f := range mine {
				if err := remove(f); err != nil {
					return err
				}
			}
			_, err := s.db().Exec(ctx, `UPDATE freeze_windows SET jig_id = NULL, jig_exempt = '{}', jig_removing = false, jig_error = '' WHERE id = $1`, r.id)
			return err
		}
		want, except := s.want(r), r.except(understood)
		var keep jigd.JigFreeze
		if i := slices.IndexFunc(mine, func(f jigd.JigFreeze) bool { return sameSet(f.Exempt, want) && sameSet(f.Except, except) }); i >= 0 {
			keep = mine[i]
		} else {
			// Las ventanas de jig no se editan: se pone la nueva antes de quitar la vieja, para no dejar el tronco abierto.
			set, err := s.Jig.SetFreeze(ctx, p.JigdProject, r.shape(want, except))
			if _, final := refusedForGood(err); final && len(mine) > 0 { // jig lleno: sitio primero
				for _, f := range mine {
					if err := remove(f); err != nil {
						return err
					}
				}
				mine = nil
				set, err = s.Jig.SetFreeze(ctx, p.JigdProject, r.shape(want, except))
			}
			if why, final := refusedForGood(err); final {
				_, dberr := s.db().Exec(ctx, `UPDATE freeze_windows SET jig_id = NULL, jig_error = $2 WHERE id = $1`, r.id, why)
				slog.WarnContext(ctx, "congelación: jig no aceptó la ventana", "proyecto", p.JigdProject, "ventana", r.id, "error", err) // idioma: no (registro)
				return dberr
			}
			if err != nil {
				return err
			}
			keep = set
		}
		for _, f := range mine {
			if f.ID != keep.ID {
				if err := remove(f); err != nil {
					return err
				}
			}
		}
		have[keep.ID], owner[keep.ID] = keep, r.id
		_, err := s.db().Exec(ctx, `UPDATE freeze_windows SET jig_id = $2, jig_exempt = $3, jig_error = ''
WHERE id = $1 AND (jig_id IS DISTINCT FROM $2 OR jig_exempt <> $3 OR jig_error <> '')`, r.id, int64(keep.ID), want)
		return err
	}
	var failed []error
	for _, r := range rows {
		if err := one(r); errors.Is(err, jigd.ErrUnavailable) || ctx.Err() != nil {
			return err // las que faltan, en la pasada siguiente
		} else if err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// SyncAll es la pasada de la cola: reintenta lo que jig no tomó, retira de jig la excepción de los pases vencidos y repone lo
// que le falte.
func (s *Service) SyncAll(ctx context.Context) error {
	if err := s.Repeat(ctx); err != nil { // antes: la que se acabe de poner también se pasa a jig
		return err
	}
	if err := s.CoverNew(ctx); err != nil {
		return err
	}
	if s.Jig == nil {
		return nil
	}
	ctx = rls.Maintenance(ctx, "pasar a jig las ventanas de congelación") // idioma: no (etiqueta interna de la base)
	rows, err := s.db().Query(ctx, `SELECT DISTINCT project_id FROM freeze_windows
WHERE ends_at > $1 AND (cancelled_at IS NULL OR jig_removing OR jig_id IS NOT NULL)`, s.Now())
	if err != nil {
		return err
	}
	projects, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	var failed []error
	for _, id := range projects {
		if err := s.Sync(ctx, id); errors.Is(err, jigd.ErrUnavailable) || ctx.Err() != nil {
			return err
		} else if err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// push pasa a jig lo que acaba de cambiar en una ventana. applied: jig ya lo tiene; pending: tiene que tenerlo y aún no.
func (s *Service) push(ctx context.Context, projectID, window uuid.UUID) (applied, pending bool) {
	if s.Enforcement(ctx) == OnlyJighub {
		return false, false
	}
	// La decisión ya está guardada: que se corte la petición no la deja sin enviar.
	send, cancel := context.WithTimeout(context.WithoutCancel(ctx), pushTimeout)
	defer cancel()
	if err := s.Sync(send, projectID); err != nil {
		slog.WarnContext(ctx, "congelación: jig aún no la tiene; se reintenta", "ventana", window, "error", err) // idioma: no (registro)
	}
	rows, err := s.jigRows(rls.Maintenance(send, "saber si jig tiene una ventana de congelación"), `w.id = $2`, window) // idioma: no (etiqueta interna de la base)
	if err != nil || len(rows) == 0 {
		return false, err != nil
	}
	r := rows[0]
	if r.cancelled {
		pending = r.removing || r.jigID != nil
	} else {
		pending = r.jigID == nil || !sameSet(r.jigExempt, s.want(r))
	}
	return !pending, pending
}

// Removing son las ventanas quitadas en jighub que jig puede seguir aplicando, porque aún no confirmó que las quitó.
func (s *Service) Removing(ctx context.Context, projectID uuid.UUID) ([]Window, error) {
	if s.Enforcement(ctx) == OnlyJighub {
		return nil, nil
	}
	rows, err := s.db().Query(ctx, `SELECT id, trunk, starts_at, ends_at, reason FROM freeze_windows
WHERE project_id = $1 AND cancelled_at IS NOT NULL AND ends_at > $2 AND (jig_removing OR jig_id IS NOT NULL)
ORDER BY starts_at, id`, projectID, s.Now())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Window, error) {
		w := Window{Pending: true}
		err := r.Scan(&w.ID, &w.Trunk, &w.Starts, &w.Ends, &w.Reason)
		return w, err
	})
}
