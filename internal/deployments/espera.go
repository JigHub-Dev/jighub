package deployments

// Lo que puede hacer esperar a un despliegue ya autorizado: una espera programada, una ventana horaria y las congelaciones del
// proyecto. La vuelta atrás no espera. Una persona que ajusta el proyecto puede saltar la espera, y queda apuntado.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/horario"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxWaitMinutes es la espera programada más larga: 30 días.
const MaxWaitMinutes = 30 * 24 * 60

// Hold es por qué un despliegue todavía no puede empezar. Until es cuándo se espera que pueda; cero si no se sabe.
type Hold struct {
	Reason string // en español: la API; la web usa ReasonIn
	Until  time.Time
	say    textos.EntregaAFrase
}

// ReasonIn es Reason en el idioma de ctx.
func (h *Hold) ReasonIn(ctx context.Context) string {
	if h.say == nil {
		return h.Reason
	}
	return h.say(ctx)
}

// holdOf arma la espera: no puede empezar por why; until, si no es cero, es cuándo podrá.
func holdOf(why []textos.EntregaAFrase, until time.Time) *Hold {
	say := func(ctx context.Context) string {
		said := make([]string, len(why))
		for i, w := range why {
			said[i] = w(ctx)
		}
		out := textos.EntregaENoPuedeEmpezar.T(ctx, strings.Join(said, "; "))
		if !until.IsZero() {
			out += textos.EntregaEPodra.T(ctx, textos.EntregaACuando(ctx, until))
		}
		return out
	}
	return &Hold{Reason: say(textos.EntregaAES()), Until: until, say: say}
}

// ErrSkipOnWeb: saltar la espera es una decisión de una persona, como el visto bueno.
var ErrSkipOnWeb = textos.EntregaAConTexto(&Error{Kind: KindForbidden, Code: "approve_on_web", Msg: textos.EntregaESaltarEnWeb.En(idioma.ES)}, textos.EntregaESaltarEnWeb)

// waits dice si a ese despliegue se le puede aplicar una espera: la vuelta atrás y lo cerrado no esperan. Lo que una persona
// saltó solo espera ya a que se desbloquee el entorno.
func waits(d Deployment) bool {
	return !d.Rollback && d.replaces == nil && (d.State == StateRequested || d.State == StateAuthorized)
}

// Holding dice por qué d todavía no puede empezar en env; nil si puede (o si ya no es cosa de esperar). El visto bueno no
// cuenta aquí: es su estado.
func (s *Service) Holding(ctx context.Context, p store.Project, env Environment, d Deployment) (*Hold, error) {
	if !waits(d) {
		return nil, nil
	}
	now := s.now()
	from := now
	var why []textos.EntregaAFrase
	if env.Locked() {
		why = append(why, func(ctx context.Context) string {
			return textos.EntregaEEstaBloqueado.T(ctx, env.Name, strings.TrimRight(env.LockReason, ". "))
		})
	}
	if d.SkippedBy != "" { // una persona saltó las esperas: queda el bloqueo, que no se salta
		if len(why) == 0 {
			return nil, nil
		}
		return holdOf(why[:1], time.Time{}), nil
	}
	if d.NotBefore.After(now) {
		from = d.NotBefore
		why = append(why, func(ctx context.Context) string {
			return textos.EntregaEEsperaProgramada.T(ctx, textos.EntregaACuando(ctx, d.NotBefore))
		})
	}
	gone := false // sin fecha: el entorno anterior volvió atrás
	soaking, ready, err := s.soakFrase(ctx, p, env, d.Tx, now)
	if err != nil {
		return nil, err
	}
	if soaking != nil {
		why = append(why, soaking)
		gone = ready.IsZero()
		if ready.After(from) {
			from = ready
		}
	}
	if env.RespectsFreeze && s.Frozen != nil {
		reason, end, err := s.Frozen(ctx, p)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			why = append(why, func(ctx context.Context) string {
				return textos.EntregaECongeladoHasta.T(ctx, textos.EntregaACuando(ctx, end), strings.TrimRight(reason, ". "))
			})
			if end.After(from) {
				from = end
			}
		}
	}
	until := from
	if env.Window != nil {
		// Se mira al final de lo demás: es cuando importa que la ventana esté abierta.
		closed, err := env.Window.At(from)
		if err != nil {
			return nil, err
		}
		if closed != nil {
			why = append(why, func(ctx context.Context) string { return textos.EntregaEFueraDeVentana.T(ctx, env.Window.String()) })
			until = closed.Until
		}
	}
	busy := false
	if env.OneAtATime {
		open, err := s.q.ListOpenDeployments(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		if tx := running(open, env.ID, d.ID); tx != 0 {
			busy = true
			why = append(why, func(ctx context.Context) string { return textos.EntregaEOtroEnCurso.T(ctx, tx) })
		}
	}
	if len(why) == 0 {
		return nil, nil
	}
	var can time.Time
	if until.After(now) && !busy && !gone && !env.Locked() { // cuándo acaba lo que está en curso o el bloqueo no se sabe
		can = until.UTC()
	}
	return holdOf(why, can), nil
}

// running es el @N de otro despliegue en curso en ese entorno; 0 si no hay.
func running(open []store.Deployment, env, but uuid.UUID) int64 {
	for _, o := range open {
		if o.EnvironmentID == env && o.State == StateRunning && o.ID != but {
			return o.Tx
		}
	}
	return 0
}

func busyText(env string, tx int64) string {
	return fmt.Sprintf("Hay otro despliegue en curso en %s, el de @%d.", env, tx) // idioma: no (sin uso)
}

// HoldOf es Holding para quien solo tiene el despliegue (la API, la web).
func (s *Service) HoldOf(ctx context.Context, p store.Project, d Deployment) (*Hold, error) {
	if !waits(d) {
		return nil, nil
	}
	envs, err := s.envsByID(ctx, p)
	if err != nil {
		return nil, err
	}
	env := envs[d.envID]
	if env.Removed {
		return nil, nil
	}
	return s.Holding(ctx, p, env, d)
}

// hold apunta que un despliegue recién autorizado se queda esperando, para avisar cuando pueda. Un fallo no deshace nada: la
// espera se comprueba igual al empezar.
func (s *Service) hold(ctx context.Context, p store.Project, env Environment, d Deployment) Deployment {
	if d.State != StateAuthorized {
		return d
	}
	h, err := s.Holding(ctx, p, env, d)
	if err == nil && h != nil {
		_, err = s.q.SetDeploymentHeld(ctx, store.SetDeploymentHeldParams{Held: true, ProjectID: p.ID, ID: d.ID})
		d.Waiting = true
	}
	if err != nil {
		slog.WarnContext(ctx, "despliegues: no se pudo apuntar la espera", "despliegue", d.ID, "error", err) // idioma: no (registro)
	}
	return d
}

// Skip salta la espera de un despliegue: una persona con su sesión web que ajusta el proyecto, diciendo por qué. No da el visto
// bueno.
func (s *Service) Skip(ctx context.Context, p store.Project, who Who, id uuid.UUID, reason string) (Deployment, error) {
	reason = strings.TrimSpace(reason)
	switch {
	case who.Actor.Token != nil || !who.Actor.IsHuman():
		return Deployment{}, ErrSkipOnWeb
	case p.ArchivedAt.Valid:
		return Deployment{}, errArchived
	case !s.CanConfigure(ctx, who.Actor, p):
		return Deployment{}, forbiddenB(textos.EntregaESaltarPidePermiso)
	case reason == "":
		return Deployment{}, invalidB(textos.EntregaEPorQueNoPuedeEsperar)
	case utf8.RuneCountInString(reason) > MaxText:
		return Deployment{}, textos.EntregaAConFrase(invalid("%s", textos.EntregaEMotivoMax.T(textos.EntregaAES(), MaxText)), func(ctx context.Context) string { return textos.EntregaEMotivoMax.T(ctx, MaxText) })
	}
	d, err := s.Get(ctx, p, id)
	if err != nil {
		return Deployment{}, err
	}
	envs, err := s.envsByID(ctx, p)
	if err != nil {
		return Deployment{}, err
	}
	env := envs[d.envID]
	if env.Removed {
		return Deployment{}, conflictB(textos.EntregaEEntornoYaNo)
	}
	if env.Locked() {
		return Deployment{}, textos.EntregaAConFrase(conflict("%s", textos.EntregaEBloqueoNoSeSalta.T(textos.EntregaAES(), env.Name)), func(ctx context.Context) string { return textos.EntregaEBloqueoNoSeSalta.T(ctx, env.Name) })
	}
	h, err := s.Holding(ctx, p, env, d)
	if err != nil {
		return Deployment{}, err
	}
	if h == nil {
		return Deployment{}, conflictB(textos.EntregaENoEstaEsperando)
	}
	var row store.Deployment
	err = s.inTx(ctx, func(q *store.Queries) error {
		var err error
		row, err = q.SkipDeploymentWait(ctx, store.SkipDeploymentWaitParams{SkippedBy: who.Actor.Handle, ProjectID: p.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return conflictB(textos.EntregaEYaNoEspera)
		} else if err != nil {
			return err
		}
		return insertEvent(ctx, q, row, who, DecisionSkip, "Saltó la espera: "+reason) // idioma: no (se guarda en el historial del despliegue)
	})
	if err != nil {
		return Deployment{}, err
	}
	d = deploymentOf(row, env)
	s.record(ctx, p, who, audit.DeploymentWaitSkipped, id, map[string]any{"deployment": id.String(), "environment": env.Name, "tx": d.Tx, "motivo": reason})
	if d.State == StateAuthorized {
		d.Released = true
		s.emit(ctx, p, d, ActionReady, who)
	}
	return d, nil
}

// Release suelta los despliegues que esperaban y ya pueden empezar, y avisa una vez de cada uno. La llama una tarea periódica.
func (s *Service) Release(ctx context.Context) error {
	all := rls.Maintenance(ctx, "soltar los despliegues cuya espera terminó, de cualquier organización") // idioma: no (etiqueta interna de la base)
	rows, err := s.q.ListHeldDeployments(all)
	if err != nil {
		return err
	}
	var failed []error
	for _, r := range rows {
		if err := s.release(all, r); err != nil {
			failed = append(failed, fmt.Errorf("despliegue %s: %w", r.ID, err)) // idioma: no (error interno)
		}
	}
	return errors.Join(failed...)
}

func (s *Service) release(ctx context.Context, r store.Deployment) error {
	p, err := s.q.GetProjectByID(ctx, r.ProjectID)
	if err != nil {
		return err
	}
	if p.ArchivedAt.Valid {
		return nil
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	envs, err := s.envsByID(ctx, p)
	if err != nil {
		return err
	}
	env := envs[r.EnvironmentID]
	if env.Removed {
		return nil
	}
	d := deploymentOf(r, env)
	h, err := s.Holding(ctx, p, env, d)
	if err != nil || h != nil {
		return err
	}
	n, err := s.q.SetDeploymentHeld(ctx, store.SetDeploymentHeldParams{Held: false, ProjectID: p.ID, ID: d.ID})
	if err != nil || n == 0 {
		return err
	}
	d.Released, d.Waiting = true, false
	s.emit(ctx, p, d, ActionReady, Who{Actor: authz.Actor{Handle: "jighub"}})
	return nil
}

// windowOf es la ventana guardada de un entorno; nil si no tiene.
func windowOf(zone string, days, from, to int32) *horario.Schedule {
	if days == 0 {
		return nil
	}
	return &horario.Schedule{Zone: zone, Days: uint8(days), From: int(from), To: int(to)}
}

// windowText resume la ventana para la auditoría y las respuestas; vacío si no hay.
func windowText(w *horario.Schedule) string {
	if w == nil {
		return ""
	}
	return w.String()
}
