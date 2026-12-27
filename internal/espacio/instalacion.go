package espacio

// El tope de toda la instalación (Service.Total, JIGHUB_STORAGE_TOTAL_MB): la suma de los topes por dueño no cabe en el disco
// (200 cuentas de 5 GB sobre 70 GB), así que además del tope de cada dueño hay uno para todo el contenido junto: el de los
// proyectos en jig, lo que jighub guarda en archivos y en la base a cuenta de alguien y las copias de proyectos borrados. Lo que
// queda fuera de él en el disco (sistema, PostgreSQL y sus índices, respaldos) es la reserva: docs/CUENTAS-Y-PERMISOS.md,
// «Tope de la instalación».
//
// Un `land` directo no pasa por jighub, así que lo único que lo frena es el tope de cada proyecto en jig. El invariante es: lo
// guardado más lo que los topes puestos en jig dejan crecer todavía no pasa de Total. Para cumplirlo, lo que se deja crecer a los
// proyectos de un dueño sale de la mitad de lo libre si está en marcha, o de un cuarto entre todos si está quieto (landShare);
// lo demás queda para lo que entra por jighub, que se comprueba antes de guardarlo. En este proceso, decidir la parte de un dueño y
// prometerla van de uno en uno (s.global); mientras jig contesta, y mientras se guarda, no se tiene ese turno: lo que se va a
// poner o a anotar queda prometido (s.pledges) para que los demás lo resten.

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// noCeiling es el techo de un dueño sin tope propio cuando solo manda el de la instalación (lejos de desbordar al sumar).
const noCeiling = math.MaxInt64 / 16

// sumTries es cuántas veces se vuelve a sumar la instalación si entretanto se confirmó algo prometido.
const sumTries = 3

// installationEvery es cada cuántos minutos la vuelta repasa a todos los dueños cuando hay tope de instalación.
const installationEvery = 10

// installation es lo de toda la instalación visto desde un dueño.
type installation struct {
	total int64
	// files: todo lo que no es de jig, de todos (incluido lo de este dueño). otherBytes: lo que ocupan en jig los proyectos de los
	// demás. otherHeadroom: lo que sus topes les dejan crecer todavía.
	files, otherBytes, otherHeadroom int64
	// orgs son las organizaciones con proyectos y activeOrgs las que cambiaron hace poco: con ellas se reparte.
	orgs, activeOrgs int64
}

// errNoRoom es que lo que se quiere apartar dejó de caber en la instalación mientras se medía.
var errNoRoom = errors.New("no cabe en la instalación") // idioma: no

// loadInstallation pone en st lo de la instalación. Sin tope de instalación no consulta nada. ctx va en mantenimiento (cross).
func (s *Service) loadInstallation(ctx context.Context, q *store.Queries, st *State) error {
	if s.Total <= 0 {
		return nil
	}
	now := s.now()
	// Lo prometido se lee antes que la base: quien lo retira ya lo anotó, así que no se escapa por medio. Si mientras tanto alguien
	// lo estaba confirmando, puede salir dos veces (en la base y prometido): se vuelve a sumar. Tras sumTries se queda de más.
	var pledged int64
	var row store.SumInstallationStorageRow
	for try := 1; ; try++ {
		n, commits := s.pledgedByOthers(st.Owner)
		r, err := q.SumInstallationStorage(ctx, store.SumInstallationStorageParams{OrgIds: st.Orgs, NowMs: now.UnixMilli(),
			ActiveSince: pgtype.Timestamptz{Time: now.Add(-activeFor), Valid: true}})
		if err != nil {
			return err
		}
		pledged, row = n, r
		if n == 0 || try == sumTries || s.quiet(commits) {
			break
		}
	}
	st.global = &installation{total: s.Total, files: row.Files, otherBytes: max(row.ProjectBytes-row.MineBytes, 0),
		otherHeadroom: row.OtherHeadroom + pledged, orgs: row.Orgs, activeOrgs: row.ActiveOrgs}
	return nil
}

// installationUsed es lo que ocupa todo el contenido, con lo que se acaba de medir de este dueño. 0 sin tope de instalación.
func (st State) installationUsed() int64 {
	if st.global == nil {
		return 0
	}
	n := st.global.files + st.global.otherBytes
	for _, p := range st.Projects {
		n += p.occupied()
	}
	return n
}

// reach es lo que los proyectos pueden llegar a ocupar según lo que st sabe de ellos: lo guardado o su tope, lo que sea más.
func (st State) reach() (n int64) {
	for _, p := range st.Projects {
		n += max(p.Bytes, p.saved)
	}
	return n
}

// room es lo que aún se le puede prometer a este dueño (lo que entra por jighub más lo que sus topes dejan crecer) sin que la
// instalación pase de su tope. Solo con tope de instalación.
func (st State) room() int64 {
	return max(st.global.total-st.installationUsed()-st.global.otherHeadroom, 0)
}

// Unlimited dice que aquí no manda ningún tope: ni el del dueño ni el de la instalación.
func (st State) Unlimited() bool { return st.Limit == nil && st.global == nil }

// InstallationFull dice si meter add bytes más pasaría del tope de la instalación. Sin ese tope, nunca.
func (st State) InstallationFull(add int64) bool { return st.global != nil && add > st.room() }

// installationBinds dice si lo que no deja meter need bytes (0: no se sabe cuántos) es la instalación y no el tope del dueño: a
// él le caben y a ella no, ni por jighub ni con lo que les deja crecer a sus proyectos en jig.
func (st State) installationBinds(need int64, now time.Time) bool {
	if st.global == nil {
		return false
	}
	if st.Limit != nil {
		left := *st.Limit - st.Used()
		if left <= 0 || need > left {
			return false
		}
		if need == 0 {
			need = left
		}
	} else if need == 0 {
		return true
	}
	return st.InstallationFull(need) || need > st.landShare(0, now)
}

// landShare es cuánto pueden crecer con un `land` los proyectos de este dueño, además de los reserve bytes que se están apartando.
// Los que están en marcha se parten la mitad de lo libre y los quietos un cuarto entre todos, así cientos de cuentas paradas no le
// quitan el sitio a quien trabaja. Nunca pasa de lo que queda de verdad.
func (st State) landShare(reserve int64, now time.Time) int64 {
	g := st.global
	free := max(g.total-st.installationUsed(), 0)
	share := free / 4 / max(g.orgs, 1)
	for _, p := range st.Projects {
		if !p.gone && p.changedAt.Valid && now.Sub(p.changedAt.Time) < activeFor {
			share = free / 2 / max(g.activeOrgs, 1)
			break
		}
	}
	return min(share, max(st.room()-reserve, 0))
}

// claim decide cuánto pueden crecer con un `land` los proyectos de este dueño (no más de free) y lo deja prometido, junto con
// extra (lo apartado), antes de ponerlo en jig. errNoRoom: reserve ya no cabe.
func (s *Service) claim(ctx context.Context, st *State, reserve, free, extra int64) (int64, error) {
	leave, err := s.enterInstallation(ctx)
	if err != nil {
		return 0, err
	}
	defer leave()
	if err := s.loadInstallation(ctx, store.New(s.pool), st); err != nil {
		return 0, err
	}
	if reserve > 0 && st.InstallationFull(reserve) {
		return 0, errNoRoom
	}
	free = min(free, st.landShare(reserve, s.now()))
	var noted int64 // el hueco de este dueño que ya está en la base: los demás ya lo restan
	for _, p := range st.Projects {
		noted += max(p.saved-p.Bytes, 0)
	}
	s.pledge(st.Owner, max(free+extra-noted, 0))
	return free, nil
}

func (s *Service) pledge(o Owner, bytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pledges[o] = bytes
}

func (s *Service) unpledge(o Owner) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pledges, o)
}

// promise deja prometidos para o al menos bytes.
func (s *Service) promise(o Owner, bytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pledges[o] = max(s.pledges[o], bytes)
}

// pledgedByOthers es lo prometido por los demás y cuántas confirmaciones iban terminadas al mirarlo (quiet).
func (s *Service) pledgedByOthers(o Owner) (n int64, commits uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for other, bytes := range s.pledges {
		if other != o {
			n += bytes
		}
	}
	return n, s.commits
}

// quiet dice que desde que iban commits no terminó ninguna confirmación ni hay una en marcha.
func (s *Service) quiet(commits uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.committing == 0 && s.commits == commits
}

// commitPledged confirma tx y retira lo prometido de o, que desde entonces está en la base. Mientras tanto quien sume la
// instalación no se fía de lo que lea (loadInstallation).
func (s *Service) commitPledged(ctx context.Context, tx pgx.Tx, o Owner) error {
	s.mu.Lock()
	s.committing++
	s.mu.Unlock()
	err := tx.Commit(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.committing--
	s.commits++
	if err == nil {
		delete(s.pledges, o) // si no, lo retira balance al terminar
	}
	return err
}

// stale dice si los topes anotados pueden ser todavía de antes de este proceso (o de otro Total) y negar lo que cabe.
func (s *Service) stale() bool { return s.Total > 0 && !s.lowered.Load() }

// catchUp repasa a todos los dueños, si nadie lo hizo ya, cuando hay un rechazo antes de la primera vuelta de Sweep: recién
// arrancado, los topes anotados de antes cuentan enteros. Solo reparte por el camino de siempre, y quien no se pudo repasar sigue
// contando entero. true: vale la pena volver a decidir. Se llama sin el turno de ningún dueño.
func (s *Service) catchUp(ctx context.Context) bool {
	select {
	case s.spreading <- struct{}{}:
		defer func() { <-s.spreading }()
	case <-ctx.Done():
		return false
	}
	if s.lowered.Load() {
		return true
	}
	ctx = cross(ctx)
	orgs, err := store.New(s.pool).ListOrgsWithStorage(ctx)
	if err != nil {
		slog.WarnContext(ctx, "espacio: no se pudo repasar los topes antes de rechazar", "error", err)
		return false
	}
	seen, all := map[Owner]bool{}, true
	for _, org := range orgs {
		o, err := s.OwnerOf(ctx, org)
		if err == nil && !seen[o] {
			seen[o] = true
			_, err = s.Balance(ctx, o, 0, nil)
		}
		if ctx.Err() != nil {
			return false
		}
		if err != nil {
			all = false
			slog.WarnContext(ctx, "espacio: un dueño quedó sin repasar", "org", org, "error", err)
		}
	}
	if all {
		s.lowered.Store(true)
	}
	return true
}

// noteQuotas deja contado lo que un reparto ya puso en jig y no llegó a anotar (falló jig, then o el commit): sin esto ese hueco
// se volvería a repartir. Solo sube lo anotado; el siguiente reparto lo deja exacto.
func (s *Service) noteQuotas(ctx context.Context, st State) {
	if s.Total <= 0 || st.WithoutRepos {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	q := store.New(s.pool)
	for _, p := range st.Projects {
		if p.saved <= 0 {
			continue
		}
		if err := q.NoteProjectQuota(ctx, store.NoteProjectQuotaParams{ProjectID: p.ID, Bytes: p.Bytes, QuotaBytes: p.saved}); err != nil {
			slog.ErrorContext(ctx, "espacio: un tope puesto en jig quedó sin anotar", "proyecto", p.JigdProject, "error", err)
		}
	}
}

// enterInstallation toma el turno único de la instalación cuando hay tope y devuelve cómo soltarlo. Se toma siempre después del
// turno del dueño y nunca se tiene mientras se pregunta a jig.
func (s *Service) enterInstallation(ctx context.Context) (func(), error) {
	if s.Total <= 0 {
		return func() {}, nil
	}
	select {
	case s.global <- struct{}{}:
		return func() { <-s.global }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
