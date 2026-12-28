package approvals

// La única excepción a «lo aprueba otra persona»: quien sugirió parte de un cambio puede aprobarlo si está solo: no hay ninguna
// otra persona que pueda ni otra ya lo aprobó sin que falte nada. Se decide solo aquí, al aprobar: el visto bueno de una propuesta (proposals) y la zona que retiene su unión (Decide).
//
// Es de la persona actuando ella, con su sesión web: ni un token suyo ni un agente. Levanta solo el bloqueo por haber sugerido o
// editado una sugerencia (proposals.suggest_only): el autor, quien responde por el agente autor, quien subió una versión o puso algo
// de otra forma y quien no tiene permiso siguen sin poder.

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// SuggesterException dice en qué queda la excepción para quien quiere aprobar.
type SuggesterException struct {
	Suggested bool         // lo único que se lo impide es haber sugerido
	Allowed   bool         // y puede aprobar por la excepción
	NeedsWeb  bool         // podría, pero vino con un token: lo hace en la web
	Covered   bool         // no hace falta: otra persona ya dio el suyo y no falta ninguno
	Others    []store.User // quienes pueden aprobar sin excepción; con alguno, no la hay
}

// Why dice por qué todavía no puede quien solo sugirió. Los nombres de quienes pueden solo se dicen a quien ve a los miembros
// de la organización, y solo los de sus miembros. Nil si no hay nada que explicar.
func (s *Service) Why(ctx context.Context, p store.Project, x SuggesterException, seesMembers bool) (func(context.Context) string, error) {
	switch {
	case !x.Suggested || x.Allowed:
		return nil, nil
	case x.Covered:
		return textos.RevisionTroncoSugirioNoHaceFalta.T, nil
	case x.NeedsWeb:
		return textos.RevisionTroncoSugirioSoloWeb.T, nil
	}
	var names []string
	if seesMembers {
		members, err := s.Q.ListOrgMemberIDs(ctx, p.OrgID)
		if err != nil {
			return nil, err
		}
		for _, u := range x.Others {
			if slices.ContainsFunc(members, func(m store.ListOrgMemberIDsRow) bool { return m.UserID == u.ID }) {
				names = append(names, "@"+u.Handle)
			}
		}
	}
	if len(names) == 0 {
		return textos.RevisionTroncoSugirioHayAlguien.T, nil
	}
	slices.Sort(names)
	list := strings.Join(names[:min(len(names), 5)], ", ")
	return func(ctx context.Context) string { return textos.RevisionTroncoSugirioHayOtros.T(ctx, list) }, nil
}

// Forgiving es la misma regla sin contar lo que la persona puso solo sugiriendo. Solo para mirar un visto bueno ya dado por la
// excepción: quién puede darlo lo dice BySuggestion.
func (s *Service) Forgiving() *Service {
	f := *s
	f.forgive = true
	return &f
}

// SuggesterRule es lo que cambia según qué se aprueba.
type SuggesterRule struct {
	// PutIn dice si actor puso algo en lo que se aprueba, mirado con la regla r.
	PutIn func(ctx context.Context, r *Service, actor authz.Actor) (bool, error)
	// Can dice si la persona tiene permiso de darlo, aparte de si puso algo.
	Can func(ctx context.Context, u store.User) (bool, error)
	// Done dice si la persona ya tiene dado el suyo y hoy vale: no puede dar otro. Nil donde basta con uno (la zona).
	Done func(ctx context.Context, u store.User) (bool, error)
	// Covered dice si otra persona distinta de actor ya dio el suyo y no falta ninguno. Nil donde nadie más puede haberlo dado
	// antes (una zona retenida espera justo su decisión).
	Covered func(ctx context.Context, actor uuid.UUID) (bool, error)
}

// BySuggestion aplica la excepción a actor.
func (s *Service) BySuggestion(ctx context.Context, p store.Project, actor authz.Actor, rule SuggesterRule) (SuggesterException, error) {
	var out SuggesterException
	if actor.IsAnonymous() || !actor.IsHuman() || actor.Disabled {
		return out, nil
	}
	me, err := s.Q.GetUser(ctx, actor.ID)
	if err != nil {
		return out, err
	}
	if can, err := rule.Can(ctx, me); err != nil || !can {
		return out, err
	}
	if put, err := rule.PutIn(ctx, s, actor); err != nil || !put {
		return out, err
	}
	if still, err := rule.PutIn(ctx, s.Forgiving(), actor); err != nil || still {
		return out, err
	}
	out.Suggested = true
	if rule.Covered != nil {
		if out.Covered, err = rule.Covered(ctx, actor.ID); err != nil || out.Covered {
			return out, err
		}
	}
	if out.Others, err = s.othersWhoCan(ctx, p, actor, rule); err != nil {
		return SuggesterException{}, err // ante la duda, no
	}
	if len(out.Others) == 0 {
		out.NeedsWeb = actor.Token != nil
		out.Allowed = !out.NeedsWeb
	}
	return out, nil
}

// othersWhoCan son las demás personas activas que pueden aprobarlo sin excepción. Quien solo está impedido por haber sugerido no
// está: si no, dos que sugirieron se impedirían entre sí. Tampoco quien ya tiene dado el suyo.
func (s *Service) othersWhoCan(ctx context.Context, p store.Project, actor authz.Actor, rule SuggesterRule) ([]store.User, error) {
	people, err := notify.Reachable(ctx, s.Q, p)
	if err != nil {
		return nil, err
	}
	admins, err := s.Q.ListActiveInstanceAdmins(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range admins {
		if slices.ContainsFunc(people, func(u store.User) bool { return u.ID == id }) {
			continue
		}
		u, err := s.Q.GetUser(ctx, id)
		if err != nil {
			return nil, err
		}
		people = append(people, u)
	}
	var out []store.User
	for _, u := range people {
		other := authz.ActorOf(u)
		if u.ID == actor.ID || !other.IsHuman() { // a la cuenta suspendida se lo niega Can (authz)
			continue
		}
		can, err := rule.Can(ctx, u)
		if err != nil {
			return nil, err
		}
		if !can {
			continue
		}
		put, err := rule.PutIn(ctx, s, other)
		if err != nil {
			return nil, err
		}
		if put {
			continue
		}
		if rule.Done != nil {
			done, err := rule.Done(ctx, u)
			if err != nil {
				return nil, err
			}
			if done {
				continue
			}
		}
		out = append(out, u)
	}
	return out, nil
}

// ZoneException es la excepción para la zona que retiene a: PutIn es Standing.Own y el permiso, el de aprobar en el proyecto.
// Solo en principal, que es donde hay propuestas.
func (s *Service) ZoneException(ctx context.Context, p store.Project, actor authz.Actor, a jigd.Approval) (SuggesterException, error) {
	if jigd.TrunkOf(ctx) != "" || s.Authz == nil {
		return SuggesterException{}, nil
	}
	return s.BySuggestion(ctx, p, actor, SuggesterRule{
		PutIn: func(ctx context.Context, r *Service, who authz.Actor) (bool, error) {
			st, err := r.Standing(ctx, p, who, a)
			return st.Own, err
		},
		Can: func(ctx context.Context, u store.User) (bool, error) {
			// Sin la sesión ni el origen de la petición en curso, que son de quien decide o mira.
			return s.Authz.Can(authz.WithoutSession(authz.WithoutOrigin(ctx)), authz.ActorOf(u), authz.ProjectApprove, authz.ProjectRes(p)), nil
		},
	})
}

// addRow anota lo de una fila de ListProposalContributors. Al perdonar, deja fuera lo que actor, en persona, puso solo sugiriendo
// o editando sugerencias: nunca lo de un agente suyo, que se anota con otro nombre.
func (s *Service) addRow(ctx context.Context, actor authz.Actor, names map[string]bool, r store.ListProposalContributorsRow) {
	contributors, note := r.Contributors, r.Note
	if s.forgive {
		mine := func(name string) bool {
			return slices.Contains(r.SuggestOnly, name) && !strings.HasPrefix(name, "user:") && isNamed(ctx, s.Q, name, actor)
		}
		contributors = slices.DeleteFunc(slices.Clone(contributors), mine)
		if suggested := SuggestedBy(note); suggested != "" && mine(suggested) {
			note = ""
		}
	}
	addProposal(names, r.ByName, note, contributors)
}
