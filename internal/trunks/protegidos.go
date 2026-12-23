package trunks

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Marcadores protegidos (las «protected tags» de GitHub). El proyecto da patrones de nombre y solo quien mantiene crea, mueve o
// borra los que casan. La regla vive aquí y en ningún otro sitio: la web, la API (y con ella `jh`) y las Versiones pasan por
// CreateMarker, MoveMarker, DeleteMarker, EnsureFixedTag y GuardName; las Versiones llaman a GuardName también antes de cambiar el
// título, las notas o los adjuntos de una ya publicada. Lo que se hace en jig sin pasar por jighub no la ve.

// MaxProtected son los patrones que admite un proyecto.
const MaxProtected = 20

// patternRE es un nombre de marcador en el que además vale `*` (cualquier tramo, también vacío).
var patternRE = regexp.MustCompile(`^[a-z*][a-z0-9._*-]{0,63}$`)

// ParsePatterns limpia la lista que escribió una persona: sin vacíos ni arrobas, en minúsculas, sin repetidos y en orden.
func ParsePatterns(in []string) ([]string, error) {
	out := []string{}
	for _, raw := range in {
		p := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
		if p == "" {
			continue
		}
		if !patternRE.MatchString(p) {
			shown := []rune(p)
			if len(shown) > 70 {
				shown = shown[:70]
			}
			return nil, bad(badPatterns, fmt.Sprintf("«%s» no sirve como patrón: empieza con una letra o *, usa minúsculas, números, . _ - y * (hasta 64 caracteres)", string(shown)))
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
		if len(out) > MaxProtected {
			return nil, bad(badPatterns, fmt.Sprintf("un proyecto admite hasta %d patrones protegidos", MaxProtected))
		}
	}
	slices.Sort(out)
	return out, nil
}

// ProtectedBy devuelve el primer patrón que protege name.
func ProtectedBy(patterns []string, name string) (string, bool) {
	name = strings.ToLower(name)
	for _, p := range patterns {
		if ok, _ := path.Match(p, name); ok { // ParsePatterns no deja `?`, `[` ni `\`: solo `*` es comodín
			return p, true
		}
	}
	return "", false
}

// Protected son los patrones protegidos del proyecto (ninguno si no ha puesto ajustes).
func (s *Service) Protected(ctx context.Context, projectID uuid.UUID) ([]string, error) {
	r, err := s.q.GetTrunkSettings(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.ProtectedMarkers, nil
}

// account es who como actor de autorización, con los límites de su token si la petición vino con uno.
func (s *Service) account(ctx context.Context, who Actor) (authz.Actor, error) {
	if who.ID == nil {
		return authz.Anonymous(), nil
	}
	u, err := s.q.GetUser(ctx, *who.ID)
	if err != nil {
		return authz.Actor{}, err
	}
	return authz.ActorIn(ctx, u), nil
}

// denied devuelve el patrón que le niega name a who, vacío si puede tocarlo: un nombre protegido pide mantener el proyecto
// (`project.settings`; con un token, que además lo lleve). Si los patrones o la cuenta no se pueden leer, devuelve el fallo.
func (s *Service) denied(ctx context.Context, p store.Project, who Actor, name string) (string, authz.Actor, error) {
	patterns, err := s.Protected(ctx, p.ID)
	if err != nil {
		return "", authz.Actor{}, err
	}
	pattern, ok := ProtectedBy(patterns, name)
	if !ok {
		return "", authz.Actor{}, nil
	}
	actor, err := s.account(ctx, who)
	if err != nil {
		return "", authz.Actor{}, err
	}
	// Un fallo al comprobarlo se devuelve como fallo, no como negativa: la publicación programada se quitaría con ella.
	d, err := authz.New(s.q).Decide(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p))
	if err != nil {
		return "", authz.Actor{}, err
	}
	if d.Allowed {
		return "", actor, nil
	}
	return pattern, actor, nil
}

// LockedBy es la pregunta de GuardName sin anotar nada, para que una pantalla no ofrezca lo que se va a negar.
func (s *Service) LockedBy(ctx context.Context, p store.Project, who Actor, name string) (string, error) {
	pattern, _, err := s.denied(ctx, p, who, name)
	return pattern, err
}

// GuardName niega tocar un nombre protegido a quien no mantiene el proyecto, y lo anota en la auditoría. Si no se puede saber, no
// se deja pasar.
func (s *Service) GuardName(ctx context.Context, p store.Project, who Actor, name string) error {
	pattern, actor, err := s.denied(ctx, p, who, name)
	if err != nil || pattern == "" {
		return err
	}
	shown := []rune(name)
	if len(shown) > 64 {
		shown = shown[:64]
	}
	audit.New(s.q).Log(ctx, audit.Event{OrgID: &p.OrgID, Action: audit.MarkerRefused, ResourceKind: "project", ResourceID: p.ID.String(),
		Result: audit.Denied, Detail: map[string]any{"marcador": string(shown), "patron": pattern}}.By(actor))
	return &Error{Code: "Forbidden", Msg: fmt.Sprintf("El nombre @%s está protegido por el patrón «%s»: solo quien mantiene el proyecto lo crea, lo mueve o lo borra, y cambia las notas y los adjuntos de su versión publicada. Con un token, además tiene que llevar project.settings.", string(shown), pattern)}
}

// SaveProtected cambia los patrones protegidos. Quién puede hacerlo (`project.settings`) lo comprueba quien llama. Un agente
// solo puede endurecer la lista: cada patrón que había tiene que seguir cubierto por uno de los nuevos. La regla vale para
// todas las rutas.
func (s *Service) SaveProtected(ctx context.Context, p store.Project, who Actor, in []string) ([]string, error) {
	patterns, err := ParsePatterns(in)
	if err != nil {
		return nil, err
	}
	actor, err := s.account(ctx, who)
	if err != nil {
		return nil, err
	}
	// La escritura solo vale si la lista sigue siendo la que se comprobó; si otro la cambió, se comprueba de nuevo.
	for range 4 {
		before, err := s.Protected(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		if slices.Equal(before, patterns) {
			return patterns, nil
		}
		if actor.Kind == "agent" {
			for _, old := range before {
				// Con `*` como único comodín, un patrón que casa con el texto de otro casa con todo lo que ese protegía.
				if _, covered := ProtectedBy(patterns, old); !covered {
					return nil, &Error{Code: "Forbidden", Msg: fmt.Sprintf("Un agente puede añadir patrones protegidos o ensancharlos, pero no quitar ni estrechar ninguno, y este cambio deja fuera «%s»: eso lo hace una persona que mantenga el proyecto. Pídeselo o envía la lista sin relajar ninguno. No se cambió nada.", old)}
				}
			}
		}
		n, err := s.q.ReplaceProtectedMarkers(ctx, store.ReplaceProtectedMarkersParams{ProjectID: p.ID, Patterns: patterns, Seen: append([]string{}, before...)})
		if err != nil {
			return nil, err
		}
		if n == 0 {
			continue
		}
		audit.New(s.q).Log(ctx, audit.Event{OrgID: &p.OrgID, Action: audit.MarkersProtected, ResourceKind: "project", ResourceID: p.ID.String(),
			Result: audit.OK, Detail: map[string]any{"antes": before, "ahora": patterns}}.By(actor))
		return patterns, nil
	}
	return nil, &Error{Code: "Conflict", Msg: "La lista cambió mientras la guardabas. Vuelve a leerla e inténtalo otra vez: no se cambió nada."}
}
