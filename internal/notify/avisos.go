package notify

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/avisoref"
	"jighub/internal/callado"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// El correo de avisos (docs/NOTIFICACIONES.md, «Correo»): junta lo de `notifications` y lo de la conversación
// (`conv_notices`) en un correo por persona.

// maxEntries es cuántos avisos se detallan en un correo; el resto se cuenta y se ve en «Avisos».
const maxEntries = 25

// entry es un aviso pendiente, venga de donde venga.
type entry struct {
	id       int64     // de notifications; 0 si es de la conversación
	noticeID uuid.UUID // de conv_notices
	// kind y subject son los de notifications: con ellos se mira al enviar si lo que dice sigue siendo cierto (vigencia.go).
	kind, subject string
	detail        []byte // solo de los resúmenes
	// de y tipo son el proyecto y la clase del aviso: con ellos se mira si la persona silenció el proyecto.
	de   *uuid.UUID
	tipo string

	category string
	project  string // «organización/proyecto»; vacío si el aviso no es de un proyecto
	// needs son los proyectos que hay que poder leer, ahora, para recibirlo.
	needs []uuid.UUID
	// unchecked es un resumen de seguidos sin sus proyectos anotados: no sale nunca.
	unchecked bool
	// account marca lo que es de la cuenta y sale aunque la organización limite a qué dominios escribe
	// (correo_de_dominio.go); orgSlug es la organización de un aviso que no es de un proyecto.
	account bool
	orgSlug string
	title   string
	body    string
	link    string
	// actions son líneas con un enlace cada una bajo el aviso: las opciones de la pregunta de un agente. Abrirlas no contesta
	// nada: llevan a la web, donde una persona con sesión pulsa el botón.
	actions []string
	since   time.Time
	// informa marca lo que solo cuenta algo (Informational): va detrás de lo que pide a la persona.
	informa bool
	// by es el agente que causó el aviso, si lo dice; count, cuántos avisos junta esta entrada (agrupar.go).
	by    string
	count int
	// repeats es el enlace de la propuesta cuyo texto te menciona: la mención sobra si va el aviso de esa propuesta.
	repeats string
	// lands y reverted son lo que un resumen de tarea llevaba al leerlo.
	lands, reverted int32
	// same marca dos avisos que cuentan lo mismo (el mismo comentario, o el mismo reparo): se escribe uno.
	same string
}

type recipient struct {
	user   uuid.UUID
	handle string
	name   string
	email  string
	last   pgtype.Timestamptz // su último correo de avisos
	list   []entry
}

type mailQueue struct {
	byUser map[uuid.UUID]*recipient
	order  []uuid.UUID
}

func (q *mailQueue) add(r recipient, e entry) {
	have, ok := q.byUser[r.user]
	if !ok {
		have = &r
		q.byUser[r.user] = have
		q.order = append(q.order, r.user)
	}
	have.list = append(have.list, e)
}

func entryOfRow(ctx context.Context, base string, r store.ListPendingEmailRow) entry {
	e := entry{id: r.ID, kind: r.Kind, subject: r.Subject, category: r.Category, title: sinEnlaces(textos.AvisoGuardado(ctx, r.Kind, r.Title)), body: sinEnlaces(textos.AvisoGuardado(ctx, r.Kind, r.Body)), since: r.UpdatedAt.Time}
	e.informa, e.by = Informational(r.Kind, r.Urgency), NoticeAgent(r.Detail)
	if e.body != "" && strings.HasSuffix(e.title, ": "+e.body) { // una pregunta corta ya va entera en el título
		e.body = ""
	}
	e.de, e.tipo = r.ProjectID, r.Kind
	if r.Href != "" {
		e.link = base + r.Href
	}
	if r.Kind == string(KindQuestion) {
		e.actions = answerLinks(ctx, base, r.Href, r.Detail)
	}
	e.account = AboutAccount(Kind(r.Kind)) || r.Category == CatAccount || r.Category == CatInvite
	if rest, ok := strings.CutPrefix(r.Href, "/orgs/"); ok && r.ProjectID == nil {
		e.orgSlug, _, _ = strings.Cut(rest, "/")
	}
	if r.ProjectID != nil && r.OrgSlug != nil && r.ProjectSlug != nil {
		e.project = *r.OrgSlug + "/" + *r.ProjectSlug
		if !AboutAccount(Kind(r.Kind)) {
			e.needs = []uuid.UUID{*r.ProjectID}
		}
	}
	if r.Kind == string(KindDigest) {
		var d Digest
		if json.Unmarshal(r.Detail, &d) == nil {
			e.lands, e.reverted = int32(d.Lands), int32(d.Revertidos)
			if d.Antes > 0 || d.AntesRevertidos > 0 {
				d.Lands, d.Revertidos = d.Lands-d.Antes, d.Revertidos-d.AntesRevertidos
				e.title = sinEnlaces(DigestTitle(ctx, d))
			}
		}
	}
	if r.Kind == string(KindFollowDigest) || r.Kind == string(KindDayDigest) {
		e.needs = followProjects(r.Detail)
		e.detail = r.Detail
		e.unchecked = len(e.needs) == 0
	}
	if r.Kind == string(KindPath) { // los proyectos que su texto nombra como usuarios
		e.needs = append(e.needs, followProjects(r.Detail)...)
	}
	if r.Kind == string(KindAffected) {
		source := followProjects(r.Detail)
		e.needs = append(e.needs, source...)
		e.unchecked = len(source) == 0
	}
	if r.Category == CatInvite { // retirar y volver a invitar antes de que salga el correo: una sola línea
		e.same = "invitacion:" + r.Title
		// El nombre del proyecto lo elige quien invita y admite puntos: sin esto, «www.ejemplo.com» sería un enlace en el correo.
		e.title = strings.ReplaceAll(e.title, ".", "[.]")
	}
	if _, comment, ok := strings.Cut(r.Href, "#c-"); ok {
		e.same = "comentario:" + comment
	} else if r.Kind == string(KindConcern) && r.Tx != nil && r.ProjectID != nil {
		e.same = "reparo:" + r.ProjectID.String() + ":" + strconv.FormatInt(*r.Tx, 10)
	}
	return e
}

// answerLinks son los enlaces para contestar una pregunta eligiendo opción. href es el del aviso
// (/org/proyecto/preguntas#p-id) y detail lleva las opciones, que las escribió un agente.
func answerLinks(ctx context.Context, base, href string, detail []byte) []string {
	path, id, ok := strings.Cut(href, "#p-")
	var d struct {
		Opciones []string `json:"opciones"`
	}
	if !ok || json.Unmarshal(detail, &d) != nil || len(d.Opciones) == 0 {
		return nil
	}
	out := make([]string, len(d.Opciones))
	for k, o := range d.Opciones {
		out[k] = textos.EnjambreAgentesContestar.T(ctx, sinEnlaces(o), avisoref.Marked(base+path+"?contestar="+id+"&opcion="+strconv.Itoa(k+1)+"#p-"+id))
	}
	return out
}

func noticeVerb(ctx context.Context, kind string) string {
	switch kind {
	case "mention":
		return textos.EnjambreAgentesVerboMenciono.T(ctx)
	case "reply":
		return textos.EnjambreAgentesVerboRespondio.T(ctx)
	case "answer_accepted":
		return textos.EnjambreAgentesVerboAcepto.T(ctx)
	case "announcement":
		return textos.EnjambreAgentesVerboAnuncio.T(ctx)
	case "welcome":
		return textos.EnjambreAgentesVerboSaluda.T(ctx)
	case "review":
		return textos.EnjambreAgentesVerboReparo.T(ctx)
	case "review_ok":
		return textos.EnjambreAgentesVerboRevisoOk.T(ctx)
	case "purge_request":
		return textos.EnjambreAgentesVerboPidioBorrar.T(ctx)
	case "purge_confirm":
		return textos.EnjambreAgentesVerboPideConfirma.T(ctx)
	case "stale":
		return textos.EnjambreAgentesVerboSinActividad.T(ctx)
	}
	if verb, ok := FollowVerb(kind); ok {
		return verb.T(ctx)
	}
	return textos.EnjambreAgentesVerboPidioRevisar.T(ctx)
}

// SubjectName nombra en el idioma de ctx el asunto de un aviso de la conversación: «la propuesta #1». named es el nombre que
// da quien solo lo sabe en español (la web); vale para lo que no tiene otra forma.
func SubjectName(ctx context.Context, kind, key, named string) string {
	switch {
	case kind == "proposal":
		return textos.EnjambreAgentesWhLaPropuesta.T(ctx, key)
	case kind == "discussion":
		return textos.EnjambreAgentesWhLaDiscusion.T(ctx, key)
	case kind == "issue" && idioma.Actual(ctx) == idioma.EN:
		return "issue #" + key
	}
	return named
}

// NoticePhrase es lo que dice un aviso de la conversación, en el idioma de ctx: «@ana te respondió en la propuesta #1».
func NoticePhrase(ctx context.Context, from, kind, subject string) string {
	return from + " " + noticeVerb(ctx, kind) + " " + subject
}

func (m *Mailer) entryOfNotice(ctx context.Context, n store.ListPendingNoticeMailRow) entry {
	project := n.OrgSlug + "/" + n.ProjectSlug
	ref, link := n.SubjectKind+" "+n.SubjectKey, m.Cfg.BaseURL+"/avisos"
	if m.Subject != nil {
		if r, path := m.Subject(ctx, n.SubjectKind, n.SubjectKey); r != "" {
			ref, link = r, m.Cfg.BaseURL+"/"+project+path
			if n.CommentID != nil {
				link += "#c-" + n.CommentID.String()
			}
		}
	}
	ref = SubjectName(ctx, n.SubjectKind, n.SubjectKey, ref)
	if n.Kind == "purge_request" || n.Kind == "purge_confirm" { // se ven y se reportan en la página de eliminaciones
		link = m.Cfg.BaseURL + "/" + project + "/eliminaciones"
	}
	e := entry{noticeID: n.ID, category: n.Category, project: project, needs: []uuid.UUID{n.ProjectID}, account: n.Kind == "purge_request",
		de: &n.ProjectID, tipo: n.Kind,
		informa: Informational(n.Kind, ""),
		title:   sinEnlaces(NoticePhrase(ctx, n.FromName, n.Kind, ref)), body: sinEnlaces(n.Excerpt), link: link, since: n.CreatedAt.Time}
	if n.Kind == "mention" && n.SubjectKind == "proposal" && n.CommentID == nil {
		e.repeats = link
	}
	switch {
	case n.CommentID != nil:
		e.same = "comentario:" + n.CommentID.String()
	case n.Kind == "review" && n.SubjectKind == "land":
		e.same = "reparo:" + n.ProjectID.String() + ":" + n.SubjectKey
	}
	return e
}

// flushNotices envía a cada persona un correo con sus avisos pendientes, cuando el más antiguo lleva la ventana esperando y
// desde su último correo de avisos pasó al menos otro tanto.
func (m *Mailer) flushNotices(ctx context.Context, rows []store.ListPendingEmailRow) (int, error) {
	notices, err := m.Q.ListPendingNoticeMail(ctx, 2000)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 && len(notices) == 0 {
		return 0, nil
	}
	if len(m.Cfg.UnsubKey) == 0 {
		slog.Error("correo: sin clave para firmar los enlaces de baja; no sale ningún aviso")
		return 0, nil
	}
	queue := &mailQueue{byUser: map[uuid.UUID]*recipient{}}
	// Cada correo se escribe en el idioma de quien lo recibe.
	langs := map[uuid.UUID]context.Context{}
	in := func(user uuid.UUID) context.Context {
		if have, ok := langs[user]; ok {
			return have
		}
		lang := ""
		if u, err := m.Q.GetUser(ctx, user); err == nil {
			lang = u.Language
		}
		langs[user] = idioma.Con(ctx, lang)
		return langs[user]
	}
	for _, n := range notices {
		queue.add(recipient{user: n.UserID, handle: n.Handle, name: n.DisplayName, email: n.Email, last: n.LastNoticeAt}, m.entryOfNotice(in(n.UserID), n))
	}
	for _, r := range rows {
		queue.add(recipient{user: r.UserID, handle: r.Handle, name: r.DisplayName, email: r.Email, last: r.LastNoticeAt}, entryOfRow(in(r.UserID), m.Cfg.BaseURL, r))
	}
	readers := NewReader(m.Q)
	muted := map[uuid.UUID]callado.Set{}
	sent, deferred, held := 0, 0, 0
	for _, id := range queue.order {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		r := queue.byUser[id]
		var list, gone []entry
		fence, err := m.fenceFor(ctx, r.user, r.email)
		if err != nil {
			slog.Warn("correo: no se pudo comprobar los dominios; los avisos esperan", "usuario", r.handle, "error", err)
			continue
		}
		quiet, ok := muted[r.user]
		if !ok {
			if quiet, err = callado.Projects(ctx, m.Q, r.user); err != nil {
				slog.Warn("correo: no se pudo leer lo silenciado; los avisos esperan", "usuario", r.handle, "error", err)
				continue
			}
			muted[r.user] = quiet
		}
	entries:
		for _, e := range r.list {
			// Lo de un proyecto silenciado no saldrá: se da por cerrado, como lo que ya no puede leer.
			if quiet.Mutes(e.de, e.tipo) {
				gone = append(gone, e)
				continue
			}
			if e.unchecked {
				gone = append(gone, e)
				continue
			}
			// El de «Hoy» se arma al enviarlo, con lo que la persona puede ver en ese momento y sin lo que una organización
			// retiene: lo guardado en la web no lleva el detalle. Leer un proyecto no basta, parte de él es de sus miembros.
			if Kind(e.kind) == KindDayDigest && m.Resummarize != nil {
				rctx := in(r.user)
				if len(fence.orgs) > 0 {
					rctx = context.WithValue(rctx, mailFenceKey{}, fence)
				}
				title, body, send, err := m.Resummarize(rctx, r.user, e.detail)
				if err != nil {
					slog.Warn("correo: no se pudo armar el resumen; espera", "usuario", r.handle, "error", err)
				} else if send {
					e.title, e.body = sinEnlaces(title), sinEnlaces(body)
					list = append(list, e)
				} else {
					gone = append(gone, e)
				}
				continue
			}
			if held, err := m.heldByDomain(ctx, fence, e); err != nil {
				slog.Warn("correo: no se pudo comprobar los dominios; el aviso espera", "usuario", r.handle, "error", err)
				continue
			} else if held {
				gone = append(gone, e)
				continue
			}
			for _, p := range e.needs {
				ok, err := readers.UserSees(ctx, r.user, e.kind, p)
				if err != nil {
					slog.Warn("correo: no se pudo comprobar el permiso; el aviso espera", "usuario", r.handle, "error", err)
					continue entries
				}
				if !ok {
					gone = append(gone, e)
					continue entries
				}
			}
			if ok, err := m.sigueEnPie(ctx, readers, r.user, e); err != nil {
				slog.Warn("correo: no se pudo comprobar el acceso; el aviso espera", "usuario", r.handle, "error", err)
				continue
			} else if !ok {
				gone = append(gone, e)
				continue
			}
			list = append(list, e)
		}
		// Lo que ya no puede leer no saldrá nunca: se da por cerrado.
		if err := m.markSent(ctx, gone); err != nil {
			return sent, err
		}
		if len(list) == 0 || !m.ripe(r.last, list) {
			continue
		}
		class, devolver := ClassActivity, func() {}
		account := func(e entry) bool { return e.category == CatAccount }
		if slices.ContainsFunc(list, account) {
			back, fits, err := m.take(ctx, capKey{key: "correo:cuenta:" + r.user.String(), window: oneDay, max: accountPerDay})
			if err != nil {
				return sent, err
			}
			if fits {
				class, devolver = ClassSecurity, back // no se queda detrás del cupo de la actividad
			} else if list = slices.DeleteFunc(list, account); len(list) == 0 {
				continue // queda pendiente y en la web
			}
		}
		near := false
		if class == ClassActivity { // lo de la cuenta tiene su propio tope (accountPerDay) y los de seguridad no pasan por aquí
			asks := slices.ContainsFunc(list, func(e entry) bool { return !e.informa })
			back, top, fits, err := m.hourSlot(ctx, r.user, asks)
			if err != nil {
				return sent, err
			}
			if !fits {
				held++
				continue // queda pendiente, sale junto cuando pase la hora, y todo está ya en la web
			}
			daily := devolver
			devolver, near = func() { daily(); back() }, top
		}
		subject, body, unsubscribe := m.compose(in(r.user), r, list)
		if near {
			body += "\n" + textos.EnjambreAgentesCorreoCupoHora.T(in(r.user), m.Cfg.PerHour, m.Cfg.BaseURL+"/avisos") + "\n"
		}
		err = m.deliver(in(r.user), class, r.email, subject, body, unsubscribe, hiloDe(list))
		if errors.Is(err, ErrDailyLimit) {
			deferred++
		}
		if err != nil {
			devolver()
		}
		if !tratado(err, r.handle) {
			continue
		}
		if merr := m.markSent(ctx, list); merr != nil {
			return sent, merr
		}
		if err != nil {
			continue
		}
		mark, cancel := anotar(ctx)
		if err := m.Q.TouchNoticeMail(mark, store.TouchNoticeMailParams{UserID: r.user, At: pgtype.Timestamptz{Time: m.now(), Valid: true}}); err != nil {
			slog.Warn("correo: no se pudo anotar el último envío", "usuario", r.handle, "error", err)
		}
		cancel()
		sent++
	}
	if deferred > 0 {
		slog.Info("correo: avisos aplazados por el cupo del día", "personas", deferred)
	}
	if held > 0 {
		slog.Debug("correo: avisos que esperan por el tope por hora", "personas", held)
	}
	return sent, nil
}

// ripe dice si ya toca escribir: la ventana junta lo que llega seguido y separa dos correos a la misma persona.
func (m *Mailer) ripe(last pgtype.Timestamptz, list []entry) bool {
	if m.Cfg.Window <= 0 {
		return true
	}
	now := m.now()
	if last.Valid && now.Sub(last.Time) < m.Cfg.Window {
		return false
	}
	return slices.ContainsFunc(list, func(e entry) bool { return now.Sub(e.since) >= m.Cfg.Window })
}

func (m *Mailer) markSent(ctx context.Context, list []entry) error {
	mark, cancel := anotar(ctx)
	defer cancel()
	var notices []uuid.UUID
	var failed []error // lo que quede sin marcar se reenvía: se intenta marcar todo lo demás
	for _, e := range list {
		if e.id == 0 {
			notices = append(notices, e.noticeID)
			continue
		}
		if err := m.Q.MarkEmailed(mark, store.MarkEmailedParams{ID: e.id, Seen: pgtype.Timestamptz{Time: e.since, Valid: true}, Lands: e.lands, Reverted: e.reverted}); err != nil {
			failed = append(failed, err)
		}
	}
	if len(notices) > 0 {
		if err := m.Q.MarkNoticeMailDone(mark, notices); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// names dice si el texto ya nombra ese «organización/proyecto» (los avisos en vivo lo llevan en el título), para no ponerlo
// dos veces. «org/app» no cuenta dentro de «org/app-web».
func names(text, project string) bool {
	slug := func(c byte) bool {
		return c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	for i := 0; project != ""; {
		j := strings.Index(text[i:], project)
		if j < 0 {
			break
		}
		from, to := i+j, i+j+len(project)
		if (from == 0 || !slug(text[from-1])) && (to == len(text) || !slug(text[to])) {
			return true
		}
		i = from + 1
	}
	return false
}

// WithProject antepone «organización/proyecto» a un título que no lo nombra ya. Lo usan el correo y el teléfono: fuera de
// jighub no hay una fila al lado que diga de qué proyecto es.
func WithProject(project, title string) string {
	if project == "" || names(title, project) {
		return title
	}
	return project + " · " + title
}

func writeEntry(b *strings.Builder, project, title, body, link string, actions ...string) {
	b.WriteString("• " + WithProject(project, title) + "\n")
	if body = strings.TrimSpace(body); body != "" {
		b.WriteString("  " + strings.ReplaceAll(body, "\n", "\n  ") + "\n")
	}
	if link != "" {
		b.WriteString("  " + avisoref.Marked(link) + "\n")
	}
	for _, a := range actions {
		b.WriteString("  " + a + "\n")
	}
	b.WriteString("\n")
}

// mailSubject nombra siempre los proyectos de lo que lleva el correo.
func mailSubject(ctx context.Context, list []entry) string {
	var projects []string
	for _, e := range list {
		if e.project != "" && !slices.Contains(projects, e.project) {
			projects = append(projects, e.project)
		}
	}
	if len(list) == 1 {
		switch e := list[0]; {
		case e.project == "":
			return "jighub: " + e.title
		case names(e.title, e.project):
			return e.title
		default:
			return e.project + ": " + e.title
		}
	}
	count := textos.EnjambreAgentesCorreoAvisos.T(ctx, len(list))
	switch len(projects) {
	case 0:
		return textos.EnjambreAgentesCorreoParaTi.T(ctx, count)
	case 1:
		return textos.EnjambreAgentesCorreoParaTiEn.T(ctx, projects[0], count)
	case 2:
		return textos.EnjambreAgentesCorreoEnDos.T(ctx, count, projects[0], projects[1])
	}
	return textos.EnjambreAgentesCorreoEnVarios.T(ctx, count, projects[0]+", "+projects[1], len(projects)-2)
}

// compose arma el asunto, el cuerpo y la dirección de baja de un correo de avisos. La cabecera da de baja de la categoría del
// correo, o de todo si lleva varias; el cuerpo ofrece cada una por separado.
func (m *Mailer) compose(ctx context.Context, r *recipient, list []entry) (subject, body, unsubscribe string) {
	var shown []entry
	seen := map[string]bool{}
	var cats []string
	proposals := map[string]bool{} // las propuestas que ya traen su aviso
	for _, e := range list {
		if e.tipo == string(KindProposal) {
			proposals[e.link] = true
		}
	}
	for _, e := range list {
		if !slices.Contains(cats, e.category) {
			cats = append(cats, e.category)
		}
		if e.repeats != "" && proposals[e.repeats] {
			continue
		}
		if e.same != "" {
			if seen[e.same] {
				continue
			}
			seen[e.same] = true
		}
		shown = append(shown, e)
	}
	cats = slices.DeleteFunc(cats, func(c string) bool { return c == CatAccount }) // no tiene baja
	// Lo que pide a la persona va delante de lo que solo cuenta algo, y lo repetido va junto.
	slices.SortStableFunc(shown, func(a, b entry) int {
		if a.informa == b.informa {
			return 0
		} else if b.informa {
			return -1
		}
		return 1
	})
	packed := groupEntries(ctx, m.Cfg.BaseURL, shown)
	titled := shown // el asunto cuenta los avisos, no las entradas
	if len(packed) == 1 {
		titled = packed
	}
	var b strings.Builder
	b.WriteString(textos.EnjambreAgentesCorreoHola.T(ctx, r.name) + "\n\n")
	for i, e := range packed {
		if i == maxEntries {
			b.WriteString(overflow(ctx, m.Cfg.BaseURL, packed[maxEntries:]))
			break
		}
		writeEntry(&b, e.project, e.title, e.body, e.link, e.actions...)
	}
	if len(cats) == 0 {
		b.WriteString(textos.EnjambreAgentesPorCuenta.T(ctx) + "\n")
		return mailSubject(ctx, titled), b.String(), ""
	}
	switch {
	case slices.Contains(cats, CatToday) && !slices.ContainsFunc(cats, func(c string) bool { return c != CatToday && c != CatDigest }):
		b.WriteString(textos.EnjambreAgentesPorHoy.T(ctx) + "\n")
	case len(cats) == 1 && cats[0] == CatInvite:
		b.WriteString(textos.EnjambreAgentesPorInvitacion.T(ctx) + "\n")
	case len(cats) == 1 && cats[0] == CatExpiry:
		b.WriteString(textos.EnjambreAgentesPorCaducidad.T(ctx) + "\n")
	case len(cats) == 1 && cats[0] == CatFollow:
		b.WriteString(textos.EnjambreAgentesPorSeguido.T(ctx) + "\n")
	case slices.ContainsFunc(cats, func(c string) bool { return slices.Contains(PersonalCategories, c) }):
		b.WriteString(textos.EnjambreAgentesPorPersonal.T(ctx))
		if slices.Contains(cats, CatFollow) {
			b.WriteString(textos.EnjambreAgentesPorPersonalMas.T(ctx))
		}
		b.WriteString(".\n")
	case slices.Contains(cats, CatDigest) && len(cats) == 1:
		b.WriteString(textos.EnjambreAgentesPorResumen.T(ctx) + "\n")
	default:
		b.WriteString(textos.EnjambreAgentesPorOperacion.T(ctx) + "\n")
	}
	link := func(cat string) string {
		return m.Cfg.BaseURL + UnsubscribePath + "?t=" + UnsubscribeToken(m.Cfg.UnsubKey, r.user, cat)
	}
	b.WriteString("\n" + textos.EnjambreAgentesCorreoBaja.T(ctx) + "\n")
	for _, c := range cats {
		b.WriteString("  " + CategoryLabel(ctx, c) + ": " + link(c) + "\n")
	}
	header := cats[0]
	if len(cats) > 1 {
		header = CatAll
		b.WriteString("  " + CategoryLabel(ctx, CatAll) + ": " + link(CatAll) + "\n")
	}
	b.WriteString(textos.EnjambreAgentesCorreoElige.T(ctx, m.Cfg.BaseURL+"/ajustes/avisos") + "\n")
	return mailSubject(ctx, titled), b.String(), link(header)
}
