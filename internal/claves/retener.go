package claves

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/reglaclaves"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Retener: lo que jighub hace entrar pasa por aquí antes de pedírselo a jig (jigd.Guard). Lo que entra directo en jig no pasa
// (docs/PETICIONES-A-JIG.md, CL1).

// Estados de un hallazgo.
const (
	StateOpen    = "open"
	StateFalse   = "false_positive"
	StateRotated = "rotated"
)

const (
	// maxHits son las coincidencias de un cambio antes de quitar lo que ya estaba o está marcado; con más, no entra.
	maxHits = 5000
	// maxMoved son los archivos borrados a la vez donde se busca de dónde viene una clave que solo se movió.
	maxMoved = 200
	// maxGraftFiles son los archivos de un injerto que se revisan; con más no entra.
	maxGraftFiles = 2000
	// maxNamed son los hallazgos que nombra la negativa.
	maxNamed = 3
)

var (
	// ErrState es un estado que no existe.
	ErrState = errors.New("ese estado no existe")
	// ErrNotFound es un hallazgo que no es de este proyecto o no existe.
	ErrNotFound = errors.New("no existe ese hallazgo")
	// ErrOwn: quien la escribió no la cierra si hay otra persona que mantiene el proyecto, o se saltaría la retención.
	ErrOwn = errors.New("la escribiste tú: la marca otra persona que mantenga el proyecto")
)

// SetSettings guarda los ajustes. Retener sin detectar no existe.
func (s *Service) SetSettings(ctx context.Context, project uuid.UUID, detect, hold bool) error {
	return s.Q.UpsertSecretSettings(ctx, store.UpsertSecretSettingsParams{ProjectID: project, Detect: detect || hold, Hold: hold})
}

// Mark cambia el estado de un hallazgo del proyecto. Que by mantiene el proyecto lo comprueba quien llama; aquí, además, que no
// cierre lo suyo habiendo otra persona.
func (s *Service) Mark(ctx context.Context, p store.Project, id uuid.UUID, state string, by uuid.UUID) (store.LeakedSecret, error) {
	if state != StateOpen && state != StateFalse && state != StateRotated {
		return store.LeakedSecret{}, ErrState
	}
	f, err := s.Q.GetLeakedSecret(ctx, store.GetLeakedSecretParams{ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return f, ErrNotFound
	} else if err != nil {
		return f, err
	}
	if state != StateOpen {
		if err := s.Closer(p, by).Check(ctx, f); err != nil {
			return f, err
		}
	}
	row, err := s.Q.SetLeakedSecretState(ctx, store.SetLeakedSecretStateParams{State: state, StateBy: &by, ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrNotFound
	}
	return row, err
}

// Closer es la regla de qué hallazgos puede cerrar una persona que mantiene el proyecto: la aplica Mark y la pregunta la
// página, para no pintar botones que darían 403. Recuerda lo ya preguntado: sirve para una petición.
type Closer struct {
	s      *Service
	p      store.Project
	by     uuid.UUID
	keeper *bool
	wrote  map[writer]bool
}

// writer es lo que decide de quién es un hallazgo.
type writer struct {
	tx                  int64
	agent, human, trunk string
}

// Closer arma la regla para by en el proyecto.
func (s *Service) Closer(p store.Project, by uuid.UUID) *Closer {
	return &Closer{s: s, p: p, by: by, wrote: map[writer]bool{}}
}

// Check da ErrOwn si el hallazgo es de quien pregunta y hay otra persona que mantiene el proyecto.
func (c *Closer) Check(ctx context.Context, f store.LeakedSecret) error {
	k := writer{f.Tx, f.Agent, f.Human, f.Trunk}
	own, known := c.wrote[k]
	if !known {
		var err error
		if own, err = c.s.wrote(ctx, c.p, f, c.by); err != nil {
			return err
		}
		c.wrote[k] = own
	}
	if !own {
		return nil
	}
	if c.keeper == nil {
		other, err := c.s.otherKeeper(ctx, c.p, c.by)
		if err != nil {
			return err
		}
		c.keeper = &other
	}
	if *c.keeper {
		return ErrOwn
	}
	return nil
}

// wrote dice si el hallazgo es de by: lo escribió o responde por el agente que lo escribió. No pasa por Dir.Responsible, que
// ante un agente sin responsable devuelve a quienes aprueban.
func (s *Service) wrote(ctx context.Context, p store.Project, f store.LeakedSecret, by uuid.UUID) (bool, error) {
	var ids []uuid.UUID
	// El hallazgo guarda los nombres de jig de entonces: se pasan a su cuenta, también por un nombre de antes (queda reservado),
	// o bastaría cambiar de nombre para cerrar lo propio.
	for _, name := range []string{f.Agent, f.Human} {
		name, _, _ = strings.Cut(name, "/")
		if name == "" {
			continue
		}
		w, err := antes.User(ctx, s.Q, name)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return false, err
		}
		ids = append(ids, w.ID)
	}
	if f.Tx > 0 && f.Trunk == "" {
		c, err := autoria.DeCambio(ctx, s.Q, p.ID, uint64(f.Tx))
		if err != nil {
			return false, err
		}
		if c.Autor != nil {
			ids = append(ids, *c.Autor)
		}
	}
	named, err := autoria.CuentaDeNombre(ctx, s.Q, p.OrgID, f.Agent, f.Human)
	if err != nil {
		return false, err
	}
	if named != nil {
		ids = append(ids, *named)
	}
	for _, id := range ids {
		if id == by {
			return true, nil
		}
		w, err := s.Q.GetUser(ctx, id)
		if err != nil {
			return false, err
		}
		if w.ResponsibleUserID != nil && *w.ResponsibleUserID == by {
			return true, nil
		}
	}
	return false, nil
}

// otherKeeper dice si además de by hay otra persona que mantiene el proyecto.
func (s *Service) otherKeeper(ctx context.Context, p store.Project, by uuid.UUID) (bool, error) {
	members, err := s.Q.ListOrgMemberIDs(ctx, p.OrgID)
	if err != nil {
		return false, err
	}
	ids, err := s.Q.ListProjectRoleUserIDs(ctx, p.ID) // quien mantiene puede no ser miembro de la organización
	if err != nil {
		return false, err
	}
	for _, m := range members {
		ids = append(ids, m.UserID)
	}
	az := authz.New(s.Q)
	for _, id := range ids {
		if id == by {
			continue
		}
		u, err := s.Q.GetUser(ctx, id)
		if err != nil {
			return false, err
		}
		if u.Kind != "agent" && !u.DisabledAt.Valid &&
			az.Can(authz.WithSession(ctx, nil), authz.ActorOf(u), authz.ProjectSettings, authz.ProjectRes(p)) {
			return true, nil
		}
	}
	return false, nil
}

type hit struct {
	path string
	m    Match
}

// holding son los proyectos de jighub que retienen sobre ese proyecto de jig. Se pregunta con la base abierta a todas las
// organizaciones: sin la suya en el contexto las políticas no enseñarían nada y el cambio pasaría sin mirarse.
func (s *Service) holding(ctx context.Context, project string) ([]store.Project, error) {
	holding, err := s.Q.ListHoldingProjects(rls.Maintenance(ctx, "claves: quién retiene lo que va a entrar en jig"), project)
	if err != nil || len(holding) == 0 || !reglaclaves.For(ctx, s.JD, project).Holds() { // con `[scan]` en jig.toml no se retiene
		return nil, err
	}
	return holding, nil
}

// CheckLand implementa jigd.Guard: mira el contenido que se va a enviar.
func (s *Service) CheckLand(ctx context.Context, in jigd.LandInput) error {
	holding, err := s.holding(ctx, in.Project)
	if err != nil || len(holding) == 0 {
		return err
	}
	var hits []hit
	var deleted []string
	for _, f := range in.Files {
		if f.Delete {
			deleted = append(deleted, f.Path)
			continue
		}
		if SkipPath(f.Path) {
			continue
		}
		data := f.Content
		if f.Source != nil {
			if f.Source.Size > MaxFile {
				continue
			}
			if data, err = os.ReadFile(f.Source.File); err != nil {
				return errors.New("no se pudo leer lo subido para revisarlo")
			}
		}
		matches, full := scan(f.Path, data)
		for _, m := range matches {
			hits = append(hits, hit{f.Path, m})
		}
		if full || len(hits) > maxHits {
			return tooMany("land")
		}
	}
	if len(hits) == 0 {
		return nil
	}
	// Lo que ya estaba en la base no lo mete este cambio, y lo de un archivo borrado a la vez solo se movió.
	had := map[string]bool{}
	if in.Base > 0 {
		paths := deleted[:min(len(deleted), maxMoved)]
		for _, h := range hits {
			paths = append(paths, h.path)
		}
		slices.Sort(paths)
		for _, p := range slices.Compact(paths) {
			if err := s.values(jigd.WithTrunk(ctx, in.Trunk), in.Project, in.Base, p, had); err != nil {
				return err
			}
		}
	}
	hits = slices.DeleteFunc(hits, func(h hit) bool { return had[h.m.value] })
	// Con autoría delegada, quien lo escribió es el autor, no quien lo hace entrar.
	return s.stop(ctx, "land", holding, hits, cmp.Or(in.Author, in.Agent), cmp.Or(in.Author, in.Human))
}

// CheckGraft implementa jigd.Guard: un injerto no manda archivos, así que se leen del tronco de origen. Con squash entra la
// diferencia neta; sin él, cada @N.
func (s *Service) CheckGraft(ctx context.Context, in jigd.GraftInput) error {
	holding, err := s.holding(ctx, in.Project)
	if err != nil || len(holding) == 0 {
		return err
	}
	trunk, from, to, ok := parseSource(in.Source)
	if !ok {
		return refusal("graft", "No entró: no se pudo revisar el cambio en busca de claves.")
	}
	sctx := jigd.WithTrunk(ctx, trunk)
	var hits []hit
	files := 0
	// look revisa en @at un archivo y deja fuera lo que ya tenía en @before (0: el árbol vacío).
	look := func(at, before uint64, path, old string) error {
		if SkipPath(path) {
			return nil
		}
		if files++; files > maxGraftFiles {
			return refusal("graft", "No entró: el cambio tiene demasiados archivos para revisarlo en busca de claves. Divídelo, o quien mantiene el proyecto puede apagar la retención mientras entra.")
		}
		data, _, err := s.read(sctx, in.Project, at, path)
		if err != nil {
			return err
		}
		matches, full := scan(path, data)
		if full {
			return tooMany("graft")
		}
		if len(matches) == 0 {
			return nil
		}
		had := map[string]bool{}
		if before > 0 && old != "" {
			if err := s.values(sctx, in.Project, before, old, had); err != nil {
				return err
			}
		}
		for _, m := range matches {
			if !had[m.value] {
				hits = append(hits, hit{path, m})
			}
		}
		if len(hits) > maxHits {
			return tooMany("graft")
		}
		return nil
	}
	if in.Squash {
		diff, err := s.JD.DiffRange(sctx, in.Project, from-1, to, "", true)
		if err != nil {
			return err
		}
		if diff.Next != nil || diff.Matching > len(diff.Files) {
			return cut("graft")
		}
		for _, f := range diff.Files {
			if f.Op == "delete" {
				continue
			}
			old := f.Path
			if f.Op == "rename" {
				old = f.OldPath
			}
			if err := look(to, from-1, f.Path, old); err != nil {
				return err
			}
		}
	} else {
		for tx := from; tx <= to; tx++ {
			show, err := s.JD.Show(sctx, in.Project, tx)
			if err != nil {
				return err
			}
			changes, err := s.JD.AllChanges(sctx, in.Project, show)
			if err != nil {
				return err
			}
			if len(changes) < show.Files {
				return cut("graft")
			}
			for _, ch := range changes {
				if ch.Op == "delete" {
					continue
				}
				if err := look(tx, tx-1, ch.Path, ch.Path); err != nil {
					return err
				}
			}
		}
	}
	return s.stop(ctx, "graft", holding, hits, cmp.Or(in.Author, in.Agent), in.Author)
}

func tooMany(op string) error {
	return refusal(op, "No entró: este proyecto retiene los cambios con claves y este trae demasiadas coincidencias para revisarlas todas. "+
		"Divídelo, o quien mantiene el proyecto puede apagar la retención mientras entra.")
}

func cut(op string) error {
	return refusal(op, "No entró: la lista de archivos del cambio llegó recortada y no se pudo revisar entera en busca de claves. "+
		"Divídelo, o quien mantiene el proyecto puede apagar la retención mientras entra.")
}

// parseSource lee el origen de un injerto: «tronco@N» o «tronco@A..tronco@B».
func parseSource(src string) (trunk string, from, to uint64, ok bool) {
	one := func(v string) (string, uint64, bool) {
		name, n, found := strings.Cut(v, "@")
		tx, err := strconv.ParseUint(n, 10, 64)
		return name, tx, found && err == nil && tx > 0
	}
	a, b, ranged := strings.Cut(src, "..")
	trunk, from, ok = one(a)
	if !ok || !ranged {
		return trunk, from, from, ok
	}
	name, to, ok := one(b)
	return trunk, from, to, ok && name == trunk && to >= from
}

// values añade a into las claves que tiene un archivo en @tx.
func (s *Service) values(ctx context.Context, project string, tx uint64, path string, into map[string]bool) error {
	data, _, err := s.read(ctx, project, tx, path)
	if err != nil {
		return err
	}
	for _, m := range Scan(path, data) {
		into[m.value] = true
	}
	return nil
}

// stop niega el cambio si alguna de sus claves no está marcada en un proyecto que retiene. Lo retenido se anota con tx 0 para
// que quien mantiene pueda marcarlo.
func (s *Service) stop(ctx context.Context, op string, holding []store.Project, hits []hit, agent, human string) error {
	if len(hits) == 0 {
		return nil
	}
	for _, p := range holding {
		ctx := rls.WithOrg(ctx, p.OrgID)
		count, err := s.Q.CountLeakedSecrets(ctx, p.ID)
		if err != nil {
			return err
		}
		held := count.HeldCount
		var blocked []hit
		var fresh []store.LeakedSecret
		unlisted := false // alguna no cupo entre las retenidas y no sale en Claves
		for _, h := range hits {
			fp := h.m.Fingerprint(s.Key, p.ID)
			old, err := s.Q.GetLeakedSecretByFingerprint(ctx, store.GetLeakedSecretByFingerprintParams{ProjectID: p.ID, Fingerprint: fp})
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				blocked = append(blocked, h)
				if held >= MaxOpen {
					unlisted = true
					continue
				}
				row, err := s.Q.InsertLeakedSecret(ctx, store.InsertLeakedSecretParams{ProjectID: p.ID, Fingerprint: fp, Rule: h.m.Rule,
					Path: h.path, Line: int32(h.m.Line), Tx: 0, Agent: agent, Human: human, Hint: h.m.Hint()})
				if errors.Is(err, pgx.ErrNoRows) {
					continue
				} else if err != nil {
					return err
				}
				held++
				fresh = append(fresh, row)
			case err != nil:
				return err
			case old.State == StateOpen && old.Tx == 0:
				blocked = append(blocked, h)
			}
			// Uno que ya entró no se gana nada reteniéndolo, y uno marcado pasa.
		}
		if len(blocked) > 0 {
			s.announce(ctx, p, fresh)
			return refusal(op, message(blocked, unlisted))
		}
	}
	return nil
}

func message(blocked []hit, unlisted bool) string {
	var named []string
	for _, h := range blocked[:min(len(blocked), maxNamed)] {
		named = append(named, fmt.Sprintf("%s en %s, línea %d", Label(h.m.Rule), h.path, h.m.Line))
	}
	list := strings.Join(named, "; ")
	if more := len(blocked) - len(named); more > 0 {
		list += fmt.Sprintf("; y %d más", more)
	}
	next := "Si es una falsa alarma, quien mantiene el proyecto puede marcarla en Claves y después se puede repetir."
	if unlisted {
		next = "Hay demasiadas retenidas sin marcar y no todas quedaron anotadas en Claves: quien mantiene el proyecto marca las " +
			"pendientes y, al repetir el cambio, aparecerán las que falten."
	}
	return "No entró: este proyecto retiene los cambios con claves. Encontrado: " + list + ". Quítala del cambio y, si es de verdad, revócala. " + next
}

// refusal es la negativa con la forma de un error de jig, para que cada pantalla la trate como las demás.
func refusal(op, msg string) error {
	details, _ := json.Marshal(map[string]string{"reason": "secret_held"})
	return &jigd.Error{Op: op, Code: jigd.CodeSecretHeld, Message: msg, Details: details, NotApplied: true}
}

func logFail(ctx context.Context, p store.Project, what string, err error) {
	slog.ErrorContext(ctx, "claves: no se pudo avisar", "proyecto", p.ID, "paso", what, "error", err)
}
