package claves

// Antes de que más gente vea un proyecto (hacerlo público o interno, enviarlo a git, traspasarlo) se mira toda su historia, la
// de todos los troncos. Lo que quede sin resolver pide confirmar las rutas; si no se acabó de mirar, no se sigue.

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/enclaro"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/secretos"
	"jighub/internal/store"
)

// shownFindings son los hallazgos que se escriben en el mensaje; las rutas van todas aparte.
const shownFindings = 20

// Finding es un hallazgo sin resolver: dónde está y de qué tipo, nunca el valor.
type Finding struct {
	Path  string `json:"path"`
	Line  int    `json:"line"`
	At    string `json:"at"` // @N, o tronco@N
	Type  string `json:"type"`
	Label string `json:"label"`

	Found time.Time `json:"-"` // cuándo se anotó
}

// String es «ruta, línea N (@N): tipo».
func (f Finding) String() string {
	return f.Path + ", línea " + strconv.Itoa(f.Line) + " (" + f.At + "): " + f.Label
}

// Stop es por qué todavía no se abre. Nada se cambió.
type Stop struct {
	Running, Failed, Full bool  // sin acabar de mirar; no se pudo mirar; hay tantos abiertos que no se puede acabar
	Incoming              bool  // lo que se iba a traer de otro proyecto (ReviewIncoming), no la historia de este
	Public                bool  // lo que se pidió es hacerlo público
	Done, Total           int64 // cambios mirados, con Running
	Findings              []Finding
	Unchecked             []string // lo que no se pudo mirar: @N, con su ruta si se sabe
}

// uncheckedPath es lo que se confirma de algo sin mirar: su ruta o, si no se sabe, la entrada entera.
func uncheckedPath(entry string) string {
	_, p, ok := strings.Cut(entry, " ")
	if !ok || p == "(lista de archivos recortada)" {
		return entry
	}
	return p
}

// Paths son las rutas que hay que confirmar para seguir, sin repetir.
func (s *Stop) Paths() []string {
	out := make([]string, 0, len(s.Findings)+len(s.Unchecked))
	for _, f := range s.Findings {
		out = append(out, f.Path)
	}
	for _, u := range s.Unchecked {
		out = append(out, uncheckedPath(u))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// KnownAt dice si todo lo que hay que confirmar ya estaba anotado en `at`: lo que se confirmó entonces.
func (s *Stop) KnownAt(at time.Time) bool {
	return s.Confirmable() && !slices.ContainsFunc(s.Findings, func(f Finding) bool { return f.Found.After(at) })
}

// Confirmable dice si confirmando las rutas se sigue.
func (s *Stop) Confirmable() bool { return !s.Running && !s.Failed && !s.Full }

// Headline es el porqué en una frase, sin la lista.
func (s *Stop) Headline() string {
	if s.Public {
		plain := *s
		plain.Public = false
		return enclaro.AlHacerPublico + " " + plain.Headline()
	}
	switch {
	case s.Failed:
		return "No se pudo mirar si la historia lleva claves, así que no se cambió nada. Repite en unos minutos."
	case s.Running:
		return fmt.Sprintf("Antes de que lo vea más gente se mira toda la historia y todavía no se acabó (%d de %d cambios). "+
			"No se cambió nada: se sigue mirando solo; repite en unos minutos.", s.Done, s.Total)
	case s.Incoming:
		return "Lo que se traería lleva claves y aquí lo vería gente que no ve el original. No entró nada: cámbialas en el original, o confirma esas rutas para seguir."
	case s.Full:
		return fmt.Sprintf("Hay %d claves sin resolver o más y así no se puede acabar de mirar la historia. No se cambió nada: márcalas en Seguridad, Claves, y repite.", MaxOpen)
	}
	return "La historia lleva claves sin resolver y con esto la vería más gente. No se cambió nada: cámbialas donde se usen y márcalas en Seguridad, Claves, o confirma esas rutas para seguir."
}

// Lines son los hallazgos y lo que no se pudo mirar, una línea cada uno y como mucho shownFindings de cada.
func (s *Stop) Lines() []string {
	var out []string
	for i, f := range s.Findings {
		if i == shownFindings {
			out = append(out, "y "+strconv.Itoa(len(s.Findings)-shownFindings)+" más")
			break
		}
		out = append(out, f.String())
	}
	for i, u := range s.Unchecked {
		if i == shownFindings {
			break
		}
		out = append(out, "sin poder mirar: "+u)
	}
	return out
}

// Error lleva la frase y la lista: es lo que leen la API, jh y MCP.
func (s *Stop) Error() string {
	if lines := s.Lines(); len(lines) > 0 {
		return s.Headline() + " Están en: " + strings.Join(lines, "; ") + "."
	}
	return s.Headline()
}

// Audit deja en el detalle de la auditoría lo que se confirmó: rutas y hallazgos, sin valores. Sin nada que confirmar no
// pone nada.
func (s *Stop) Audit(detail map[string]any) {
	if s != nil {
		detail["claves_confirmadas"], detail["claves_hallazgos"] = s.Paths(), s.Lines()
	}
}

// Review mira lo que falte de la historia de p y de sus troncos. allow son las rutas que quien pide confirma. Sin error se puede
// seguir, y confirmed, si no es nil, es lo que hubo que confirmar. El error es siempre un *Stop.
func (s *Service) Review(ctx context.Context, p store.Project, allow []string) (confirmed *Stop, err error) {
	return s.review(ctx, p, allow, true)
}

// ReviewMirror es Review para el espejo a git, que solo envía `principal`: lo de los demás troncos no sale y no frena.
func (s *Service) ReviewMirror(ctx context.Context, p store.Project, allow []string) (confirmed *Stop, err error) {
	return s.review(ctx, p, allow, false)
}

func (s *Service) review(ctx context.Context, p store.Project, allow []string, all bool) (confirmed *Stop, err error) {
	ctx = rls.Maintenance(ctx, "claves: revisión antes de que más gente vea el proyecto")
	res, err := s.pass(ctx, p, all, reviewTime)
	if err != nil {
		slog.ErrorContext(ctx, "claves: no se pudo mirar antes de abrir", "proyecto", p.ID, "error", err)
		return nil, &Stop{Failed: true}
	}
	if res.more {
		if s.Later != nil {
			if err := s.Later(ctx, p.ID); err != nil {
				slog.ErrorContext(ctx, "claves: no se pudo encolar la revisión", "proyecto", p.ID, "error", err)
			}
		}
		return nil, &Stop{Running: true, Done: res.done, Total: res.total}
	}
	rows, err := s.Q.ListLeakedSecrets(ctx, store.ListLeakedSecretsParams{ProjectID: p.ID, MaxRows: MaxList})
	if err != nil {
		slog.ErrorContext(ctx, "claves: no se pudieron leer los hallazgos", "proyecto", p.ID, "error", err)
		return nil, &Stop{Failed: true}
	}
	var open []Finding
	for _, f := range rows {
		if f.State == StateOpen && f.Tx > 0 && (all || f.Trunk == "") { // lo retenido no entró: no está en la historia
			open = append(open, Finding{Path: f.Path, Line: int(f.Line), At: jigd.Ref(f.Trunk, uint64(f.Tx)), Type: f.Rule, Label: Label(f.Rule), Found: f.FoundAt.Time})
		}
	}
	unchecked := res.unchecked
	if !all { // lo de otro tronco va como «tronco@N»
		unchecked = slices.DeleteFunc(slices.Clone(unchecked), func(u string) bool { return !strings.HasPrefix(u, "@") })
	}
	stop := &Stop{Full: res.full, Findings: open, Unchecked: unchecked}
	if res.full || slices.ContainsFunc(stop.Paths(), func(path string) bool { return !slices.Contains(allow, path) }) {
		return nil, stop
	}
	if len(stop.Paths()) == 0 {
		return nil, nil
	}
	return stop, nil
}

// Incoming es un archivo que entra desde otro proyecto: lo que había aquí (nil si es nuevo) y lo que llega.
type Incoming struct {
	Path     string
	Old, New []byte
}

// ReviewIncoming es Review para lo que entra desde otro proyecto: lo que parece una clave y aquí no estaba pide confirmar su
// ruta. at es de dónde viene (el @N del original).
func ReviewIncoming(at string, files []Incoming, allow []string) (confirmed *Stop, err error) {
	stop := &Stop{Incoming: true}
	for _, f := range files {
		for _, h := range secretos.Nuevos(f.Path, f.Old, f.New) {
			stop.Findings = append(stop.Findings, Finding{Path: f.Path, Line: h.Linea, At: at, Type: h.Tipo, Label: h.Nombre()})
		}
	}
	if len(stop.Findings) == 0 {
		return nil, nil
	}
	if slices.ContainsFunc(stop.Paths(), func(path string) bool { return !slices.Contains(allow, path) }) {
		return nil, stop
	}
	return stop, nil
}

// MoreReaders dice si alguien podría leer `to` sin poder leer `from`: con ese paso el proyecto lo ve más gente. extra son
// cuentas que quedarán con acceso y todavía no tienen fila.
func MoreReaders(ctx context.Context, q store.Querier, from, to store.Project, extra ...uuid.UUID) (bool, error) {
	if from.Visibility == authz.VisPublic {
		return false, nil
	}
	if to.Visibility == authz.VisPublic {
		return true, nil
	}
	ctx = authz.WithoutOrigin(authz.WithoutSession(rls.Maintenance(ctx, "claves: quién verá lo que antes no veía")))
	ids, err := q.ListProjectRoleUserIDs(ctx, to.ID)
	if err != nil {
		return false, err
	}
	members, err := q.ListOrgMemberIDs(ctx, to.OrgID)
	if err != nil {
		return false, err
	}
	for _, m := range members {
		ids = append(ids, m.UserID)
	}
	ids = append(ids, extra...)
	az := authz.New(q)
	seen := map[uuid.UUID]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		u, err := q.GetUser(ctx, id)
		if err != nil {
			return false, err
		}
		actor := authz.ActorOf(u)
		if u.DisabledAt.Valid || az.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(from)) {
			continue
		}
		if slices.Contains(extra, id) || az.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(to)) {
			return true, nil
		}
	}
	return false, nil
}
