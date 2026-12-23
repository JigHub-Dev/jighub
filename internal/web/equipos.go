package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Equipos anidados (docs/diseno/equipos-anidados.md): el árbol de la lista, la ficha y el cambio de padre.

// teamTree arma el árbol de equipos; rows viene por nombre y así queda cada rama.
func teamTree(rows []store.ListTeamsRow) []TeamRow {
	kids := map[uuid.UUID][]store.ListTeamsRow{}
	for _, r := range rows {
		parent := uuid.Nil
		if r.ParentTeamID != nil {
			parent = *r.ParentTeamID
		}
		kids[parent] = append(kids[parent], r)
	}
	var build func(parent uuid.UUID, level int) []TeamRow
	build = func(parent uuid.UUID, level int) []TeamRow {
		if level >= accounts.MaxTeamDepth {
			return nil
		}
		var out []TeamRow
		for _, t := range kids[parent] {
			out = append(out, TeamRow{ID: t.ID, Slug: t.Slug, Name: t.Name, Desc: t.Description, Members: int(t.Members), Children: build(t.ID, level+1)})
		}
		return out
	}
	return build(uuid.Nil, 0)
}

// subteams son los subequipos de team a cualquier nivel, en el orden de rows, y cuántos niveles hay por debajo de él.
func subteams(rows []store.ListTeamsRow, team uuid.UUID) (below []store.ListTeamsRow, height int) {
	seen := map[uuid.UUID]bool{team: true}
	level := map[uuid.UUID]bool{team: true}
	for height < accounts.MaxTeamDepth {
		next := map[uuid.UUID]bool{}
		for _, r := range rows {
			if r.ParentTeamID != nil && level[*r.ParentTeamID] && !seen[r.ID] {
				next[r.ID], seen[r.ID] = true, true
				below = append(below, r)
			}
		}
		if len(next) == 0 {
			break
		}
		level, height = next, height+1
	}
	return below, height
}

// parentOptions son los equipos de los que team puede colgar: ni él ni sus subequipos, y sin pasar del tope de niveles.
func parentOptions(rows []store.ListTeamsRow, team uuid.UUID) []store.ListTeamsRow {
	below, height := subteams(rows, team)
	skip := map[uuid.UUID]bool{team: true}
	for _, r := range below {
		skip[r.ID] = true
	}
	parentOf := map[uuid.UUID]*uuid.UUID{}
	for _, r := range rows {
		parentOf[r.ID] = r.ParentTeamID
	}
	var out []store.ListTeamsRow
	for _, r := range rows {
		if skip[r.ID] {
			continue
		}
		above := 0
		for p := parentOf[r.ID]; p != nil && above < accounts.MaxTeamDepth; p = parentOf[*p] {
			above++
		}
		if above+2+height <= accounts.MaxTeamDepth { // sus antepasados, él, team y lo que cuelga de team
			out = append(out, r)
		}
	}
	return out
}

// teamNesting completa la ficha: padre, subequipos, de dónde viene cada acceso y quién llega por un subequipo. De los
// proyectos solo salen los que quien mira puede leer.
func (s *Server) teamNesting(ctx context.Context, c accounts.Caller, vm *TeamVM) error {
	rows, err := s.q.ListTeams(ctx, vm.Team.OrgID)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.ParentTeamID != nil && *r.ParentTeamID == vm.Team.ID {
			vm.Children = append(vm.Children, TeamLink{ID: r.ID, Slug: r.Slug, Name: r.Name})
		}
		if vm.Team.ParentTeamID != nil && r.ID == *vm.Team.ParentTeamID {
			vm.Parent = &TeamLink{ID: r.ID, Slug: r.Slug, Name: r.Name}
		}
	}
	for _, r := range parentOptions(rows, vm.Team.ID) {
		vm.Options = append(vm.Options, TeamLink{ID: r.ID, Slug: r.Slug, Name: r.Name})
	}
	if vm.Access, err = s.teamAccess(ctx, c, vm.Team.ID); err != nil {
		return err
	}
	fed, err := s.q.ListProviderFedTeams(ctx, vm.Team.ID)
	if err != nil {
		return err
	}
	selfFed := false
	for _, t := range fed {
		vm.Fed = append(vm.Fed, t.Name)
		selfFed = selfFed || t.ID == vm.Team.ID
	}
	if len(fed) > 0 {
		for _, o := range vm.Options {
			access, err := s.teamAccess(ctx, c, o.ID)
			if err != nil {
				return err
			}
			vm.Choices = append(vm.Choices, TeamChoice{Name: o.Name, Access: access})
		}
	}
	if vm.Parent != nil && !selfFed {
		tokens, err := s.q.CountActiveScimTokens(ctx, vm.Team.OrgID)
		if err != nil {
			return err
		}
		vm.CanAllow = tokens > 0
	}
	vm.ViaSubteams, err = s.q.ListSubteamMembers(ctx, vm.Team.ID)
	return err
}

// teamAccess son los proyectos a los que llega un equipo, propios y heredados, entre los que quien mira puede leer.
func (s *Server) teamAccess(ctx context.Context, c accounts.Caller, team uuid.UUID) ([]TeamAccessRow, error) {
	access, err := s.q.ListTeamAccess(ctx, team)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(access))
	for _, a := range access {
		ids = append(ids, a.ProjectID)
	}
	projects, err := s.authz.ReadableAmong(ctx, c.Actor, ids)
	if err != nil {
		return nil, err
	}
	visible := map[uuid.UUID]bool{}
	for _, p := range projects {
		visible[p.ID] = true
	}
	var out []TeamAccessRow
	for _, a := range access {
		if !visible[a.ProjectID] {
			continue
		}
		row := TeamAccessRow{Slug: a.ProjectSlug, Name: a.ProjectName, Role: authz.Role(a.Role)}
		if !a.Direct {
			row.From = &TeamLink{Slug: a.FromSlug, Name: a.FromName}
		}
		out = append(out, row)
	}
	return out, nil
}

// accessLine dice en una frase a qué se llega: «proyecto (rol), …».
func accessLine(rows []TeamAccessRow) string {
	if len(rows) == 0 {
		return "Ningún proyecto hoy."
	}
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = r.Name + " (" + r.Role.Label() + ")"
	}
	return strings.Join(parts, ", ") + "."
}

func (s *Server) orgTeamProvider(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.accounts.AllowProviderFill(r.Context(), c, org, t.ID)
	s.finish(w, r, "/orgs/"+org.Slug+"/equipos/"+t.Slug, err, "El proveedor de identidad ya puede llenar este equipo.")
}

// teamDeleteWarning es lo que pregunta el botón de borrar.
func teamDeleteWarning(vm *TeamVM) string {
	msg := "Se borra el equipo y los accesos que daba a proyectos."
	if len(vm.Children) > 0 {
		var names []string
		for _, c := range vm.Children {
			names = append(names, c.Name)
		}
		msg += " Sus subequipos (" + strings.Join(names, ", ") + ") quedan sin padre y pierden lo que heredaban de él."
	}
	return msg + " ¿Borrarlo?"
}

func (s *Server) orgTeamEdit(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	name, desc := formVal(r, "nombre"), formVal(r, "descripcion")
	err := s.accounts.EditTeam(r.Context(), c, org, t.ID, &name, &desc)
	s.finish(w, r, "/orgs/"+org.Slug+"/equipos/"+t.Slug, err, "Equipo guardado.")
}

func (s *Server) orgTeamParent(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	to := "/orgs/" + org.Slug + "/equipos/" + t.Slug
	var parent *uuid.UUID
	msg := "Equipo padre quitado."
	if v := formVal(r, "padre"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			s.finish(w, r, to, &accounts.Error{Kind: accounts.KindInvalid, Msg: "Elige un equipo padre."}, "")
			return
		}
		parent, msg = &id, "Equipo padre guardado."
	}
	err := s.accounts.SetTeamParent(r.Context(), c, org, t.ID, parent)
	if err == nil && parent != nil {
		members, _ := s.q.ListTeamReachMembers(r.Context(), t.ID) // es un aviso: el cambio ya está hecho
		var ids []uuid.UUID
		for _, m := range members {
			ids = append(ids, m.ID)
		}
		msg += s.tokensInherit(r.Context(), nil, ids...)
	}
	s.finish(w, r, to, err, msg)
}

// orgTeamReviewRule guarda el reparto de revisiones del equipo (accounts.SetTeamReviewRule decide quién puede).
func (s *Server) orgTeamReviewRule(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	count, _ := strconv.Atoi(formVal(r, "cuantos"))
	err := s.accounts.SetTeamReviewRule(r.Context(), c, org, t.ID, formVal(r, "reparto"), count)
	s.finish(w, r, "/orgs/"+org.Slug+"/equipos/"+t.Slug, err, "Reparto de revisiones guardado.")
}
