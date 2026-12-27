package web

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// inboxBeatDefault es cada cuánto late el flujo de la bandeja y mira si hay avisos nuevos de proyectos que no escucha.
const inboxBeatDefault = 25 * time.Second

// inboxSSE es el flujo de «Avisos»: la bandeja es de una persona y reúne varios proyectos, así que escucha el Bus de cada
// uno de los suyos (inboxProjects, los que hay al abrir el flujo) y lo junta en un solo `EventSource`. Un aviso o una mención de
// cualquier otro proyecto se ve en el latido (inboxMark). Solo manda señales de estado (`event: estado`, tipo y @N, sin id ni
// títulos): no hay historia que reenviar, al reconectar la página vuelve a pedir la bandeja entera.
func (s *Server) inboxSSE(w http.ResponseWriter, r *http.Request, u store.User) {
	if s.vivo.bus == nil {
		http.Error(w, textos.EnjambreAgentesVivoSinConectar.T(r.Context()), http.StatusServiceUnavailable)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, textos.EnjambreAgentesVivoSinEventos.T(r.Context()), http.StatusInternalServerError)
		return
	}
	release, ok := s.streamSlot(w, r)
	if !ok {
		return
	}
	defer release()
	ctx, fin := s.liveContext(r.Context())
	defer fin()
	ids := s.inboxProjects(ctx, u)
	mark := s.inboxMark(ctx, u.ID)
	every := s.vivo.inboxBeat
	if every == 0 {
		every = inboxBeatDefault
	}
	cases := []reflect.SelectCase{{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(ctx.Done())}}
	beat := time.NewTicker(every)
	defer beat.Stop()
	cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(beat.C)})
	var views []*liveView // uno por cada caso de proyecto, en el mismo orden
	visible, _ := s.authz.VisibleAmong(ctx, actorOf(&u), ids)
	byID := map[uuid.UUID]store.Project{}
	for _, p := range visible {
		byID[p.ID] = p
	}
	for _, id := range ids {
		ch, cancel := s.vivo.bus.Subscribe(id)
		defer cancel()
		cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(ch)})
		views = append(views, s.liveView(r, byID[id]))
	}
	// Los proyectos que siguen siendo de su bandeja: quien sale de uno deja de recibir sus señales aunque sea público.
	mine := map[uuid.UUID]bool{}
	for _, id := range ids {
		mine[id] = true
	}
	sseHeaders(w)
	fmt.Fprint(w, "retry: 3000\n\n")
	fl.Flush()
	for {
		i, v, _ := reflect.Select(cases)
		switch i {
		case 0:
			s.bye(w, fl.Flush)
			return
		case 1:
			if _, ok := s.sessionUser(r); !ok { // la sesión se cerró: se desactivó o salió
				return
			}
			clear(mine)
			for _, id := range s.inboxProjects(ctx, u) {
				mine[id] = true
			}
			fmt.Fprint(w, ": latido\n\n")
			if m := s.inboxMark(ctx, u.ID); m != mark {
				mark = m
				writeSSE(w, 0, "aviso", 0)
			}
		default:
			if !mine[ids[i-2]] || !views[i-2].Allowed() {
				continue
			}
			sg := v.Interface().(live.Signal)
			if !views[i-2].member && slices.Contains(memberKinds, notify.Kind(sg.Kind)) {
				continue // las mismas clases que el flujo de un proyecto reserva a sus miembros (eventos.go)
			}
			// Avisos e Inicio no enseñan las carpetas: no se vuelven a pedir porque un agente guardó una foto.
			if sg.Kind == live.FoldersOnly {
				continue
			}
			// El aviso de un filtro es de una sola persona y el de una dependencia, de quien mantiene: a quien le toca le llega
			// por la marca de su bandeja.
			if sg.Kind == string(notify.KindFilter) || sg.Kind == string(notify.KindDependency) || sg.Kind == string(notify.KindDue) {
				continue
			}
			writeSSE(w, 0, sg.Kind, sg.Tx)
		}
		fl.Flush()
	}
}

// inboxProjects son los proyectos cuyas señales refrescan la bandeja: de los que la persona puede leer, aquellos donde tiene rol
// (miembro de la organización, acceso directo o por equipo), los que tiene en una suscripción sin silencio y los que tienen un
// aviso o una mención suyos abiertos. Ser público no basta.
func (s *Server) inboxProjects(ctx context.Context, u store.User) []uuid.UUID {
	orgs, projects := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	if rows, err := s.q.ListOrgsForUser(ctx, u.ID); err == nil {
		for _, o := range rows {
			orgs[o.ID] = true
		}
	}
	if rows, err := s.q.ListProjectAccessOfUser(ctx, &u.ID); err == nil {
		for _, a := range rows {
			projects[a.ProjectID] = true
		}
	}
	if rows, err := s.q.ListUserSubscriptions(ctx, u.ID); err == nil {
		for _, sub := range rows {
			if sub.Level != string(notify.LevelSilent) {
				projects[sub.ProjectID] = true
			}
		}
	}
	if rows, err := s.q.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 200}); err == nil {
		for _, n := range rows {
			if n.ProjectID != nil {
				projects[*n.ProjectID] = true
			}
		}
	}
	if rows, err := s.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &u.ID, Limit: 100}); err == nil {
		for _, n := range rows {
			if !n.ReadAt.Valid {
				projects[n.ProjectID] = true
			}
		}
	}
	if len(orgs) > 0 {
		if rows, err := s.q.ListProjectIDsOfOrgs(ctx, slices.Collect(maps.Keys(orgs))); err == nil {
			for _, id := range rows {
				projects[id] = true
			}
		}
	}
	// Solo se comprueban los candidatos, no todo lo que la persona puede leer.
	visible, _ := s.authz.VisibleAmong(ctx, actorOf(&u), slices.Collect(maps.Keys(projects)))
	ids := make([]uuid.UUID, len(visible))
	for i, p := range visible {
		ids[i] = p.ID
	}
	return ids
}

// inboxMark cambia cuando a la persona le llega un aviso o una mención, venga del proyecto que venga: el primero de cada lista.
func (s *Server) inboxMark(ctx context.Context, user uuid.UUID) string {
	var mark string
	if rows, err := s.q.ListInbox(ctx, store.ListInboxParams{UserID: user, MaxFilas: 1}); err == nil && len(rows) > 0 {
		mark = fmt.Sprintf("%d/%d", rows[0].ID, rows[0].UpdatedAt.Time.UnixNano())
	}
	if rows, err := s.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &user, Limit: 1}); err == nil && len(rows) > 0 {
		mark += "|" + rows[0].ID.String()
	}
	return mark
}
