package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/esperapormi"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// withBadge pone en el contexto cuántos avisos nuevos tiene la persona, para el contador de «Avisos» de la cabecera.
func (s *Server) withBadge(r *http.Request) *http.Request {
	u, ok := s.currentUser(r)
	if !ok || authz.Narrowed(r.Context(), u.ID) { // cuenta lo de todas las organizaciones: no es de una sesión de una sola
		return r
	}
	// La cabecera es la misma en todas las páginas: cuenta lo de la propia persona en todas sus organizaciones, también en
	// una ruta que solo ve una (modo cloud). Las dos consultas filtran por su id; el resto de la petición no cambia de alcance.
	// Sin nube no hay seguridad por filas y se ve igual con el contexto de la petición, que además tiene ya leídos sus permisos.
	own := r.Context()
	if s.cfg.Mode == config.ModeCloud {
		own = rls.Maintenance(own, "contadores de la cabecera: lo que espera a la propia persona, de todas sus organizaciones")
	}
	total, ok := s.pendingCount(own, u)
	if !ok {
		return r
	}
	ctx := context.WithValue(r.Context(), vbase.CtxBadge{}, total)
	if u.IsInstanceAdmin { // quien administra ve cuántos reportes esperan en la cola de la instalación
		if m, err := s.q.CountOpenReportsOfInstance(own, badgeCap); err == nil {
			ctx = context.WithValue(ctx, vbase.CtxModBadge{}, int(m))
		}
	}
	return r.WithContext(ctx)
}

const (
	badgeCap    = ui.TallyMax + 1 // con esto basta para pintar «99+»
	badgeSample = 500             // lo que se mira de cada fuente antes de tener que leerlo todo
)

// pendingCount es cuántos avisos nuevos tiene la persona, hasta badgeCap. Lo de proyectos que ya no lee y lo que sale en «lo
// que espera por mí» no se suma: «Avisos» no lo enseña.
func (s *Server) pendingCount(ctx context.Context, u store.User) (int, bool) {
	readers, me := notify.NewReader(s.q), actorOf(&u)
	var total int64
	mayWait := false
	// Primero una muestra; solo si se quedó corta y lo que se lee de ella no llega al tope, se lee todo.
	for _, sample := range []int32{badgeSample, math.MaxInt32} {
		rows, err := s.q.PendingForBadge(ctx, store.PendingForBadgeParams{UserID: u.ID, Tope: sample})
		if err != nil {
			return 0, false
		}
		var inbox, notices int64
		for _, row := range rows {
			if row.DeConv {
				notices += row.Total
			} else {
				inbox += row.Total
			}
		}
		total, mayWait = 0, false
		var of []uuid.UUID
		for _, row := range rows {
			if row.ProjectID != nil {
				of = append(of, *row.ProjectID)
			}
		}
		readers.Load(ctx, me, of)
		for _, row := range rows {
			if row.ProjectID == nil || readers.Shows(ctx, me, row.Kind, row.ProjectID, nil) {
				total += row.Total
				mayWait = mayWait || esperapormi.Coverable(row.Kind)
			}
		}
		if total >= badgeCap || inbox < int64(sample) && notices < int64(sample) {
			break
		}
	}
	if mayWait {
		total -= s.pendingWaiting(ctx, u)
	}
	return int(max(0, min(total, badgeCap))), true
}

// pendingWaiting es cuántos de los avisos nuevos ya salen en «lo que espera por mí».
func (s *Server) pendingWaiting(ctx context.Context, u store.User) (n int64) {
	waits := s.alreadyWaiting(ctx, u)
	rows, err := s.q.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: badgeSample})
	if err != nil {
		return 0
	}
	for _, x := range rows {
		snoozed, _ := snoozeOf(x.SnoozedUntil, false)
		if x.State == "nueva" && !x.SavedAt.Valid && !snoozed && waits(waitingNotice(x)) {
			n++
		}
	}
	notices, err := s.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &u.ID, Limit: badgeSample})
	if err != nil {
		return n
	}
	for _, x := range notices {
		snoozed, _ := snoozeOf(x.SnoozedUntil, false)
		if !x.ReadAt.Valid && !x.SavedAt.Valid && !snoozed && waits(s.waitingMention(x)) {
			n++
		}
	}
	return n
}

// alreadyWaiting dice qué avisos ya salen en «lo que espera por mí»: «Avisos» no los repite ni los cuenta. La cuenta se pide
// solo si algún aviso puede salir allí; si no se puede leer salen todos: mejor repetido que perdido.
func (s *Server) alreadyWaiting(ctx context.Context, u store.User) func(esperapormi.Notice) bool {
	var sum *esperapormi.Summary
	return func(n esperapormi.Notice) bool {
		if !esperapormi.Coverable(n.Kind) {
			return false
		}
		if sum == nil {
			sum = &esperapormi.Summary{}
			shown, _ := s.inicioRefs(ctx, &u)
			if got, err := s.waitingDesk().Summary(ctx, actorOf(&u), shown); err != nil {
				slog.WarnContext(ctx, "avisos: no se pudo leer lo que espera; salen todos", "error", err)
			} else {
				sum = &got
			}
		}
		return sum.Covers(n)
	}
}

func waitingNotice(n store.ListInboxRow) esperapormi.Notice {
	of := uuid.Nil
	if n.ProjectID != nil {
		of = *n.ProjectID
	}
	return esperapormi.Notice{Kind: n.Kind, Project: of, Subject: n.Subject, Href: n.Href}
}

func (s *Server) waitingMention(n store.ListNoticesForUserRow) esperapormi.Notice {
	href := s.noticeHref("/"+n.OrgSlug+"/"+n.ProjectSlug, n.SubjectKind, n.SubjectKey, n.CommentID)
	return esperapormi.Notice{Kind: n.Kind, Project: n.ProjectID, Href: href}
}

// previewSinRunner lo anota en la vista previa: se mira una vez por página, solo para el aviso elegido. tx 0: aún no entró.
func (s *Server) previewSinRunner(ctx context.Context, u store.User, p store.Project, pv *vrevision.InboxPreview, texto string, tx uint64) {
	st, err := s.loadStatus(ctx, p)
	if err != nil || !st.SinRunner() || tx != 0 && st.StateOf(jigd.Record{Tx: tx}).Kind != "sin-probar" {
		return
	}
	if st.SinConexion {
		if tx != 0 {
			texto = textos.EntregaESinMaquinas.T(ctx)
		} else {
			texto = textos.EntregaESinMaquinasSiSeUne.T(ctx)
		}
	}
	pv.SinPruebas = texto
	pv.PuedeConectar = s.authz.Can(ctx, actorOf(&u), authz.ProjectSettings, authz.ProjectRes(p))
}

// noticeLink arma el enlace de un aviso de jighub. Los de propuesta se guardaron una época sin organización ni proyecto
// («/propuestas/N»): se completan con los del aviso.
func noticeLink(kind, href string, orgSlug, projectSlug *string) string {
	if kind == string(notify.KindProposal) && strings.HasPrefix(href, "/propuestas/") && orgSlug != nil && projectSlug != nil {
		return "/" + *orgSlug + "/" + *projectSlug + href
	}
	return href
}

// projectAt es el proyecto de una dirección «/org/proyecto».
func (s *Server) projectAt(ctx context.Context, href string) (store.Project, error) {
	orgSlug, slug, _ := strings.Cut(strings.TrimPrefix(href, "/"), "/")
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil {
		return store.Project{}, err
	}
	return s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
}

// noticeHref lleva a la mención: la página de su asunto (cambio, issue, propuesta, discusión) y el comentario, como en la lista.
func (s *Server) noticeHref(base, subjectKind, key string, comment *uuid.UUID) string {
	k, ok := s.conv.KindOf(subjectKind)
	if !ok {
		return base
	}
	h := base + k.Path(key)
	if comment != nil {
		h += "#c-" + comment.String()
	}
	return h
}

// loadInbox junta los avisos de jighub (aprobaciones, incidentes, reversiones, reparos y resúmenes) y las menciones de la
// conversación en una sola lista, de la más nueva a la más vieja.
func (s *Server) loadInbox(ctx context.Context, u store.User, withDone bool) (items, digests []vrevision.InboxItem, err error) {
	var rows []store.ListInboxRow
	var notices []store.ListNoticesForUserRow
	if err := db.Juntas(ctx, // las dos en una sola ida
		func(ctx context.Context) (err error) { rows, err = s.inboxRows(ctx, u.ID, withDone); return },
		func(ctx context.Context) (err error) {
			notices, err = s.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &u.ID, Limit: 100})
			return
		},
	); err != nil {
		return nil, nil, err
	}
	readers, me := notify.NewReader(s.q), actorOf(&u)
	var of []uuid.UUID
	for _, n := range rows {
		of = append(of, notify.Named(n.Kind, n.ProjectID, n.Detail)...)
	}
	for _, n := range notices {
		of = append(of, n.ProjectID)
	}
	readers.Load(ctx, me, of)
	waits := s.alreadyWaiting(ctx, u)
	for _, n := range rows {
		if !readers.Shows(ctx, me, n.Kind, n.ProjectID, n.Detail) {
			continue // perdió el acceso después: ni título ni extracto
		}
		// Lo que te pide algo sale en «lo que espera por mí» y no se repite aquí; lo hecho y lo guardado salen igual.
		if n.State != "hecha" && !n.SavedAt.Valid && waits(waitingNotice(n)) {
			continue
		}
		it := inboxNotification(n)
		if it.Digest {
			digests = append(digests, it)
		} else {
			items = append(items, it)
		}
	}
	s.inboxTitles(ctx, items, digests)
	ref := s.noticeRefs(ctx, u, notices)
	for _, n := range notices {
		unread := !n.ReadAt.Valid
		if !unread && !withDone || !readers.Shows(ctx, me, n.Kind, &n.ProjectID, nil) {
			continue
		}
		if unread && !n.SavedAt.Valid && waits(s.waitingMention(n)) {
			continue
		}
		items = append(items, s.inboxNotice(n, ref))
	}
	sortInbox(items)
	asksFirst(items)
	return items, digests, nil
}

// inboxNotification es la fila de un aviso de jighub, sin los títulos de sus motivos (inboxTitles).
func inboxNotification(n store.ListInboxRow) vrevision.InboxItem {
	label, icon := vrevision.KindLabel(n.Kind)
	it := vrevision.InboxItem{Key: "a" + strconv.FormatInt(n.ID, 10), Kind: n.Kind, Label: label, Icon: icon, Title: n.Title, Body: n.Body, Href: noticeLink(n.Kind, n.Href, n.OrgSlug, n.ProjectSlug),
		At: n.UpdatedAt.Time, New: n.State == "nueva", Done: n.State == "hecha", Count: int(n.Count), Digest: notify.IsDigest(n.Kind),
		Group: conv.NoticeType(n.Kind), Saved: n.SavedAt.Valid, Informa: notify.Informational(n.Kind, n.Urgency)}
	it.Snoozed, it.Until = snoozeOf(n.SnoozedUntil, n.State == "hecha")
	if n.Tx != nil {
		it.Tx = uint64(*n.Tx)
	}
	if n.ProjectID != nil {
		it.ProjectV = *n.ProjectID
	}
	if n.ProjectSlug != nil && n.OrgSlug != nil {
		it.Project = ui.FullName(*n.OrgSlug, *n.ProjectSlug)
		it.ProjHref = "/" + it.Project
	}
	_ = json.Unmarshal(n.Detail, &it.Detail)
	number, _ := it.Detail["number"].(float64)
	it.Thread = n.Kind == string(notify.KindProposal) && n.ProjectID != nil && number > 0
	return it
}

// inboxNotice es la fila de una mención de la conversación; ref nombra su asunto (noticeRefs).
func (s *Server) inboxNotice(n store.ListNoticesForUserRow, ref func(uuid.UUID, string, string) string) vrevision.InboxItem {
	unread := !n.ReadAt.Valid
	label, icon := vrevision.KindLabel(n.Kind)
	base := "/" + n.OrgSlug + "/" + n.ProjectSlug
	it := vrevision.InboxItem{Key: "m" + n.ID.String(), Kind: n.Kind, Label: label, Icon: icon, Title: n.FromName + " " + vrevision.NoticeVerb(n.Kind) + " " + ref(n.ProjectID, n.SubjectKind, n.SubjectKey),
		Body: n.Excerpt, Href: s.noticeHref(base, n.SubjectKind, n.SubjectKey, n.CommentID), Project: ui.FullName(n.OrgSlug, n.ProjectSlug), ProjHref: base, At: n.CreatedAt.Time, New: unread, Done: !unread,
		Group: conv.NoticeType(n.Kind), Saved: n.SavedAt.Valid, Informa: notify.Informational(n.Kind, "")}
	it.Snoozed, it.Until = snoozeOf(n.SnoozedUntil, !unread)
	it.Thread = s.conv.Silenceable(n.SubjectKind) && !purgeNotice(n.Kind)
	if n.Kind == conv.NoticeDiscussionFollow && n.SubjectKind == "issue" { // pidió cada comentario del issue
		it.Label, it.Group = "Comentario en un issue que sigues", "issue"
	}
	if n.Kind == conv.NoticeDiscussionFollow && n.SubjectKind == "discussion" && n.CommentID == nil { // conv/discusiones_temas.go
		it.Label, it.Title = "Discusión en algo que sigues", n.FromName+" abrió "+ref(n.ProjectID, n.SubjectKind, n.SubjectKey)
	}
	if n.Kind == "assigned" && n.SubjectKind == "proposal" {
		it.Label, it.Group = "Te asignaron una propuesta", "propuesta"
	}
	if purgeNotice(n.Kind) {
		it.Href = base + "/eliminaciones"
	}
	return it
}

// inboxTitles pone los títulos de los motivos: los avisos guardan el motivo del cambio, sin el título.
func (s *Server) inboxTitles(ctx context.Context, lists ...[]vrevision.InboxItem) {
	var motives []motiveIn
	for _, list := range lists {
		for i := range list {
			// Los avisos de cuenta llegan sin comprobar que se lea el proyecto: se quedan sin título.
			if list[i].ProjectV != uuid.Nil && !notify.AboutAccount(notify.Kind(list[i].Kind)) {
				motives = append(motives, motiveIn{list[i].ProjectV, &list[i].Title}, motiveIn{list[i].ProjectV, &list[i].Body})
			}
		}
	}
	s.titleMotivesIn(ctx, motives)
}

// sortInbox ordena de lo más nuevo a lo más viejo, con lo hecho al final.
func sortInbox(items []vrevision.InboxItem) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Done != items[j].Done {
			return !items[i].Done
		}
		return items[i].At.After(items[j].At)
	})
}

// noticeRefs da cómo nombrar el asunto de un aviso, con su tipo: «el cambio @3», «el issue #7», «la propuesta #2» y «la
// discusión «Título»» (o «la discusión #1» si el título no se puede dar: oculta, o quien lee ya no ve el proyecto).
// `notices` son los avisos que se van a nombrar: los títulos de sus discusiones se leen juntos.
func (s *Server) noticeRefs(ctx context.Context, u store.User, notices []store.ListNoticesForUserRow) func(project uuid.UUID, kind, key string) string {
	var titles map[string]string
	return func(project uuid.UUID, kind, key string) string {
		k, ok := s.conv.KindOf(kind)
		if !ok {
			return key
		}
		art := article(kind)
		if kind == "discussion" {
			if titles == nil {
				titles = s.discussionTitles(ctx, u, notices)
			}
			if t := titles[project.String()+" "+key]; t != "" {
				return art + k.Label + " «" + t + "»"
			}
			return art + k.Ref(key)
		}
		return art + k.Label + " " + k.Ref(key)
	}
}

// discussionTitles son los títulos que se pueden pintar de las discusiones de esos avisos, por proyecto y número: solo de
// proyectos que la persona sigue viendo, y las ocultas no.
func (s *Server) discussionTitles(ctx context.Context, u store.User, notices []store.ListNoticesForUserRow) map[string]string {
	out := map[string]string{}
	visible := map[uuid.UUID]bool{}
	ps, _ := s.visibleProjects(ctx, &u)
	for _, p := range ps {
		visible[p.ID] = true
	}
	var about store.DiscussionTitlesParams
	for _, n := range notices {
		number, err := strconv.ParseInt(n.SubjectKey, 10, 32)
		if err == nil && n.SubjectKind == "discussion" && visible[n.ProjectID] {
			about.Projects, about.Numbers = append(about.Projects, n.ProjectID), append(about.Numbers, int32(number))
		}
	}
	if len(about.Projects) == 0 {
		return out
	}
	rows, err := s.q.DiscussionTitles(ctx, about)
	if err != nil {
		return out
	}
	for _, d := range rows {
		out[d.ProjectID.String()+" "+strconv.Itoa(int(d.Number))] = d.Title
	}
	return out
}

// article es el artículo del asunto de una conversación: «el issue», «la propuesta».
func article(kind string) string {
	if kind == "proposal" || kind == "discussion" {
		return "la "
	}
	return "el "
}

// MailSubject nombra para el correo el asunto de una conversación y da su ruta dentro del proyecto. Sin el título: el correo
// no copia de un asunto más que el comentario que avisa.
func (s *Server) MailSubject(kind, key string) (ref, path string) {
	k, ok := s.conv.KindOf(kind)
	if !ok {
		return "", ""
	}
	if kind == "discussion" {
		return article(kind) + k.Ref(key), k.Path(key)
	}
	return article(kind) + k.Label + " " + k.Ref(key), k.Path(key)
}

func (s *Server) inbox(w http.ResponseWriter, r *http.Request, u store.User) {
	vm, ok := s.inboxVM(w, r, u)
	if !ok {
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	s.render(w, r, http.StatusOK, vrevision.InboxPage(vm))
}

func (s *Server) inboxFragment(w http.ResponseWriter, r *http.Request, u store.User) {
	vm, ok := s.inboxVM(w, r, u)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, vrevision.InboxLive(vm))
}

func (s *Server) inboxVM(w http.ResponseWriter, r *http.Request, u store.User) (vrevision.InboxVM, bool) {
	ctx := r.Context()
	q := r.URL.Query()
	showDone := q.Get("hechas") == "1"
	all, digests, err := s.loadInbox(ctx, u, showDone)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionCompararConvNoAvisos.T(ctx), err.Error())
		return vrevision.InboxVM{}, false
	}
	saved, err := s.loadSaved(ctx, u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus guardados", err.Error())
		return vrevision.InboxVM{}, false
	}
	tipo, proyecto := q.Get("tipo"), q.Get("proyecto")
	if !vrevision.ValidInboxTipo(tipo) {
		tipo = ""
	}
	names := map[string]bool{}
	for _, it := range slices.Concat(all, saved) {
		if it.Project != "" {
			names[it.Project] = true
		}
	}
	if !names[proyecto] {
		proyecto = ""
	}
	title := textos.BarraAvisos.T(ctx)
	vm := vrevision.InboxVM{Page: vbase.Page{Title: title, User: &u, Active: "avisos", Crumbs: []vbase.Crumb{{Label: title}}}, Digests: digests,
		Tipo: tipo, Proyecto: proyecto, Presets: snoozePresets(ctx, ui.Ahora())}
	s.inboxFilters(ctx, &vm, all, saved, names)
	listed := all
	if tipo == vrevision.InboxSaved {
		var of []vrevision.InboxItem
		for _, it := range saved {
			if inboxMatch(it, tipo, proyecto) {
				of = append(of, it)
			}
		}
		listed, vm.PrevPage, vm.NextPage = savedPage(of, proyecto, q.Get("pag"), q.Get("n"))
		s.inboxTitles(ctx, listed)
	}
	for _, it := range listed {
		if !inboxMatch(it, tipo, proyecto) {
			continue
		}
		if it.Snoozed {
			vm.Snoozed = append(vm.Snoozed, it)
		} else {
			vm.Items = append(vm.Items, it)
		}
	}
	sort.SliceStable(vm.Snoozed, func(i, j int) bool { return vm.Snoozed[i].Until.Before(vm.Snoozed[j].Until) })
	for _, it := range vm.Items {
		if it.New {
			vm.NewCount++
		}
	}
	if tipo == "" {
		vm.Items = foldRepeated(r.Context(), vm.Items, q.Get("n"))
	}
	vm.Empty = len(vm.Items) == 0 && len(vm.Snoozed) == 0 && len(saved) == 0 && tipo == "" && proyecto == ""
	sel := q.Get("n")
	if sel == "-" { // «no leído» deja la lista sin selección para que el aviso no se vea al instante
		vm.NParam = "-"
	}
	for _, list := range [][]vrevision.InboxItem{vm.Items, vm.Snoozed} {
		for i := range list {
			if list[i].Key == sel {
				vm.Selected = &list[i]
			}
		}
	}
	if vm.Selected == nil && sel != "-" && len(vm.Items) > 0 {
		vm.Selected = &vm.Items[0]
	}
	ver, _ := strconv.Atoi(q.Get("ver"))
	vm.Shown = max(ver, vrevision.InboxStep)
	for i := vm.Shown; i < len(vm.Items); i++ {
		if vm.Selected == &vm.Items[i] { // el elegido se pinta aunque esté más abajo
			vm.Shown = i + 1
		}
	}
	if vm.Selected != nil {
		vm.NParam = vm.Selected.Key
		if !vm.Selected.Snoozed && sel == vm.Selected.Key && clickedInside(r) {
			s.markSeen(r, u, vm.Selected)
		}
		vm.Preview = s.inboxPreview(ctx, u, vm.Selected)
		s.inboxRefs(ctx, &vm)
	}
	return vm, true
}

// inboxMatch dice si un aviso pasa los filtros de tipo y de proyecto.
func inboxMatch(it vrevision.InboxItem, tipo, proyecto string) bool {
	if proyecto != "" && it.Project != proyecto {
		return false
	}
	switch tipo {
	case "":
		return true
	case vrevision.InboxSaved:
		return it.Saved
	}
	return it.Group == tipo
}

// inboxFilters arma las pestañas por tipo y el menú de proyectos con sus contadores. Cuenta lo que espera (ni hecho ni pospuesto);
// los contadores de tipo respetan el proyecto elegido y los de proyecto respetan el tipo elegido. «Guardados» cuenta todo lo
// guardado, que viene aparte en saved.
func (s *Server) inboxFilters(ctx context.Context, vm *vrevision.InboxVM, all, saved []vrevision.InboxItem, names map[string]bool) {
	byType := map[string]int{}
	byProject := map[string]int{}
	total, kept, totalProj := 0, 0, 0
	for _, it := range all {
		if it.Done || it.Snoozed {
			continue
		}
		if vm.Proyecto == "" || it.Project == vm.Proyecto {
			total++
			byType[it.Group]++
		}
		if vm.Tipo != vrevision.InboxSaved && inboxMatch(it, vm.Tipo, "") {
			byProject[it.Project]++
			totalProj++
		}
	}
	for _, it := range saved {
		if inboxMatch(it, "", vm.Proyecto) {
			kept++
		}
		if vm.Tipo == vrevision.InboxSaved {
			byProject[it.Project]++
			totalProj++
		}
	}
	tab := func(key, label string, n int) {
		if n == 0 && vm.Tipo != key {
			return
		}
		vm.Tabs = append(vm.Tabs, vrevision.InboxTab{Label: label, Count: n, Href: vrevision.InboxQuery(key, vm.Proyecto, ""), Current: vm.Tipo == key})
		if vm.Tipo == key {
			vm.TabNow = label
		}
	}
	tab("", textos.AvisosTodo.T(ctx), total)
	for _, t := range vrevision.InboxTypes {
		tab(t.Key, t.Label, byType[t.Key])
	}
	tab(vrevision.InboxSaved, textos.AvisosGuardados.T(ctx), kept)
	if len(names) < 2 {
		return
	}
	sorted := slices.SortedFunc(maps.Keys(names), func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	vm.Projects = append(vm.Projects, vrevision.InboxProject{Name: textos.AvisosTodosProyectos.T(ctx), Count: totalProj, Href: vrevision.InboxQuery(vm.Tipo, "", ""), Current: vm.Proyecto == ""})
	for _, name := range sorted {
		if byProject[name] == 0 && vm.Proyecto != name {
			continue
		}
		vm.Projects = append(vm.Projects, vrevision.InboxProject{Name: name, Count: byProject[name], Href: vrevision.InboxQuery(vm.Tipo, name, ""), Current: vm.Proyecto == name})
	}
}

// snoozeOf lee la hora de «posponer»: pospuesto es lo que todavía no llegó a su hora y no está hecho.
func snoozeOf(t pgtype.Timestamptz, done bool) (bool, time.Time) {
	if !t.Valid || done {
		return false, time.Time{}
	}
	return t.Time.After(ui.Ahora()), t.Time
}

// snoozePresets son las opciones de «Posponer»: en una hora, mañana a las 9 y el lunes de la semana próxima a las 9
// (en la zona horaria del servidor, como el resto de las horas de la web).
func snoozePresets(ctx context.Context, now time.Time) []vrevision.SnoozePreset {
	preset := func(key, label string) vrevision.SnoozePreset {
		at, _ := notify.SnoozeAt(key, now)
		return vrevision.SnoozePreset{Key: key, Label: label, At: at}
	}
	list := []vrevision.SnoozePreset{preset(notify.SnoozeHour, textos.AvisosEnUnaHora.T(ctx)), preset(notify.SnoozeTomorrow, textos.AvisosManana.T(ctx)), preset(notify.SnoozeWeek, textos.AvisosSemanaProxima.T(ctx))}
	monday := list[2].At
	list[0].Hint, list[1].Hint = list[0].At.Format("15:04"), list[1].At.Format("15:04")
	list[2].Hint = vrevision.SnoozeDias[monday.Weekday()] + " " + strconv.Itoa(monday.Day()) + " " + vrevision.SnoozeMeses[monday.Month()-1] + ", 09:00"
	return list
}

// clickedInside dice si la petición la hizo un clic dentro de jighub (htmx la marca con HX-Boosted, una cabecera que un enlace de
// fuera no puede poner). Solo entonces un GET da algo por visto.
func clickedInside(r *http.Request) bool { return r.Header.Get("HX-Boosted") == "true" }

// markSeen pasa a «vista» el aviso que se abre (no a «hecha»: eso lo decide la persona).
func (s *Server) markSeen(r *http.Request, u store.User, it *vrevision.InboxItem) {
	if !it.New || !strings.HasPrefix(it.Key, "a") {
		return
	}
	if id, err := strconv.ParseInt(it.Key[1:], 10, 64); err == nil {
		if db.Despues(r.Context()) {
			it.New = false
			return
		}
		_ = s.q.MarkNotificationSeen(r.Context(), store.MarkNotificationSeenParams{ID: id, UserID: u.ID})
		it.New = false
	}
}

// inboxRefs pone las referencias automáticas del proyecto en el título y el motivo de la vista previa.
func (s *Server) inboxRefs(ctx context.Context, vm *vrevision.InboxVM) {
	if vm.Selected.ProjHref == "" {
		return
	}
	p, err := s.projectAt(ctx, vm.Selected.ProjHref)
	if err != nil {
		return
	}
	rules := s.conv.Autolinks(rls.WithOrg(ctx, p.OrgID), p.ID)
	if len(rules) == 0 {
		return
	}
	vm.TitleRich = vbase.Autolinked(vm.Selected.Title, rules)
	if vm.Preview != nil && vm.Preview.Motive != "" {
		vm.Preview.MotiveRich = vbase.Autolinked(vm.Preview.Motive, rules)
	}
}

// previewFiles es cuántos archivos de un cambio enseña la vista previa.
const previewFiles = 12

// inboxPreview arma el panel de la derecha: el cambio al que se refiere el aviso, con su motivo y sus archivos.
func (s *Server) inboxPreview(ctx context.Context, u store.User, it *vrevision.InboxItem) *vrevision.InboxPreview {
	if it.Kind == string(notify.KindProposal) {
		return s.proposalPreview(ctx, u, it)
	}
	if it.Tx == 0 || it.ProjHref == "" {
		return nil
	}
	p, err := s.projectAt(ctx, it.ProjHref)
	if err != nil {
		return nil
	}
	pv := &vrevision.InboxPreview{}
	s.previewSinRunner(ctx, u, p, pv, jigd.SinRunner, it.Tx)
	if rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(it.Tx)}); err == nil {
		pv.Agent, pv.Motive, pv.Task = rec.Agent, rec.Motive, rec.Task
		s.titleMotives(ctx, p.ID, &pv.Motive)
		one := []store.TrunkIndex{rec}
		s.signIndex(rls.WithOrg(ctx, p.OrgID), p.ID, one)
		pv.Agent = one[0].Agent
	}
	d, err := memo(s.cache, "stat:"+s.llave(ctx, p)+":"+strconv.FormatUint(it.Tx, 10), forever, func() (jigd.Diff, error) {
		d, err := s.jd.StatHead(ctx, p.JigdProject, it.Tx, "", previewFiles)
		d.Files = slices.Clone(d.Files[:min(len(d.Files), previewFiles)]) // un jig anterior a `limit` los da todos
		return d, err
	})
	if err == nil {
		pv.Added, pv.Remove, pv.Files = d.Added, d.Removed, d.Files
		pv.Hidden = d.Matching - len(d.Files)
	}
	return pv
}

// proposalPreview es la vista previa de un aviso de propuesta: quién la hizo, de qué trata y qué archivos toca.
func (s *Server) proposalPreview(ctx context.Context, u store.User, it *vrevision.InboxItem) *vrevision.InboxPreview {
	n, _ := it.Detail["number"].(float64)
	if n < 1 || it.ProjHref == "" {
		return nil
	}
	p, err := s.projectAt(ctx, it.ProjHref)
	if err != nil {
		return nil
	}
	pr, err := s.props.Get(ctx, p, int(n))
	if err != nil {
		return nil
	}
	pv := &vrevision.InboxPreview{Agent: pr.Author.Handle, Motive: "#" + strconv.Itoa(pr.Number) + " " + pr.Title + " (" + proposals.StateWord(pr.State) + ")", Added: pr.Added, Remove: pr.Removed}
	if pr.State == proposals.StateOpen {
		s.previewSinRunner(ctx, u, p, pv, "No hay ningún runner conectado: si se une, queda sin probar.", 0)
	}
	if cs, err := s.props.Files(ctx, pr, 0); err == nil {
		for _, c := range cs {
			pv.Files = append(pv.Files, jigd.FileDiff{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Added: c.Added, Removed: c.Removed, Binary: c.Binary})
		}
		if len(pv.Files) > 12 {
			pv.Hidden = len(pv.Files) - 12
			pv.Files = pv.Files[:12]
		}
	}
	return pv
}

// inboxKey es la clave de una fila de la bandeja: a<id> (aviso de jighub) o m<uuid> (mención de la conversación).
type inboxKey struct {
	notice bool
	Id     int64 `json:"-"`
	nid    uuid.UUID
}

func parseInboxKey(k string) (inboxKey, bool) {
	switch {
	case strings.HasPrefix(k, "a"):
		if id, err := strconv.ParseInt(k[1:], 10, 64); err == nil {
			return inboxKey{Id: id}, true
		}
	case strings.HasPrefix(k, "m"):
		if id, err := uuid.Parse(k[1:]); err == nil {
			return inboxKey{notice: true, nid: id}, true
		}
	}
	return inboxKey{}, false
}

// inboxBack devuelve a la lista con los filtros que traía el formulario. `n` es la selección: vacío elige la primera.
func inboxBack(w http.ResponseWriter, r *http.Request, n string) {
	tipo, proyecto := r.PostFormValue("tipo"), r.PostFormValue("proyecto")
	if !vrevision.ValidInboxTipo(tipo) {
		tipo = ""
	}
	if len(proyecto) > 200 {
		proyecto = ""
	}
	http.Redirect(w, r, vrevision.InboxQuery(tipo, proyecto, n), http.StatusSeeOther)
}

// inboxFailed deja dicho que la acción no se aplicó: sin esto la lista vuelve igual y parece que sí.
func (s *Server) inboxFailed(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		s.logErr(r, err)
		s.setFlash(w, "avisos-sin-cambio")
	}
}

// key es el aviso para las acciones de internal/notify, las mismas de la API.
func (k inboxKey) Key() notify.Key {
	if k.notice {
		return notify.Key{Mention: k.nid}
	}
	return notify.Key{ID: k.Id}
}

func (s *Server) inboxDone(w http.ResponseWriter, r *http.Request, u store.User) {
	if k, ok := parseInboxKey(r.PathValue("id")); ok {
		s.inboxFailed(w, r, notify.Done(r.Context(), s.q, u.ID, k.Key()))
	}
	inboxBack(w, r, "")
}

// inboxSnooze pospone un aviso: sale de la lista y del contador y vuelve a la hora elegida.
func (s *Server) inboxSnooze(w http.ResponseWriter, r *http.Request, u store.User) {
	k, ok := parseInboxKey(r.PathValue("id"))
	if until, known := notify.SnoozeAt(r.PostFormValue("hasta"), ui.Ahora()); ok && known {
		s.inboxFailed(w, r, notify.Snooze(r.Context(), s.q, u.ID, k.Key(), until))
	}
	inboxBack(w, r, "")
}

// inboxWake devuelve ahora un aviso pospuesto.
func (s *Server) inboxWake(w http.ResponseWriter, r *http.Request, u store.User) {
	if k, ok := parseInboxKey(r.PathValue("id")); ok {
		s.inboxFailed(w, r, notify.Wake(r.Context(), s.q, u.ID, k.Key()))
		inboxBack(w, r, r.PathValue("id"))
		return
	}
	inboxBack(w, r, "")
}

// inboxUnread vuelve a «nuevo» un aviso visto o cerrado. La lista queda sin selección para que no se vea de nuevo al instante.
func (s *Server) inboxUnread(w http.ResponseWriter, r *http.Request, u store.User) {
	if k, ok := parseInboxKey(r.PathValue("id")); ok {
		s.inboxFailed(w, r, notify.Unread(r.Context(), s.q, u.ID, k.Key()))
	}
	inboxBack(w, r, "-")
}

// inboxSave guarda un aviso (guardar=1) o lo suelta (guardar=0). Lo guardado no se cierra con «Marcar todo como hecho».
func (s *Server) inboxSave(w http.ResponseWriter, r *http.Request, u store.User) {
	saved := r.PostFormValue("guardar") == "1"
	if k, ok := parseInboxKey(r.PathValue("id")); ok {
		s.inboxFailed(w, r, notify.Save(r.Context(), s.q, u.ID, k.Key(), saved))
		inboxBack(w, r, r.PathValue("id"))
		return
	}
	inboxBack(w, r, "")
}

// inboxMute silencia la conversación del aviso: se cierra y no vuelve a avisar, salvo mención directa. Un aviso que no es de
// una conversación se queda como está.
func (s *Server) inboxMute(w http.ResponseWriter, r *http.Request, u store.User) {
	if k, ok := parseInboxKey(r.PathValue("id")); ok {
		// Un aviso que no es de una conversación, o que no es suyo, no tiene nada que silenciar.
		if err := s.conv.MuteNotice(r.Context(), u.ID, k.Key(), true); !errors.Is(err, conv.ErrNoThread) && !errors.Is(err, pgx.ErrNoRows) {
			s.inboxFailed(w, r, err)
		}
	}
	inboxBack(w, r, "")
}

// inboxAllDone cierra lo que muestra la lista con sus filtros; lo guardado y lo pospuesto se queda.
func (s *Server) inboxAllDone(w http.ResponseWriter, r *http.Request, u store.User) {
	tipo, proyecto := r.PostFormValue("tipo"), r.PostFormValue("proyecto")
	all, _, err := s.loadInbox(r.Context(), u, false)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionCompararConvNoAvisos.T(r.Context()), err.Error())
		return
	}
	var keys []notify.Key
	for _, it := range all {
		if it.Done || it.Snoozed || it.Saved || !inboxMatch(it, tipo, proyecto) {
			continue
		}
		if k, ok := parseInboxKey(it.Key); ok {
			keys = append(keys, k.Key())
		}
	}
	s.inboxFailed(w, r, notify.DoneAll(r.Context(), s.q, u.ID, keys))
	inboxBack(w, r, "")
}

var _ = notify.KindApproval

// purgeNotice dice si un aviso es de una eliminación pedida: lleva a la página de eliminaciones del proyecto.
func purgeNotice(kind string) bool {
	return kind == conv.NoticePurgeRequest || kind == conv.NoticePurgeConfirm
}
