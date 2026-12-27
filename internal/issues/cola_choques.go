package issues

// La cola no pone a dos agentes en el mismo sitio (docs/diseno/COLA-DE-AGENTES.md, «Sin choques»). En las carpetas que dice un
// issue está quien tiene tomado otro de la cola, quien lleva cambios sin entrar según jig y quien avisó que va a tocarlas. Lo que
// choca se deja para después y, si el proyecto lo pide, no se reparte; las dos cosas como mucho un plazo, así que nada frena la
// cola sin fin. Un issue que no dice sus carpetas no choca con nada: no hay nada que saber.

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Por dónde se sabe que alguien está ahí.
const (
	ClashTaken  = "cola"       // tiene tomado otro issue de la cola
	ClashDraft  = "sin_entrar" // jig dice que lleva cambios sin entrar
	ClashIntent = "aviso"      // avisó que va a tocarlo (autoria.DeclareIntent)
)

const (
	clashShown      = 10
	clashJigTimeout = 3 * time.Second // jig no responde: se reparte sin saber lo suyo
	clashNobody     = "otro agente"   // en lugar de un nombre de jig que no es de agente: no se repite texto de cualquiera
)

// Clash es alguien que está en las carpetas de un issue.
type Clash struct {
	Agent   string
	Number  int // el issue que tiene tomado; 0 si no es por la cola
	Via     string
	Folders []string // de las que dice el issue, en las que está

	// Para no contar a quien pide: de quién es lo tomado y qué cuenta avisó.
	owner, user uuid.UUID
}

// Line dice quién es y dónde está: «uno tiene #3 en internal/web».
func (c Clash) Line() string { return c.LineIn(textos.IssuesEEspanol()) }

// LineIn es Line en el idioma de ctx.
func (c Clash) LineIn(ctx context.Context) string {
	agent, where := c.Agent, strings.Join(c.Folders, ", ")
	if agent == clashNobody {
		agent = textos.IssuesEOtroAgente.T(ctx)
	}
	switch c.Via {
	case ClashTaken:
		return textos.IssuesEChoqueTiene.T(ctx, agent, c.Number, where)
	case ClashIntent:
		return textos.IssuesEChoqueAviso.T(ctx, agent, where)
	}
	return textos.IssuesEChoqueSinEntrar.T(ctx, agent, where)
}

// mine dice si ese alguien es t: su propio trabajo no le estorba.
func (c Clash) mine(t Taker) bool {
	if !strings.EqualFold(c.Agent, t.Agent) {
		return false
	}
	switch c.Via {
	case ClashTaken:
		return c.owner == t.Owner
	case ClashIntent:
		return t.Actor.UserID != nil && c.user == *t.Actor.UserID
	}
	return true
}

// ClashLine es la lista en una línea.
func ClashLine(list []Clash) string { return ClashLineIn(textos.IssuesEEspanol(), list) }

// ClashLineIn es ClashLine en el idioma de ctx.
func ClashLineIn(ctx context.Context, list []Clash) string {
	parts := make([]string, len(list))
	for k, c := range list {
		parts[k] = c.LineIn(ctx)
	}
	return strings.Join(parts, "; ")
}

// ClashText es ClashTextIn en español.
func ClashText(list []Clash) string { return ClashTextIn(textos.IssuesEEspanol(), list) }

// ClashTextIn es lo que el encargo dice de quién más está ahí; "" si nadie. Los nombres son de agente y las carpetas, las que una
// persona puso en el issue: nada de texto libre de otro.
func ClashTextIn(ctx context.Context, list []Clash) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n" + textos.EncargoChoques.T(ctx) + "\n")
	for _, c := range list {
		b.WriteString("- " + c.LineIn(ctx) + "\n")
	}
	b.WriteString(textos.EncargoChoquesPie.T(ctx))
	return b.String()
}

// occupant es alguien y las carpetas o archivos que ocupa.
type occupant struct {
	Clash
	paths []string
}

// claimOf es lo que ocupa quien tiene tomado un issue de la cola.
func claimOf(number int, holder string, owner *uuid.UUID, folders []string) occupant {
	c := Clash{Agent: holder, Number: number, Via: ClashTaken}
	if owner != nil {
		c.owner = *owner
	}
	return occupant{Clash: c, paths: folders}
}

// overlaps dice si una ruta ocupada toca la carpeta: es la misma, está dentro o la contiene.
func overlaps(folder, path string) bool {
	return folder == path || strings.HasPrefix(path, folder+"/") || strings.HasPrefix(folder, path+"/")
}

// clashesIn es quién de crowd está en esas carpetas, sea quien sea el que pregunta.
func clashesIn(folders []string, crowd []occupant) []Clash {
	var out []Clash
	for _, o := range crowd {
		var shared []string
		for _, f := range folders {
			if slices.ContainsFunc(o.paths, func(p string) bool { return overlaps(f, p) }) {
				shared = append(shared, f)
			}
		}
		if len(shared) > 0 {
			c := o.Clash
			c.Folders = shared
			out = append(out, c)
		}
	}
	return out
}

// others deja de list lo que no es de t (nil: todo): cada issue tomado y, además, cada agente una sola vez.
func others(list []Clash, t *Taker) []Clash {
	var out []Clash
	for _, c := range list {
		if t != nil && c.mine(*t) {
			continue
		}
		if c.Via != ClashTaken && slices.ContainsFunc(out, func(x Clash) bool { return strings.EqualFold(x.Agent, c.Agent) && slices.Equal(x.Folders, c.Folders) }) {
			continue
		}
		out = append(out, c)
	}
	return out[:min(len(out), clashShown)]
}

// clashOpen dice si lo que choca desde since (cero: aún sin apuntar) sigue dejándose para después: como mucho max.
func clashOpen(since, now time.Time, max time.Duration) bool {
	return since.IsZero() || now.Sub(since) < max
}

func clashAgent(name string) string {
	if !agentName.MatchString(name) {
		return clashNobody
	}
	return name
}

// around es quién está en el proyecto fuera de la cola: lo sin entrar que jig dice y los avisos de intención vivos. known es
// falso si algo no se pudo leer; un fallo no frena el reparto.
func (s *Service) around(ctx context.Context, project uuid.UUID) (crowd []occupant, known bool) {
	known = true
	if s.JigFolders != nil {
		jctx, cancel := context.WithTimeout(ctx, clashJigTimeout)
		folders, err := s.JigFolders(jctx, project)
		cancel()
		if err != nil {
			known = false
			slog.WarnContext(ctx, "cola: no se pudo preguntar a jig quién lleva qué", "proyecto", project, "error", err)
		}
		for _, f := range folders {
			// Solo quien sigue ahí: una carpeta libre o sin latido no dice que nadie vaya a tocar nada ahora.
			if f.State != "busy" || f.Expired || f.Agent == nil || len(f.Paths) == 0 {
				continue
			}
			crowd = append(crowd, occupant{Clash: Clash{Agent: clashAgent(*f.Agent), Via: ClashDraft}, paths: f.Paths})
		}
	}
	now := s.Now()
	rows, err := s.q.QueueIntents(ctx, store.QueueIntentsParams{ProjectID: project, Now: queueTime(now), Since: queueTime(now.Add(-autoria.IntentMax))})
	if err != nil {
		slog.WarnContext(ctx, "cola: no se pudieron leer los avisos de intención", "proyecto", project, "error", err)
		return crowd, false
	}
	for _, r := range rows {
		crowd = append(crowd, occupant{Clash: Clash{Agent: clashAgent(r.Agent), Via: ClashIntent, user: r.UserID}, paths: []string{r.Path}})
	}
	return crowd, known
}

// clashable dice si tiene sentido mirar quién está donde va: libre, con carpetas y sin otro motivo que ya lo pare para todos.
func (i QueueItem) clashable() bool {
	return i.Holder == "" && len(i.Folders) > 0 && !i.Changed && !i.Exhausted() && !i.Awaiting && !i.Blocked
}

// markClashes pone en lo libre quién está en sus carpetas y si por eso se deja para después o no se reparte todavía.
func (s *Service) markClashes(ctx context.Context, project uuid.UUID, items []QueueItem, limits QueueLimits) {
	if !slices.ContainsFunc(items, QueueItem.clashable) {
		return
	}
	var crowd []occupant
	for _, i := range items {
		if i.Holder != "" && !i.Awaiting && len(i.Folders) > 0 {
			crowd = append(crowd, claimOf(i.Number, i.Holder, i.HolderOwner, i.Folders))
		}
	}
	rest, _ := s.around(ctx, project)
	crowd = append(crowd, rest...)
	now := s.Now()
	for k := range items {
		i := &items[k]
		if !i.clashable() {
			continue
		}
		i.clashes = clashesIn(i.Folders, crowd)
		if len(i.clashes) == 0 {
			continue
		}
		i.Clashes = others(i.clashes, nil)
		i.Defer = clashOpen(i.clashSince, now, limits.Lease())
		i.Hold = i.Defer && limits.WaitOnClash
	}
}

// Postponed dice si t lo deja para después: otro está en sus carpetas y sigue en plazo.
func (i QueueItem) Postponed(t Taker) bool { return i.Defer && len(others(i.clashes, &t)) > 0 }

// HeldByClash dice si t podría tomarlo de no ser porque el proyecto manda esperar a quien está en sus carpetas.
func (i QueueItem) HeldByClash(t Taker) bool { return i.Hold && i.Postponed(t) && i.takeable(t) }

// crowding es lo que Take sabe, ya con el cierre de la cola, de quién está en las carpetas de lo que hay en ella.
type crowding struct {
	crowd     []occupant
	postponed []int32 // lo que quien pide deja para después; nunca nil
}

// clashesNow mira quién está en las carpetas de la cola y apunta desde cuándo choca cada issue libre. rest y known son lo de
// around, leído antes de abrir la transacción.
func (s *Service) clashesNow(ctx context.Context, q *store.Queries, project uuid.UUID, t Taker, rest []occupant, known bool, max time.Duration) (crowding, error) {
	out := crowding{postponed: []int32{}}
	rows, err := q.QueueWithFolders(ctx, project)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		if r.Holder != "" && !r.Awaiting {
			out.crowd = append(out.crowd, claimOf(int(r.Number), r.Holder, r.HolderOwner, r.Folders))
		}
	}
	out.crowd = append(out.crowd, rest...)
	now := s.Now()
	clashing := []int32{}
	for _, r := range rows {
		if r.Holder != "" {
			continue
		}
		all := clashesIn(r.Folders, out.crowd)
		// Sin saberlo todo no se olvida desde cuándo chocaba: si no, un jig que no responde alargaría la espera.
		if len(all) > 0 || !known && r.ClashSince.Valid {
			clashing = append(clashing, r.Number)
		}
		if len(others(all, &t)) > 0 && clashOpen(r.ClashSince.Time, now, max) {
			out.postponed = append(out.postponed, r.Number)
		}
	}
	return out, q.QueueClashMark(ctx, store.QueueClashMarkParams{ProjectID: project, Numbers: clashing, Now: queueTime(now)})
}
