package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// Autocompletar `@` y `#` en las cajas de texto (docs/diseno/AUTOCOMPLETAR.md; web/src/js/autocompletar.js). Solo se sugiere
// lo que quien escribe ya puede ver y lo que tendría efecto al mencionarlo. Nunca recorre las cuentas de la instalación: parte
// de la conversación, los roles del proyecto, la organización y el tronco.

const (
	mentionMax       = 8   // sugerencias por respuesta
	mentionRows      = 40  // candidatos que se miran por origen antes de filtrar por permisos y bloqueos
	mentionText      = 80  // caracteres de lo escrito que se usan: `organización/equipo`
	mentionTeamSlots = 3   // huecos que los equipos le quitan a lo demás cuando ya se ha escrito algo
	mentionPerMinute = 120 // peticiones por cuenta
)

const mentionTries = "búsquedas de sugerencias"

// Suggestion es una opción de la lista. V es lo que se inserta.
type Suggestion struct {
	V string `json:"v"`
	D string `json:"d,omitempty"` // nombre de la persona o título del issue
	K string `json:"k,omitempty"` // nota corta: «participa», «agente», «propuesta, cerrada»…
}

// mentionName son los nombres que md.Tokens lee como mención (internal/md/refs.go).
var mentionName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,37}[a-z0-9]$`)

func mentionable(name string) bool {
	return mentionName.MatchString(name) && name != "verde" && name != "verde-completo"
}

func (s *Server) autocomplete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, up *store.User) {
	r.Header.Set("Accept", "application/json") // los rechazos, en JSON y sin redirigir
	// Quien no puede escribir aquí (sin sesión, sin permiso, bloqueado o frenado por un límite de interacción) no recibe nada.
	r, ok := s.mayWrite(w, r, ref, up, authz.ProjectComment)
	if !ok {
		return
	}
	if key := up.ID.String(); !s.mentionLimit.allow(key) {
		s.writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": overRate(w, r, s.mentionLimit, key, mentionTries)})
		return
	}
	v := r.URL.Query()
	raw := []rune(strings.TrimSpace(v.Get("q")))
	text := vcomunidad.Fold(string(raw[:min(len(raw), mentionText)]))
	var (
		out []Suggestion
		err error
	)
	switch v.Get("s") {
	case "@":
		out, err = s.suggestPeople(r.Context(), ref, *up, v.Get("de"), v.Get("n"), text)
	case "#":
		out, err = s.suggestItems(r.Context(), ref, up, v.Get("p"), text)
	default:
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.ComunidadPortalSugerirSinQue.T(r.Context())})
		return
	}
	if err != nil {
		slog.WarnContext(r.Context(), "autocompletar", "proyecto", ref.Project.Slug, "error", err)
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": textos.ComunidadPortalSugerirFallo.T(r.Context())})
		return
	}
	if out == nil {
		out = []Suggestion{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"s": out})
}

// mentionSubject dice si de ese sujeto se pueden contar los participantes. Lo que se ve con el proyecto se ve entero, salvo una
// discusión oculta, que solo ve quien modera.
func (s *Server) mentionSubject(ctx context.Context, ref vbase.ProjectRef, u store.User, kind, key string) bool {
	n, err := strconv.ParseInt(key, 10, 32)
	if err != nil || n < 1 {
		return false
	}
	if subjectOff(ref, kind) {
		return false
	}
	switch kind {
	case "issue", "proposal", "land":
		return true
	case "discussion":
		d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: ref.Project.ID, Number: int32(n)})
		return err == nil && (!d.Hidden || s.canModerate(ctx, &u, ref))
	}
	return false
}

type mentionCandidate struct {
	user   store.User
	note   string
	listed bool // sale de una lista de miembros: un agente sin perfil visible no se enseña
}

// suggestTeams: los equipos de la organización, solo para quien es miembro de ella, que es quien los ve y quien avisa al
// nombrarlos (conv.mentionTeams). Se buscan por `organización/equipo` o por el nombre del equipo.
func (s *Server) suggestTeams(ctx context.Context, ref vbase.ProjectRef, me store.User, text string) ([]Suggestion, error) {
	org := ref.Org.Slug
	if !mentionable(org) {
		return nil, nil
	}
	// Ni la administración de la instalación ni una sesión que hoy no alcanza la organización: hace falta las dos cosas.
	role, err := s.authz.OrgRole(ctx, authz.ActorOf(me), ref.Org.ID)
	if err != nil || role == authz.RoleNone {
		return nil, err
	}
	if _, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: ref.Org.ID, UserID: me.ID}); errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	term := text
	if head, tail, slash := strings.Cut(text, "/"); slash {
		if head != org {
			return nil, nil
		}
		term = tail
	} else if len(text) >= 2 && strings.HasPrefix(org, text) {
		term = "" // está escribiendo el nombre de la organización
	}
	esc := likeEscaper.Replace(term)
	teams, err := s.q.MentionTeams(ctx, store.MentionTeamsParams{OrgID: ref.Org.ID, Pattern: "%" + esc + "%", Prefix: esc + "%",
		MaxRows: mentionMax})
	if err != nil {
		return nil, err
	}
	var out []Suggestion
	for _, t := range teams {
		if strings.HasSuffix(t.Slug, "-") { // internal/md no lee el guion final
			continue
		}
		out = append(out, Suggestion{V: "@" + org + "/" + t.Slug, D: t.Name, K: textos.ComunidadPortalSugerirEquipo.T(ctx)})
	}
	return out, nil
}

// suggestPeople: primero quien está en la conversación, después quien tiene rol en el proyecto o está en la organización (solo
// para quien es miembro) y los agentes que han entrado cambios, y al final los equipos.
func (s *Server) suggestPeople(ctx context.Context, ref vbase.ProjectRef, me store.User, kind, key, text string) ([]Suggestion, error) {
	actor := authz.ActorOf(me)
	esc := likeEscaper.Replace(text)
	contains, prefix := "%"+esc+"%", esc+"%"
	var cands []mentionCandidate
	seen := map[uuid.UUID]bool{me.ID: true}
	add := func(users []store.User, note string, listed bool) {
		for _, u := range users {
			if seen[u.ID] || u.DisabledAt.Valid || !mentionable(u.Handle) {
				continue
			}
			seen[u.ID] = true
			c := mentionCandidate{user: u, note: note, listed: listed}
			if c.note == "" && u.Kind == "agent" {
				c.note = textos.ComunidadPortalSugerirAgente.T(ctx)
			}
			cands = append(cands, c)
		}
	}
	if s.mentionSubject(ctx, ref, me, kind, key) {
		users, err := s.q.MentionParticipants(ctx, store.MentionParticipantsParams{ProjectID: ref.Project.ID, SubjectKind: kind,
			SubjectKey: key, Pattern: contains, Prefix: prefix, MaxRows: mentionRows})
		if err != nil {
			return nil, err
		}
		add(users, textos.ComunidadPortalSugerirParticipa.T(ctx), false)
	}
	if s.authz.Member(ctx, actor, authz.ProjectRes(ref.Project)) {
		role, err := s.authz.OrgRole(ctx, actor, ref.Org.ID)
		if err != nil {
			return nil, err
		}
		users, err := s.q.MentionMembers(ctx, store.MentionMembersParams{ProjectID: ref.Project.ID, OrgID: ref.Org.ID,
			WithOrg: role != authz.RoleNone, Pattern: contains, Prefix: prefix, MaxRows: mentionRows})
		if err != nil {
			return nil, err
		}
		add(users, "", true)
	}
	agents, err := s.q.MentionAgents(ctx, store.MentionAgentsParams{ProjectID: ref.Project.ID, Pattern: contains, MaxRows: mentionRows})
	if err != nil {
		return nil, err
	}
	agents = slices.DeleteFunc(agents, func(a string) bool { return !mentionable(a) })
	// Un agente del tronco que además tiene cuenta recibe el aviso como cuenta: valen sus permisos y sus bloqueos.
	account := map[string]bool{}
	if len(agents) > 0 {
		users, err := s.q.UsersByHandles(ctx, agents)
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			account[u.Handle] = true
		}
		add(users, "", false)
	}

	// Bloqueos: ni quien bloqueó a esta persona (no le llegaría) ni a quien ella bloqueó.
	users := make([]store.User, len(cands))
	for i, c := range cands {
		users[i] = c.user
	}
	silenced, err := notify.Silenced(ctx, s.q, me.ID, users)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListUserBlocks(ctx, community.Root(me))
	if err != nil {
		return nil, err
	}
	blocked := map[uuid.UUID]bool{}
	for _, b := range rows {
		blocked[b.ID] = true
	}

	teams, err := s.suggestTeams(ctx, ref, me, text)
	if err != nil {
		return nil, err
	}
	// Con la marca sola los equipos solo ocupan lo que sobre; con algo escrito tienen su sitio.
	people := mentionMax
	if text != "" {
		people -= min(len(teams), mentionTeamSlots)
	}

	var out []Suggestion
	for _, c := range cands {
		if len(out) == people {
			break
		}
		u := c.user
		// Sin lectura del proyecto, la mención no avisa (conv.afterWrite).
		if silenced[u.ID] || blocked[u.ID] || blocked[community.Root(u)] || s.conv.CanUserRead == nil || !s.conv.CanUserRead(ctx, u.ID, ref.Project.ID) {
			continue
		}
		visible := s.com.CanSeeProfile(ctx, actor, u)
		if c.listed && u.Kind == "agent" && !visible {
			continue
		}
		sg := Suggestion{V: "@" + u.Handle, K: c.note}
		if visible && !u.DisabledAt.Valid {
			// Quien está bloqueado ya se saltó arriba. El estado avisa antes de mencionar a quien no está.
			if st, err := s.com.StatusOf(ctx, u.ID); err != nil {
				return nil, err
			} else if short := st.ShortIn(ctx); short != "" {
				if sg.K != "" {
					sg.K += " · "
				}
				sg.K += short
			}
		}
		if visible && u.DisplayName != u.Handle {
			sg.D = u.DisplayName
		}
		out = append(out, sg)
	}
	for _, a := range agents {
		if len(out) == people {
			break
		}
		if a != me.Handle && !account[a] {
			out = append(out, Suggestion{V: "@" + a, K: textos.ComunidadPortalSugerirAgente.T(ctx)})
		}
	}
	return append(out, teams[:min(len(teams), mentionMax-len(out))]...), nil
}

// suggestItems: issues y propuestas de este proyecto o, con `otro#`, de otro de la misma organización que se pueda leer.
func (s *Server) suggestItems(ctx context.Context, ref vbase.ProjectRef, up *store.User, other, text string) ([]Suggestion, error) {
	p, qualifier := ref.Project, ""
	if other != "" && other != ref.Project.Slug {
		row, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: ref.Org.ID, Slug: other})
		if err != nil || !s.canView(ctx, row, up) {
			return nil, nil // uno que no se puede leer responde como uno que no existe
		}
		p, qualifier = row, row.Slug
	}
	esc := likeEscaper.Replace(text)
	number := ""
	if _, err := strconv.ParseUint(text, 10, 31); err == nil {
		number = text + "%"
	}
	var issues []store.MentionIssuesRow
	var err error
	if !p.IssuesOff {
		if issues, err = s.q.MentionIssues(ctx, store.MentionIssuesParams{ProjectID: p.ID, Pattern: "%" + esc + "%", NumberPrefix: number,
			Exact: text, MaxRows: mentionMax}); err != nil {
			return nil, err
		}
	}
	proposals, err := s.q.MentionProposals(ctx, store.MentionProposalsParams{ProjectID: p.ID, Pattern: "%" + esc + "%", NumberPrefix: number,
		Exact: text, MaxRows: mentionMax})
	if err != nil {
		return nil, err
	}
	type item struct {
		number       int32
		Title, Label string `json:"-"`
		open         bool
	}
	var items []item
	for _, i := range issues {
		label := textos.ComunidadPortalSugerirIssue.T(ctx)
		if i.State != "open" {
			label = textos.ComunidadPortalSugerirIssueCerrado.T(ctx)
		}
		items = append(items, item{i.Number, i.Title, label, i.State == "open"})
	}
	for _, x := range proposals {
		label := textos.ComunidadPortalSugerirPropuesta.T(ctx)
		switch x.State {
		case "merged":
			label = textos.ComunidadPortalSugerirPropuestaUnida.T(ctx)
		case "closed":
			label = textos.ComunidadPortalSugerirPropuestaCerrada.T(ctx)
		}
		items = append(items, item{x.Number, x.Title, label, x.State == "open"})
	}
	rank := func(i item) int {
		switch {
		case strconv.Itoa(int(i.number)) == text:
			return 0
		case i.open:
			return 1
		}
		return 2
	}
	slices.SortFunc(items, func(a, b item) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return int(b.number - a.number)
	})
	var out []Suggestion
	for _, i := range items[:min(len(items), mentionMax)] {
		out = append(out, Suggestion{V: qualifier + "#" + strconv.Itoa(int(i.number)), D: i.Title, K: i.Label})
	}
	return out, nil
}
