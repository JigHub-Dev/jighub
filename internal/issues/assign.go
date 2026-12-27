package issues

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/nombres"
	"jighub/internal/store"
)

// Candidate es alguien a quien se puede asignar un issue.
type Candidate struct {
	Name        string
	DisplayName string
	Kind        string // person | agent
	Account     bool   // tiene cuenta en jighub (los agentes sin cuenta solo se conocen por sus lands)
}

// Candidates lista a quien se puede asignar: miembros de la organización, agentes con responsable de la organización y
// agentes que ya entraron cambios en el proyecto.
func (s *Service) Candidates(ctx context.Context, p conv.Project) ([]Candidate, error) {
	var us []store.AssignableUsersRow
	var names []string
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { us, err = s.q.AssignableUsers(ctx, p.OrgID); return err },
		func(ctx context.Context) (err error) { names, err = s.q.KnownAgentNames(ctx, p.ID); return err },
	); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []Candidate
	for _, u := range us {
		k := "person"
		if u.Kind == "agent" {
			k = "agent"
		}
		out = append(out, Candidate{Name: u.Handle, DisplayName: u.DisplayName, Kind: k, Account: true})
		seen[strings.ToLower(u.Handle)] = true
	}
	for _, n := range names {
		// jig y jigd firman las importaciones y las reversiones del servidor: no son agentes a los que asignar trabajo.
		if n != "" && n != "jig" && n != "jigd" && !seen[strings.ToLower(n)] {
			out = append(out, Candidate{Name: n, Kind: "agent"})
		}
	}
	return out, nil
}

// resolveAssignee dice qué es `name`: una cuenta (persona o agente) o un agente conocido solo por sus lands.
func (s *Service) resolveAssignee(ctx context.Context, p conv.Project, name string) (Assignee, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	if name == "" {
		return Assignee{}, ErrAssignee
	}
	u, err := s.assigneeUser(ctx, name)
	if err == nil {
		id := u.ID
		if ok, err := s.involved(ctx, p, u); err != nil {
			return Assignee{}, err
		} else if !ok {
			return Assignee{}, errOutsider
		}
		k := "person"
		if u.Kind == "agent" {
			k = "agent"
		}
		return Assignee{Name: u.Handle, Kind: k, UserID: &id}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Assignee{}, err
	}
	known, err := s.q.KnownAgents(ctx, store.KnownAgentsParams{ProjectID: p.ID, Column2: []string{name}})
	if err != nil {
		return Assignee{}, err
	}
	if len(known) > 0 {
		return Assignee{Name: known[0], Kind: "agent"}, nil
	}
	return Assignee{}, ErrAssignee
}

// assigneeUser es la cuenta que se llama name o que se llamaba así, si no está desactivada.
func (s *Service) assigneeUser(ctx context.Context, name string) (store.User, error) {
	u, err := s.q.AssigneeUser(ctx, name)
	if !errors.Is(err, pgx.ErrNoRows) {
		return u, err
	}
	u, err = s.q.GetUserByFormerHandle(ctx, strings.ToLower(name))
	if err == nil && u.DisabledAt.Valid {
		return store.User{}, pgx.ErrNoRows
	}
	return u, err
}

// CurrentAssignees pone a cada responsable de la plantilla (un fichero del proyecto) el nombre que su cuenta tiene hoy.
func (s *Service) CurrentAssignees(ctx context.Context, t Template) Template {
	now := make([]string, len(t.Assignees))
	for i, a := range t.Assignees {
		now[i] = a
		if u, err := s.assigneeUser(ctx, strings.TrimPrefix(a, "@")); err == nil {
			now[i] = u.Handle
		}
	}
	t.Assignees = now
	return t
}

// errOutsider es una cuenta que existe pero no tiene que ver con el proyecto: asignarla le mandaría avisos que no pidió.
var errOutsider = fmt.Errorf("%w", ErrAssignee)

// involved dice si la cuenta tiene acceso al proyecto (un rol, o está en la organización) o participa en él. Un agente vale
// además si vale quien responde por él. La regla vale para la web, la API, el MCP y lo importado.
func (s *Service) involved(ctx context.Context, p conv.Project, u store.User) (bool, error) {
	if s.conv.Member == nil || s.conv.Member(ctx, u.ID, p.ID) {
		return true, nil
	}
	// El rol se mira también aquí: Member niega a un colaborador cuando su organización exige SSO y se pregunta sin su sesión.
	roles, err := s.q.RolesOfUserOnProject(ctx, store.RolesOfUserOnProjectParams{ProjectID: p.ID, UserID: &u.ID})
	if err != nil || len(roles) > 0 {
		return len(roles) > 0, err
	}
	us, err := s.q.AssignableUsers(ctx, p.OrgID)
	if err != nil {
		return false, err
	}
	for _, x := range us {
		if x.ID == u.ID {
			return true, nil
		}
	}
	ok, err := s.q.HasWrittenInProject(ctx, store.HasWrittenInProjectParams{ProjectID: p.ID, UserID: u.ID})
	if err != nil || ok || u.Kind != "agent" || u.ResponsibleUserID == nil {
		return ok, err
	}
	owner, err := s.q.GetUser(ctx, *u.ResponsibleUserID)
	if err != nil || owner.Kind == "agent" {
		return false, err
	}
	return s.involved(ctx, p, owner)
}

// CheckAssignees dice si todos esos nombres se pueden asignar. Se pregunta antes de abrir un issue: Create asigna después de
// crearlo, y un nombre que no vale dejaría el issue abierto detrás de un error (quien reintenta abre otro).
func (s *Service) CheckAssignees(ctx context.Context, p conv.Project, names []string) error {
	for _, n := range names {
		if _, err := s.resolveAssignee(ctx, p, n); err != nil {
			return err
		}
	}
	return nil
}

// Assign asigna el issue a una persona o a un agente. Una persona recibe un aviso; un agente, por su nombre, y su
// responsable queda a la vista en la ficha del agente (no se le avisa: lo que espera a una persona es otra cosa).
func (s *Service) Assign(ctx context.Context, p conv.Project, number int, actor conv.Actor, name string) error {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	a, err := s.resolveAssignee(ctx, p, name)
	if err != nil {
		return err
	}
	return s.assign(ctx, p, i, actor, a)
}

var agentName = nombres.Nueva(`^[\p{L}0-9][\p{L}0-9._/-]*$`, 64)

// AssignAgent asigna el issue a un agente por el nombre que pondrá en JIG_AGENT, aunque todavía no haya entrado nada en el
// proyecto ni tenga cuenta (jig no registra agentes: el nombre lo elige quien lo arranca). Si el nombre ya es de una cuenta o
// de un agente conocido, vale lo que es.
func (s *Service) AssignAgent(ctx context.Context, p conv.Project, number int, actor conv.Actor, name string) error {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	a, err := s.resolveAssignee(ctx, p, name)
	if errors.Is(err, ErrAssignee) && !errors.Is(err, errOutsider) { // una cuenta ajena no se asigna como «agente»
		if !agentName.MatchString(name) {
			return ErrAgentName
		}
		a, err = Assignee{Name: name, Kind: "agent"}, nil
	}
	if err != nil {
		return err
	}
	return s.assign(ctx, p, i, actor, a)
}

func (s *Service) assign(ctx context.Context, p conv.Project, i Issue, actor conv.Actor, a Assignee) error {
	number := i.Number
	n, err := s.q.AssignIssue(ctx, store.AssignIssueParams{IssueID: i.ID, Name: a.Name, Kind: a.Kind, UserID: a.UserID, AssignedBy: actor.Name})
	if err != nil || n == 0 {
		return err
	}
	if err := s.q.TouchIssue(ctx, store.TouchIssueParams{ProjectID: p.ID, Number: int32(number)}); err != nil {
		return err
	}
	sub := Subject(p, number)
	if err := s.conv.RecordEvent(ctx, sub, actor, "assigned", map[string]any{"who": a.Name, "kind": a.Kind}); err != nil {
		return err
	}
	if a.UserID != nil {
		if err := s.conv.AutoSubscribe(ctx, sub, *a.UserID, conv.ReasonAssigned); err != nil {
			return err
		}
	}
	switch {
	case a.Kind == "person" && a.UserID != nil && !(actor.UserID != nil && *actor.UserID == *a.UserID):
		return s.conv.Notify(ctx, sub, a.UserID, "", "assigned", actor, i.Title)
	case a.Kind == "agent":
		return s.conv.Notify(ctx, sub, nil, a.Name, "assigned", actor, i.Title)
	}
	return nil
}

// Unassign quita a alguien del issue.
func (s *Service) Unassign(ctx context.Context, p conv.Project, number int, actor conv.Actor, name string) error {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	n, err := s.q.UnassignIssue(ctx, store.UnassignIssueParams{IssueID: i.ID, Lower: name})
	if err != nil || n == 0 {
		return err
	}
	if err := s.q.TouchIssue(ctx, store.TouchIssueParams{ProjectID: p.ID, Number: int32(number)}); err != nil {
		return err
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, "unassigned", map[string]any{"who": name})
}

// AssigneesOf devuelve los asignados de varios issues (para listas y tablero).
func (s *Service) assigneesOf(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]Assignee, error) {
	out := map[uuid.UUID][]Assignee{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.q.ListAssigneesForIssues(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, a := range rows {
		out[a.IssueID] = append(out[a.IssueID], Assignee{Name: a.Name, Kind: a.Kind, UserID: a.UserID})
	}
	return out, nil
}
