package claves

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Topes de una tanda: lo que no quepa queda apuntado y sigue en la siguiente.
const (
	stepFiles    = 300
	stepVersions = 200
	stepTime     = 25 * time.Second
	// MaxOpen son los hallazgos sin marcar que se anotan por proyecto: los que entraron por un lado y los retenidos por otro.
	// Al llegar, la revisión se detiene donde está y sigue cuando se marcan.
	MaxOpen = 500
	// MaxList son los hallazgos que se listan, con las abiertas primero.
	MaxList = 2000
	// stepNotices son los avisos sueltos de una tanda; lo demás va en uno.
	stepNotices = 20
	// maxFails son los fallos de jig en el mismo sitio antes de saltarlo, y maxNamedUnchecked los saltados que se nombran.
	maxFails          = 3
	maxNamedUnchecked = 20
)

// errFull corta la tanda: ya hay MaxOpen hallazgos sin marcar y avanzar perdería el siguiente.
var errFull = errors.New("claves: no caben más hallazgos abiertos")

// Publisher reparte avisos (notify.Hub).
type Publisher interface {
	Publish(ctx context.Context, ev notify.Event) (bool, error)
}

// Service revisa lo que entra y la historia de los proyectos.
type Service struct {
	Q  store.Querier
	JD *jigd.Client
	// Key es la de las huellas (Key(maestra)).
	Key []byte
	// Hub nil: sin avisos.
	Hub Publisher
	Dir notify.Directory
}

// Settings son los ajustes del proyecto: sin fila se detecta y no se retiene.
func (s *Service) Settings(ctx context.Context, project uuid.UUID) (detect, hold bool, err error) {
	row, err := s.Q.GetSecretSettings(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, false, nil
	} else if err != nil {
		return false, false, err
	}
	return row.Detect, row.Hold, nil
}

// step es el avance y el gasto de una tanda.
type step struct {
	s     *Service
	p     store.Project
	st    store.SecretScanState
	start time.Time
	files int
	reads int // @N mirados
	open  int64
	full  bool
	found []store.LeakedSecret
}

func (r *step) left() bool {
	return r.reads < stepVersions && r.files < stepFiles && (r.reads == 0 || time.Since(r.start) < stepTime)
}

// Step revisa una tanda del tronco principal: primero lo que entró desde la última vez y después la historia, de lo nuevo a lo
// viejo. more dice que queda. Con un error, lo ya revisado queda anotado.
func (s *Service) Step(ctx context.Context, p store.Project) (more bool, err error) {
	detect, _, err := s.Settings(ctx, p.ID)
	if err != nil || !detect {
		return false, err
	}
	ctx = jigd.WithTrunk(ctx, "")
	head, err := s.JD.Log(ctx, p.JigdProject, 0, 0, 1)
	if err != nil {
		return false, err
	}
	r := &step{s: s, p: p, start: time.Now()}
	r.st, err = s.Q.GetSecretScanState(ctx, p.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || err == nil && r.st.JigProject != p.JigdProject:
		r.st = store.SecretScanState{ProjectID: p.ID, JigProject: p.JigdProject, ScannedTip: int64(head.Tip), HistoryNext: int64(head.Tip)}
	case err != nil:
		return false, err
	}
	count, err := s.Q.CountLeakedSecrets(ctx, p.ID)
	if err != nil {
		return false, err
	}
	r.open = count.OpenCount

	err = r.run(ctx, int64(head.Tip))
	// Aunque corten el trabajo, lo ya revisado queda anotado. Y lo encontrado se avisa aunque la tanda no acabe bien, porque no
	// se vuelve a encontrar como nuevo.
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if serr := r.save(end); err == nil {
		err = serr
	}
	s.announce(end, p, r.found)
	if err != nil {
		return false, err
	}
	// Llena no hay más que hacer ahora: el repaso del tronco la vuelve a pedir y sigue cuando se marquen.
	return !r.full && (r.st.ScannedTip < int64(head.Tip) || r.st.HistoryNext > 0), nil
}

func (r *step) run(ctx context.Context, tip int64) error {
	for r.st.ScannedTip < tip && r.left() {
		done, err := r.version(ctx, r.st.ScannedTip+1, &r.st.ScannedPath)
		if err != nil || !done {
			return err
		}
		r.st.ScannedTip, r.st.ScannedPath = r.st.ScannedTip+1, ""
	}
	for r.st.HistoryNext > 0 && r.left() {
		done, err := r.version(ctx, r.st.HistoryNext, &r.st.HistoryPath)
		if err != nil || !done {
			return err
		}
		r.st.HistoryNext, r.st.HistoryPath = r.st.HistoryNext-1, ""
	}
	return nil
}

func (r *step) save(ctx context.Context) error {
	st := r.st
	if st.Unchecked == nil {
		st.Unchecked = []string{} // nil se guardaría como NULL
	}
	return r.s.Q.UpsertSecretScanState(ctx, store.UpsertSecretScanStateParams{ProjectID: r.p.ID, JigProject: st.JigProject,
		ScannedTip: st.ScannedTip, ScannedPath: st.ScannedPath, HistoryNext: st.HistoryNext, HistoryPath: st.HistoryPath,
		SkippedBinary: st.SkippedBinary, SkippedLarge: st.SkippedLarge, SkippedDeps: st.SkippedDeps,
		FailAt: st.FailAt, FailCount: st.FailCount, Unchecked: st.Unchecked, UncheckedCount: st.UncheckedCount})
}

// giveUp cuenta un fallo de jig en el mismo sitio. Al tercero se da por permanente: se apunta como sin mirar y la revisión
// sigue. Lo pasajero o lo que afecta a todo (no contesta, ocupado, sin permiso) no cuenta.
func (r *step) giveUp(where string, err error) bool {
	var je *jigd.Error
	if !errors.As(err, &je) || errors.Is(err, jigd.ErrUnavailable) || je.Limited ||
		je.Code == "Busy" || je.Code == "Forbidden" || je.Code == "Unauthorized" {
		return false
	}
	if r.st.FailAt != where {
		r.st.FailAt, r.st.FailCount = where, 0
	}
	if r.st.FailCount++; r.st.FailCount < maxFails {
		return false
	}
	r.st.FailAt, r.st.FailCount = "", 0
	r.unchecked(where)
	return true
}

func (r *step) unchecked(where string) {
	r.st.UncheckedCount++
	if len(r.st.Unchecked) < maxNamedUnchecked {
		r.st.Unchecked = append(r.st.Unchecked, where)
	}
}

// version revisa los archivos que @tx añadió o cambió, por orden de ruta a partir de la que dice after, donde anota la última
// revisada. done es falso si se acabó el presupuesto de la tanda o no caben más hallazgos.
func (r *step) version(ctx context.Context, tx int64, after *string) (done bool, err error) {
	at := "@" + strconv.FormatInt(tx, 10)
	show, err := r.s.JD.Show(ctx, r.p.JigdProject, uint64(tx))
	if jigd.IsMissing(err) {
		return true, nil
	}
	var changes []jigd.Change
	if err == nil {
		changes, err = r.s.JD.AllChanges(ctx, r.p.JigdProject, show)
	}
	if err != nil {
		if r.giveUp(at, err) {
			return true, nil
		}
		return false, err
	}
	r.reads++
	changes = slices.Clone(changes)
	slices.SortFunc(changes, func(a, b jigd.Change) int { return strings.Compare(a.Path, b.Path) })
	human := ""
	if show.Human != nil {
		human = *show.Human
	}
	for _, ch := range changes {
		if ch.Op == "delete" || ch.Path <= *after {
			continue
		}
		if SkipPath(ch.Path) {
			r.st.SkippedDeps++
			*after = ch.Path
			continue
		}
		if ch.Size > MaxFile {
			r.st.SkippedLarge++
			*after = ch.Path
			continue
		}
		if r.files > 0 && !r.left() {
			return false, nil
		}
		r.files++
		data, skipped, err := r.s.read(ctx, r.p.JigdProject, uint64(tx), ch.Path)
		switch {
		case err != nil:
		case skipped == skippedLarge:
			r.st.SkippedLarge++
		case skipped == skippedBinary || Binary(data):
			r.st.SkippedBinary++
		default:
			err = r.file(ctx, tx, ch, data, show.Agent, human)
		}
		if errors.Is(err, errFull) {
			r.full = true
			return false, nil
		} else if err != nil && !r.giveUp(at+" "+ch.Path, err) {
			return false, err
		}
		*after = ch.Path
	}
	// jig no dio la lista entera: lo que falta no se miró. Se apunta al terminar el @N, una sola vez.
	if len(changes) < show.Files {
		r.unchecked(at + " (lista de archivos recortada)")
	}
	return true, nil
}

// file anota lo que @tx metió en un archivo: lo que ya estaba en la versión anterior lo anota la revisión de la historia al llegar
// al @N que lo metió.
func (r *step) file(ctx context.Context, tx int64, ch jigd.Change, data []byte, agent, human string) error {
	matches, full := scan(ch.Path, data)
	if len(matches) == 0 {
		if full {
			r.unchecked("@" + strconv.FormatInt(tx, 10) + " " + ch.Path)
		}
		return nil
	}
	before := map[string]bool{}
	if ch.Op != "add" && tx > 1 {
		old, _, err := r.s.read(ctx, r.p.JigdProject, uint64(tx-1), ch.Path)
		if err != nil {
			return err
		}
		for _, m := range Scan(ch.Path, old) {
			before[m.value] = true
		}
	}
	for _, m := range matches {
		if before[m.value] {
			continue
		}
		if err := r.record(ctx, m, ch.Path, tx, agent, human); err != nil {
			return err
		}
	}
	if full {
		r.unchecked("@" + strconv.FormatInt(tx, 10) + " " + ch.Path)
	}
	return nil
}

func (r *step) record(ctx context.Context, m Match, path string, tx int64, agent, human string) error {
	fp := m.Fingerprint(r.s.Key, r.p.ID)
	old, err := r.s.Q.GetLeakedSecretByFingerprint(ctx, store.GetLeakedSecretByFingerprintParams{ProjectID: r.p.ID, Fingerprint: fp})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if r.open >= MaxOpen {
			return errFull
		}
		row, err := r.s.Q.InsertLeakedSecret(ctx, store.InsertLeakedSecretParams{ProjectID: r.p.ID, Fingerprint: fp, Rule: m.Rule,
			Path: path, Line: int32(m.Line), Tx: tx, Agent: agent, Human: human, Hint: m.Hint()})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		r.open++
		r.found = append(r.found, row)
	case err != nil:
		return err
	case old.Tx == 0 || old.Tx > tx:
		if _, err := r.s.Q.MoveLeakedSecretEarlier(ctx, store.MoveLeakedSecretEarlierParams{Rule: m.Rule, Path: path, Line: int32(m.Line),
			Tx: tx, Agent: agent, Human: human, Hint: m.Hint(), ProjectID: r.p.ID, Fingerprint: fp}); err != nil {
			return err
		}
		// Uno retenido que entró por otro lado (con jig): se avisa otra vez, ahora con su @N.
		if old.Tx == 0 && old.State == StateOpen {
			old.Path, old.Line, old.Tx, old.Agent, old.Human, old.Rule = path, int32(m.Line), tx, agent, human, m.Rule
			r.found = append(r.found, old)
		}
	}
	return nil
}

type skip int

const (
	skippedNone skip = iota
	skippedBinary
	skippedLarge
)

// read lee un archivo de @tx para mirarlo. Sin datos ni error: no está o no se mira (skip dice por qué).
func (s *Service) read(ctx context.Context, project string, tx uint64, path string) ([]byte, skip, error) {
	data, _, err := s.JD.ReadFile(ctx, project, tx, path, MaxFile)
	var big *jigd.ContentTooLarge
	switch {
	case errors.As(err, &big):
		return nil, skippedLarge, nil
	case jigd.IsUnsupportedFile(err):
		return nil, skippedBinary, nil
	case jigd.IsNotFound(err):
		return nil, skippedNone, nil
	case err != nil:
		return nil, skippedNone, err
	}
	return data, skippedNone, nil
}

// link es la dirección de la página de claves del proyecto.
// link da el nombre del proyecto («organización/proyecto») y la ruta de sus claves.
func (s *Service) link(ctx context.Context, p store.Project) (name, href string, err error) {
	org, err := s.Q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return "", "", err
	}
	name = org.Slug + "/" + p.Slug
	return name, "/" + name + "/claves", nil
}

// writers son quienes responden por lo que se escribió y además pueden ver los hallazgos.
func (s *Service) writers(ctx context.Context, p store.Project, f store.LeakedSecret) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	if f.Tx > 0 {
		c, err := autoria.DeCambio(ctx, s.Q, p.ID, uint64(f.Tx))
		if err != nil {
			return nil, err
		}
		if c.Autor != nil {
			u, err := s.Q.GetUser(ctx, *c.Autor)
			if err != nil {
				return nil, err
			}
			switch {
			case u.Kind != "agent":
				ids = []uuid.UUID{u.ID}
			case u.ResponsibleUserID != nil:
				ids = []uuid.UUID{*u.ResponsibleUserID}
			}
		}
	}
	if len(ids) == 0 {
		// En un cambio traído de git el nombre lo escribió cualquiera: avisa solo a quien mantiene el proyecto.
		if f.Tx > 0 {
			imported, err := s.Q.IsImportedChange(ctx, store.IsImportedChangeParams{ProjectID: p.ID, Tx: f.Tx})
			if err != nil || imported {
				return nil, err
			}
		}
		var err error
		if ids, err = s.Dir.Responsible(ctx, p, f.Agent, f.Human); err != nil {
			return nil, err
		}
	}
	return s.canSee(ctx, p, ids)
}

// canSee deja de ids a quienes pueden ver los hallazgos del proyecto (project.land).
func (s *Service) canSee(ctx context.Context, p store.Project, ids []uuid.UUID) ([]uuid.UUID, error) {
	az := authz.New(s.Q)
	out := ids[:0:0]
	for _, id := range ids {
		u, err := s.Q.GetUser(ctx, id)
		if err != nil {
			return nil, err
		}
		if az.Can(authz.WithSession(ctx, nil), authz.ActorOf(u), authz.ProjectLand, authz.ProjectRes(p)) {
			out = append(out, id)
		}
	}
	return out, nil
}

// announce avisa de lo encontrado a quien lo escribió y a quien mantiene el proyecto. El texto lleva el tipo y el sitio, nunca
// nada del valor. Un fallo se anota y no corta la revisión.
func (s *Service) announce(ctx context.Context, p store.Project, found []store.LeakedSecret) {
	if s.Hub == nil || len(found) == 0 {
		return
	}
	name, href, err := s.link(ctx, p)
	if err != nil {
		logFail(ctx, p, "enlace", err)
		return
	}
	approvers, err := s.Dir.Approvers(ctx, p)
	if err != nil {
		logFail(ctx, p, "mantenedores", err)
		return
	}
	keepers, err := s.canSee(ctx, p, approvers) // aprobar no basta: el aviso dice dónde hay una clave
	if err != nil {
		logFail(ctx, p, "mantenedores", err)
		return
	}
	for i, f := range found {
		if i == stepNotices {
			rest := len(found) - stepNotices
			s.publish(ctx, p, notify.Event{Project: p, Kind: notify.KindLeak, Targets: keepers, Mail: notify.CatReview,
				Subject: "claves:" + f.ID.String(), Key: "claves-resumen:" + f.ID.String(), Href: href,
				Title: fmt.Sprintf("Hay %d claves filtradas más en %s", rest, name),
				Body:  "Míralas en Seguridad, Claves: cambia cada una donde se use y márcala."})
			return
		}
		targets := slices.Clone(keepers)
		key := "clave:" + f.ID.String()
		title := fmt.Sprintf("Clave filtrada en %s, línea %d (@%d): %s", f.Path, f.Line, f.Tx, Label(f.Rule))
		body := Advice(f.Rule) + " Borrarla del código no basta: queda en la historia. Cuando la cambies, márcala en Claves."
		if f.Tx == 0 {
			key += ":retenida"
			title = fmt.Sprintf("Se retuvo un cambio con una clave en %s, línea %d: %s", f.Path, f.Line, Label(f.Rule))
			body = "No entró. Si es una falsa alarma, márcala en Claves y que vuelvan a intentarlo."
		} else {
			writers, err := s.writers(ctx, p, f)
			if err != nil {
				logFail(ctx, p, "autor", err)
			}
			for _, w := range writers {
				if !slices.Contains(targets, w) {
					targets = append(targets, w)
				}
			}
		}
		s.publish(ctx, p, notify.Event{Project: p, Kind: notify.KindLeak, Tx: uint64(f.Tx), Targets: targets, Mail: notify.CatReview,
			Subject: "clave:" + f.ID.String(), Key: key, Title: title, Body: body, Href: href + "#c-" + f.ID.String()})
	}
}

func (s *Service) publish(ctx context.Context, p store.Project, ev notify.Event) {
	if _, err := s.Hub.Publish(ctx, ev); err != nil {
		logFail(ctx, p, "aviso", err)
	}
}
