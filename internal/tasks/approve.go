package tasks

// La aprobación del código que se ejecuta donde hay secretos. Aceptar la definición no basta: la orden llama guiones que quien
// entra cambios puede cambiar. En una tarea con secretos, o en un proyecto con una máquina que los recibe, lo aprobado son la
// definición y el contenido del árbol en el @N que la persona vio (o solo las rutas que declare `paths`). Un @N de jig no
// cambia nunca, así que ese número es la huella del contenido.

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// MaxPaths es cuántas rutas puede declarar `paths`.
	MaxPaths = 20
	// maxChangedShown es cuántos archivos cambiados se enseñan.
	maxChangedShown = 50
)

// Hold es por qué una tarea espera la aprobación de una persona. Cero: no espera.
type Hold struct {
	Why     string               `json:"reason"`
	Since   uint64               `json:"approved_tx,omitempty"` // 0: nunca se aprobó
	Changed []string             `json:"changed,omitempty"`     // de lo vigilado, desde Since; como mucho 50
	Watches []string             `json:"watches,omitempty"`     // vacío: todo el árbol
	why     textos.EntregaAFrase // Why en los dos idiomas; Why va en español
}

// waits apunta por qué espera.
func (h *Hold) waits(f textos.EntregaAFrase) { h.Why, h.why = f.ES(), f }

// WhyIn es Why en el idioma de ctx.
func (h Hold) WhyIn(ctx context.Context) string {
	if h.why == nil {
		return h.Why
	}
	return h.why(ctx)
}

// HoldSubject es el asunto del aviso de que una tarea espera aprobación.
func HoldSubject(task string) string { return "tarea " + task + " espera" }

// Waiting dice si la tarea espera aprobación.
func (h Hold) Waiting() bool { return h.Why != "" }

// Text es la frase entera: por qué, qué cambió y quién la aprueba, en español.
func (h Hold) Text() string { return h.TextIn(textos.EntregaAES()) }

// TextIn es Text en el idioma de ctx.
func (h Hold) TextIn(ctx context.Context) string {
	if !h.Waiting() {
		return ""
	}
	out := h.WhyIn(ctx)
	if len(h.Changed) > 0 {
		changed := slices.Clone(h.Changed)
		for i, c := range changed {
			if c == textos.EntregaAArchivosOcultos.En(idioma.ES) {
				changed[i] = textos.EntregaAArchivosOcultos.T(ctx)
			}
		}
		out += textos.EntregaATareaCambioDe.T(ctx, strings.Join(changed, ", "))
	}
	return out + textos.EntregaALaApruebaEnWeb.T(ctx)
}

// cleanWatch deja una ruta de `paths` en su forma única; falso si no vale.
func cleanWatch(w string) (string, bool) {
	w = strings.TrimSuffix(w, "/")
	if w == "" || w == "." || w == ".." || strings.HasPrefix(w, "/") || strings.HasPrefix(w, "../") || path.Clean(w) != w ||
		strings.ContainsAny(w, "\\*?[\x00\n\r") {
		return "", false
	}
	return w, true
}

// watched dice si un cambio en file toca lo vigilado: la ruta, algo dentro de ella o una carpeta que la contiene (que puede
// haber pasado a ser un enlace).
func watched(paths []string, file string) bool {
	if len(paths) == 0 {
		return true
	}
	return slices.ContainsFunc(paths, func(w string) bool {
		return file == w || strings.HasPrefix(file, w+"/") || strings.HasPrefix(w, file+"/")
	})
}

// gated dice si la tarea pide que se apruebe el código: tiene secretos, o el proyecto tiene una máquina que los recibe (de
// este proyecto o de otro), y lo que una orden deje vivo ahí podría leerlos.
func (s *Runs) gated(ctx context.Context, p store.Project, d Definition) (bool, error) {
	if d.HasSecrets() {
		return true, nil
	}
	return s.q.ProjectUsesSecretRunner(ctx, p.ID)
}

// changedBetween son los archivos vigilados que difieren entre los árboles de @a y @b del tronco principal.
func (s *Runs) changedBetween(ctx context.Context, p store.Project, paths []string, a, b uint64) ([]string, error) {
	if a == b {
		return nil, nil
	}
	diff, err := s.Jig.DiffRange(jigd.WithTrunk(authz.AsSystem(ctx), jigd.Principal), p.JigdProject, min(a, b), max(a, b), "", true)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range diff.Files {
		if watched(paths, f.Path) || f.OldPath != "" && watched(paths, f.OldPath) {
			out = append(out, f.Path)
		}
	}
	if diff.Hidden > 0 { // lo que no se enseña no se puede dar por igual
		out = append(out, textos.EntregaAArchivosOcultos.En(idioma.ES))
	}
	return out, nil
}

// Clearance dice si la tarea d puede ejecutarse sobre @tx, o qué falta por aprobar.
func (s *Runs) Clearance(ctx context.Context, p store.Project, d Definition, tx uint64) (Hold, error) {
	gated, err := s.gated(ctx, p, d)
	if err != nil || !gated {
		return Hold{}, err
	}
	row, err := s.q.GetTaskAccept(ctx, store.GetTaskAcceptParams{ProjectID: p.ID, Task: d.Name})
	if errors.Is(err, pgx.ErrNoRows) {
		return s.judge(ctx, p, d, tx, nil)
	}
	if err != nil {
		return Hold{}, err
	}
	return s.judge(ctx, p, d, tx, &Acceptance{Fingerprint: row.Fingerprint, Tx: uint64(row.AcceptedTx)})
}

// Clearances es Clearance para enseñar muchas tareas de p: con las aprobaciones ya leídas (Secrets.Acceptances) y preguntando
// por la máquina una sola vez. Lo que ejecuta una tarea usa Clearance, que lee en el momento.
func (s *Runs) Clearances(p store.Project, tx uint64, accepts map[string]Acceptance) func(context.Context, Definition) (Hold, error) {
	var runner *bool
	return func(ctx context.Context, d Definition) (Hold, error) {
		if !d.HasSecrets() {
			if runner == nil {
				uses, err := s.gated(ctx, p, d)
				if err != nil {
					return Hold{}, err
				}
				runner = &uses
			}
			if !*runner {
				return Hold{}, nil
			}
		}
		if a, ok := accepts[d.Name]; ok {
			return s.judge(ctx, p, d, tx, &a)
		}
		return s.judge(ctx, p, d, tx, nil)
	}
}

// judge es lo que le falta a una tarea que pide aprobación, dada la que tiene (nil: ninguna).
func (s *Runs) judge(ctx context.Context, p store.Project, d Definition, tx uint64, a *Acceptance) (Hold, error) {
	h := Hold{Watches: d.Paths}
	if a == nil {
		h.waits(func(ctx context.Context) string { return textos.EntregaANadieAprobo.T(ctx, d.Name) })
		return h, nil
	}
	since := a.Tx
	changed, err := s.changedBetween(ctx, p, d.Paths, since, tx)
	if err != nil {
		return Hold{}, err
	}
	switch {
	case a.Fingerprint != d.Fingerprint():
		h.waits(func(ctx context.Context) string { return textos.EntregaADefinicionNo.T(ctx, d.Name, since) })
	case len(changed) > 0:
		h.waits(func(ctx context.Context) string { return textos.EntregaACodigoNo.T(ctx, d.Name, tx, since) })
	default:
		return Hold{}, nil
	}
	h.Since, h.Changed = since, changed[:min(len(changed), maxChangedShown)]
	return h, nil
}

// WaitingApproval cuenta las tareas de p, en la punta, que no corren hasta que alguien que administra las apruebe.
func (s *Runs) WaitingApproval(ctx context.Context, p store.Project) (int, error) {
	defs, err := Load(ctx, s.Jig, p.JigdProject, 0)
	if errors.Is(err, ErrNoSupport) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range defs.Tasks {
		if d.Problem != "" {
			continue
		}
		h, err := s.Clearance(ctx, p, d, defs.Tx)
		if err != nil {
			return 0, err
		}
		if h.Waiting() {
			n++
		}
	}
	return n, nil
}

// runnableTx es el @N sobre el que puede salir sola por `land` o `green`: tx si está aprobado y, si no, el último aprobado con
// esta definición (con muchos cambios seguidos, la punta ya no es la que se miró). Cero: ninguno. El Hold es lo que le falta a
// tx aunque salga sobre uno anterior.
func (s *Runs) runnableTx(ctx context.Context, p store.Project, d Definition, tx uint64) (uint64, Hold, error) {
	h, err := s.Clearance(ctx, p, d, tx)
	if err != nil || !h.Waiting() {
		return tx, h, err
	}
	row, err := s.q.GetTaskAccept(ctx, store.GetTaskAcceptParams{ProjectID: p.ID, Task: d.Name})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, h, nil
	}
	if err != nil || row.Fingerprint != d.Fingerprint() || uint64(row.AcceptedTx) > tx {
		return 0, h, err
	}
	return uint64(row.AcceptedTx), h, nil
}

// unapproved dice por qué una ejecución ya creada no puede correr por falta de aprobación; vacío: puede.
func (s *Runs) unapproved(ctx context.Context, p store.Project, run store.TaskRun) (string, error) {
	if len(run.SecretNames) == 0 {
		if uses, err := s.q.ProjectUsesSecretRunner(ctx, p.ID); err != nil || !uses {
			return "", err
		}
	}
	d, err := s.definitionOf(ctx, p, run)
	if errors.Is(err, ErrNoSupport) || err == nil && d == nil {
		return "", nil // sin definición legible no se envía ni recibe secretos
	}
	if err != nil {
		return "", err
	}
	h, err := s.Clearance(ctx, p, *d, uint64(run.Tx))
	if err == nil && h.Waiting() {
		s.held(ctx, p, *d, uint64(run.Tx), h, run.ActorID)
	}
	return h.Text(), err
}

// Approve acepta la tarea tal como la persona la vio: la definición de huella seen sobre @seenTx. Si desde entonces cambió la
// definición o algo de lo vigilado, no vale. Solo una persona que administra, con su sesión.
func (s *Runs) Approve(ctx context.Context, actor authz.Actor, p store.Project, task string, seenTx uint64, seen, ip string) error {
	if !s.Secrets.CanAdmin(ctx, actor, p) {
		return ErrAdminOnly
	}
	tip, err := Load(ctx, s.Jig, p.JigdProject, 0)
	if err != nil {
		return err
	}
	now, ok := tip.Find(task)
	if !ok || now.Fingerprint() != seen || seenTx == 0 || seenTx > tip.Tx {
		return ErrDefinitionChanged
	}
	if seenTx != tip.Tx {
		at, err := Load(ctx, s.Jig, p.JigdProject, seenTx)
		if err != nil {
			return err
		}
		if d, ok := at.Find(task); !ok || d.Fingerprint() != seen {
			return ErrDefinitionChanged
		}
		gated, err := s.gated(ctx, p, now)
		if err != nil {
			return err
		}
		if gated {
			changed, err := s.changedBetween(ctx, p, now.Paths, seenTx, tip.Tx)
			if err != nil {
				return err
			}
			if len(changed) > 0 {
				return ErrDefinitionChanged
			}
		}
	}
	if err := s.Secrets.Accept(ctx, actor, p, now, seenTx, seen, ip); err != nil {
		return err
	}
	s.decided(ctx, p, task, true, actor)
	return nil
}

// floor es el @N puesto en el entorno en que despliega una tarea (0: nada).
func (s *Runs) floor(ctx context.Context, p store.Project, env string) (uint64, error) {
	tx, err := s.q.EnvironmentFloor(ctx, store.EnvironmentFloorParams{ProjectID: p.ID, Environment: env})
	return uint64(tx), err
}

// retreatApproved dice si una persona autorizó en Entornos poner @tx sustituyendo a @floor.
func (s *Runs) retreatApproved(ctx context.Context, p store.Project, env string, tx, floor uint64) (bool, error) {
	return s.q.RetreatApproved(ctx, store.RetreatApprovedParams{ProjectID: p.ID, Environment: env, Tx: int64(tx), Replaces: int64(floor)})
}

func retreatText(env string, tx, floor uint64) string { return retreatFrase(env, tx, floor).ES() }

// retreatFrase es retreatText en los dos idiomas.
func retreatFrase(env string, tx, floor uint64) textos.EntregaAFrase {
	return func(ctx context.Context) string {
		return textos.EntregaAAnteriorAPuesto.T(ctx, tx, env, floor) + textos.EntregaARetiraria.T(ctx, tx+1, floor) +
			textos.EntregaAApuntaDespliegue.T(ctx, tx, env)
	}
}

// retreating dice por qué una ejecución que despliega algo anterior a lo puesto no puede correr; vacío: puede.
func (s *Runs) retreating(ctx context.Context, p store.Project, run store.TaskRun) (string, error) {
	if run.Environment == "" {
		return "", nil
	}
	floor, err := s.floor(ctx, p, run.Environment)
	if err != nil || uint64(run.Tx) >= floor || run.ReplacesTx != nil && uint64(*run.ReplacesTx) == floor {
		return "", err
	}
	ok, err := s.retreatApproved(ctx, p, run.Environment, uint64(run.Tx), floor)
	if err != nil || ok {
		return "", err
	}
	return retreatText(run.Environment, uint64(run.Tx), floor), nil
}
