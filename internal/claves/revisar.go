package claves

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Topes de una tanda: lo que no quepa queda apuntado y sigue en la siguiente.
const (
	stepFiles    = 300
	stepVersions = 200
	stepTime     = 25 * time.Second
	// reviewTime es lo que se mira dentro de la petición que abre un proyecto; lo que no quepa sigue en segundo plano.
	reviewTime = 10 * time.Second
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
var errFull = errors.New("claves: no caben más hallazgos abiertos") // idioma: no (no se enseña)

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
	// Own recibe los secretos del propio jighub que se encuentren, para avisar a quien responde por ellos; nil: no se anotan.
	Own func(ctx context.Context, raw string, project uuid.UUID, path string) error
	// Later pide en segundo plano la revisión entera de un proyecto (Review). nil: avanza solo al volver a pedirla.
	Later func(ctx context.Context, project uuid.UUID) error
}

// Settings son los ajustes del proyecto: sin fila, todo apagado.
func (s *Service) Settings(ctx context.Context, project uuid.UUID) (detect, hold bool, err error) {
	row, err := s.Q.GetSecretSettings(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	} else if err != nil {
		return false, false, err
	}
	return row.Detect, row.Hold, nil
}

// step es el avance y el gasto de una tanda.
type step struct {
	s      *Service
	p      store.Project
	st     store.SecretScanState
	start  time.Time
	files  int
	reads  int // @N mirados
	open   int64
	full   bool
	found  []store.LeakedSecret
	trunk  string // el tronco que se está mirando ("" es `principal`)
	budget time.Duration
}

func (r *step) left() bool {
	return r.reads < stepVersions && r.files < stepFiles && (r.reads == 0 || time.Since(r.start) < r.budget)
}

// Step revisa una tanda del tronco principal: primero lo que entró desde la última vez y después la historia, de lo nuevo a lo
// viejo. more dice que queda. Con un error, lo ya revisado queda anotado.
func (s *Service) Step(ctx context.Context, p store.Project) (more bool, err error) {
	detect, _, err := s.Settings(ctx, p.ID)
	if err != nil || !detect {
		return false, err
	}
	res, err := s.pass(ctx, p, false, stepTime)
	return res.more, err
}

// StepAll es Step para toda la historia y todos los troncos, aunque la búsqueda esté apagada: es lo que se mira antes de que
// más gente vea el proyecto (Review).
func (s *Service) StepAll(ctx context.Context, p store.Project) (more bool, err error) {
	res, err := s.pass(ctx, p, true, stepTime)
	return res.more, err
}

// passResult es cómo quedó la revisión tras una tanda.
type passResult struct {
	more, full  bool
	done, total int64 // cambios mirados y por mirar en total
	unchecked   []string
}

// trunkScan es hasta dónde se miró un tronco: el último cambio entero y, del siguiente, la última ruta.
type trunkScan struct {
	Tx   int64  `json:"tx"`
	Path string `json:"path,omitempty"`
}

// scanOf es por dónde va un tronco. El @1 de un tronco es su nacimiento: lo que trae está en el tronco del que salió.
func scanOf(scans map[string]trunkScan, t jigd.TrunkInfo) trunkScan {
	sc, ok := scans[t.Name]
	if !ok && t.Origin != nil {
		sc.Tx = 1
	}
	return sc
}

// pass es una tanda. Con all recorre además los demás troncos, también los cerrados, cuando `principal` ya está entero.
func (s *Service) pass(ctx context.Context, p store.Project, all bool, budget time.Duration) (res passResult, err error) {
	ctx = jigd.WithTrunk(ctx, "")
	head, err := s.JD.Log(ctx, p.JigdProject, 0, 0, 1)
	if err != nil {
		return res, err
	}
	var trunks []jigd.TrunkInfo
	if all {
		list, err := s.JD.Trunks(ctx, p.JigdProject)
		if err != nil {
			return res, err
		}
		trunks = slices.DeleteFunc(list.Trunks, func(t jigd.TrunkInfo) bool { return t.Name == jigd.Principal })
	}
	r := &step{s: s, p: p, start: time.Now(), budget: budget}
	r.st, err = s.Q.GetSecretScanState(ctx, p.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || err == nil && r.st.JigProject != p.JigdProject:
		r.st = store.SecretScanState{ProjectID: p.ID, JigProject: p.JigdProject, ScannedTip: int64(head.Tip), HistoryNext: int64(head.Tip)}
	case err != nil:
		return res, err
	}
	count, err := s.Q.CountLeakedSecrets(ctx, p.ID)
	if err != nil {
		return res, err
	}
	r.open = count.OpenCount
	scans := map[string]trunkScan{}
	if len(r.st.TrunkScans) > 0 && json.Unmarshal(r.st.TrunkScans, &scans) != nil {
		scans = map[string]trunkScan{} // ilegible: se miran otra vez
	}

	tip := int64(head.Tip)
	err = r.run(ctx, tip)
	if err == nil && r.st.ScannedTip >= tip && r.st.HistoryNext == 0 {
		err = r.branches(ctx, trunks, scans)
	}
	// Aunque corten el trabajo, lo ya revisado queda anotado. Y lo encontrado se avisa aunque la tanda no acabe bien, porque no
	// se vuelve a encontrar como nuevo.
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	serr := r.save(end)
	if serr == nil && all {
		var b []byte
		if b, serr = json.Marshal(scans); serr == nil {
			serr = s.Q.SetSecretTrunkScans(end, store.SetSecretTrunkScansParams{ProjectID: p.ID, TrunkScans: b})
		}
	}
	if err == nil {
		err = serr
	}
	s.announce(end, p, r.found)
	if err != nil {
		return res, err
	}
	res.total = tip
	left := max(tip-r.st.ScannedTip, 0) + r.st.HistoryNext
	for _, t := range trunks {
		own := int64(t.Tip)
		if t.Origin != nil {
			own--
		}
		res.total += max(own, 0)
		left += max(int64(t.Tip)-scanOf(scans, t).Tx, 0)
	}
	res.done = max(res.total-left, 0)
	res.full, res.unchecked = r.full, r.st.Unchecked
	// Llena no hay más que hacer ahora: el repaso del tronco la vuelve a pedir y sigue cuando se marquen.
	res.more = !r.full && left > 0
	return res, nil
}

// branches sigue con los troncos que no son `principal`, cada uno por donde iba.
func (r *step) branches(ctx context.Context, trunks []jigd.TrunkInfo, scans map[string]trunkScan) error {
	defer func() { r.trunk = "" }()
	for _, t := range trunks {
		sc := scanOf(scans, t)
		r.trunk = t.Name
		in := jigd.WithTrunk(ctx, t.Name)
		for sc.Tx < int64(t.Tip) && !r.full && r.left() {
			done, err := r.version(in, sc.Tx+1, &sc.Path)
			if err != nil || !done {
				scans[t.Name] = sc
				return err
			}
			sc.Tx, sc.Path = sc.Tx+1, ""
		}
		scans[t.Name] = sc
	}
	return nil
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
	at := jigd.Ref(r.trunk, uint64(tx))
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
	var pre ahead
	for i, ch := range changes {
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
		if len(changes) > aheadFrom && ch.Path > pre.until {
			if err := pre.fill(ctx, r.s.JD, r.p.JigdProject, uint64(tx), changes[i:], stepFiles-r.files+1); err != nil {
				return false, err
			}
		}
		data, read := pre.data[ch.Path]
		skipped, err := skippedNone, error(nil)
		if !read {
			data, skipped, err = r.s.read(ctx, r.p.JigdProject, uint64(tx), ch.Path)
		}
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
		r.unchecked(at + " (lista de archivos recortada)") // idioma: no (se guarda)
	}
	return true, nil
}

// file anota lo que @tx metió en un archivo: lo que ya estaba en la versión anterior lo anota la revisión de la historia al llegar
// al @N que lo metió.
func (r *step) file(ctx context.Context, tx int64, ch jigd.Change, data []byte, agent, human string) error {
	matches, full := scan(ch.Path, data)
	if len(matches) == 0 {
		if full {
			r.unchecked(jigd.Ref(r.trunk, uint64(tx)) + " " + ch.Path)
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
		r.unchecked(jigd.Ref(r.trunk, uint64(tx)) + " " + ch.Path)
	}
	return nil
}

func (r *step) record(ctx context.Context, m Match, path string, tx int64, agent, human string) error {
	// Un secreto del propio jighub: además se avisa a quien responde por él (internal/tokens/hallados.go).
	if m.Rule == "jighub" && r.s.Own != nil {
		if err := r.s.Own(ctx, m.value, r.p.ID, path); err != nil {
			slog.WarnContext(ctx, "claves: no se pudo anotar un secreto de jighub", "project", r.p.ID, "error", err)
		}
	}
	fp := m.Fingerprint(r.s.Key, r.p.ID)
	old, err := r.s.Q.GetLeakedSecretByFingerprint(ctx, store.GetLeakedSecretByFingerprintParams{ProjectID: r.p.ID, Fingerprint: fp})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if r.open >= MaxOpen {
			return errFull
		}
		row, err := r.s.Q.InsertLeakedSecret(ctx, store.InsertLeakedSecretParams{ProjectID: r.p.ID, Fingerprint: fp, Rule: m.Rule,
			Path: path, Line: int32(m.Line), Tx: tx, Agent: agent, Human: human, Hint: m.Hint(), Trunk: r.trunk})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		r.open++
		r.found = append(r.found, row)
	case err != nil:
		return err
	case old.Tx == 0 || old.Trunk == r.trunk && old.Tx > tx || r.trunk == "" && old.Trunk != "":
		if _, err := r.s.Q.MoveLeakedSecretEarlier(ctx, store.MoveLeakedSecretEarlierParams{Rule: m.Rule, Path: path, Line: int32(m.Line),
			Tx: tx, Agent: agent, Human: human, Hint: m.Hint(), Trunk: r.trunk, ProjectID: r.p.ID, Fingerprint: fp}); err != nil {
			return err
		}
		// Uno retenido que entró por otro lado (con jig): se avisa otra vez, ahora con su @N.
		if old.Tx == 0 && old.State == StateOpen {
			old.Path, old.Line, old.Tx, old.Agent, old.Human, old.Rule, old.Trunk = path, int32(m.Line), tx, agent, human, m.Rule, r.trunk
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
	// Al ritmo común de los trabajos masivos.
	var data []byte
	err := jigd.Paced(ctx, func() (err error) {
		data, _, err = s.JD.ReadFile(ctx, project, tx, path, MaxFile)
		return err
	})
	var big *jigd.ContentTooLarge
	var link *jigd.NotAFile
	switch {
	case errors.As(err, &link) && link.Info.Kind == "symlink": // de un enlace se mira su destino como texto, sin seguirlo
		return []byte(link.Info.Target), skippedNone, nil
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
	// La autoría y lo traído de git se apuntan por el @N de `principal`: el de otro tronco no dice nada de ellos.
	if f.Tx > 0 && f.Trunk == "" {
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
		if f.Tx > 0 && f.Trunk == "" {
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
	// El aviso se guarda una vez y vale para todos: va en el idioma que compartan.
	shared := s.langOf(ctx, keepers)
	for i, f := range found {
		if i == stepNotices {
			rest := len(found) - stepNotices
			s.publish(ctx, p, notify.Event{Project: p, Kind: notify.KindLeak, Targets: keepers, Mail: notify.CatReview,
				Subject: "claves:" + f.ID.String(), Key: "claves-resumen:" + f.ID.String(), Href: href,
				Title: textos.RevisionTroncoClavesMas.T(shared, rest, name),
				Body:  textos.RevisionTroncoClavesMasNota.T(shared)})
			return
		}
		targets := slices.Clone(keepers)
		key := "clave:" + f.ID.String()
		var writers []uuid.UUID
		if f.Tx != 0 {
			var err error
			writers, err = s.writers(ctx, p, f)
			if err != nil {
				logFail(ctx, p, "autor", err)
			}
			for _, w := range writers {
				if !slices.Contains(targets, w) {
					targets = append(targets, w)
				}
			}
		}
		lang := shared
		if len(writers) > 0 {
			lang = s.langOf(ctx, targets)
		}
		title := textos.RevisionTroncoClaveFiltrada.T(lang, f.Path, int(f.Line), jigd.Ref(f.Trunk, uint64(f.Tx))) + ": " + Label(f.Rule)
		body := Advice(f.Rule) + " " + textos.RevisionTroncoClaveNoBasta.T(lang)
		if f.Tx == 0 {
			key += ":retenida"
			title = textos.RevisionTroncoClaveRetenida.T(lang, f.Path, int(f.Line)) + ": " + Label(f.Rule)
			body = textos.RevisionTroncoClaveNoEntro.T(lang)
		}
		tx := uint64(f.Tx)
		if f.Trunk != "" {
			tx = 0 // el @N de un aviso es de `principal`
		}
		s.publish(ctx, p, notify.Event{Project: p, Kind: notify.KindLeak, Tx: tx, Targets: targets, Mail: notify.CatReview,
			Subject: "clave:" + f.ID.String(), Key: key, Title: title, Body: body, Href: href + "#c-" + f.ID.String()})
	}
}

// langOf es ctx en el idioma que comparten users; si no comparten ninguno, en el de la instalación.
func (s *Service) langOf(ctx context.Context, users []uuid.UUID) context.Context {
	lang := ""
	for i, id := range users {
		u, err := s.Q.GetUser(ctx, id)
		if err != nil || i > 0 && u.Language != lang {
			return idioma.Con(ctx, "")
		}
		lang = u.Language
	}
	return idioma.Con(ctx, lang)
}

func (s *Service) publish(ctx context.Context, p store.Project, ev notify.Event) {
	if _, err := s.Hub.Publish(ctx, ev); err != nil {
		logFail(ctx, p, "aviso", err)
	}
}
