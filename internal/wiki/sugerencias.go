package wiki

// Sugerencias a la wiki: quien la lee y no puede editarla (gente de fuera, un agente) propone un cambio o una página nueva;
// quien mantiene mira la diferencia y la acepta (versión nueva firmada por quien sugirió) o la rechaza con motivo. Apagado por
// omisión y lo enciende una persona. Rigen los bloqueos, los límites de interacción y el ritmo de lo que se escribe, más un
// tope de abiertas por cuenta. Las ve quien las escribió y quien mantiene; con la página oculta o borrada no se enseña su
// texto a quien no modera. El texto vive solo en wiki_suggestions, así que borrarlo lo borra de verdad.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/hechos"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Estados de una sugerencia.
const (
	SuggestionOpen      = "abierta"
	SuggestionAccepted  = "aceptada"
	SuggestionRejected  = "rechazada"
	SuggestionWithdrawn = "retirada"
)

// Topes de las sugerencias.
const (
	MaxSuggestionsOutsider = 5   // abiertas a la vez por cuenta sin rol, contando a sus agentes
	MaxSuggestionsMember   = 20  // con rol en el proyecto
	MaxSuggestionsOpen     = 200 // abiertas en todo el proyecto
	MaxReason              = 500 // caracteres del motivo de un rechazo
	keptDecided            = 200 // resueltas que se conservan por proyecto
	listedSuggestions      = 200
)

// KindSuggestion es el tipo de los avisos de sugerencias en la bandeja.
const KindSuggestion = "wiki-sugerencia"

var (
	ErrNoSuggestion   = refusal(http.StatusNotFound, textos.RevisionTroncoWikiNoExiste)
	ErrSuggestionsOff = refusal(http.StatusForbidden, textos.RevisionTroncoWikiApagadas)
	ErrSuggestLogin   = refusal(http.StatusUnauthorized, textos.RevisionTroncoWikiEntra)
	ErrCanEdit        = refusal(http.StatusConflict, textos.RevisionTroncoWikiPuedesEditar)
	ErrSuggestScope   = refusal(http.StatusForbidden, textos.RevisionTroncoWikiPermiso)
	ErrSameAsPage     = refusal(http.StatusUnprocessableEntity, textos.RevisionTroncoWikiIgual)
	ErrPageExists     = refusal(http.StatusConflict, textos.RevisionTroncoWikiYaHayPagina)
	ErrPageMoved      = refusal(http.StatusConflict, textos.RevisionTroncoWikiCambioAlEscribir)
	ErrDecides        = refusal(http.StatusForbidden, textos.RevisionTroncoWikiResuelveMantiene)
	ErrDecided        = refusal(http.StatusConflict, textos.RevisionTroncoWikiYaResuelta)
	ErrSuggestionGone = refusal(http.StatusConflict, textos.RevisionTroncoWikiPaginaNoEsta)
	ErrSuggestionOld  = refusal(http.StatusConflict, textos.RevisionTroncoWikiPaginaCambio)
	ErrReason         = refusal(http.StatusUnprocessableEntity, textos.RevisionTroncoWikiMotivo)
	ErrSwitchPerson   = refusal(http.StatusForbidden, textos.RevisionTroncoWikiEnciendePersona)
	ErrSwitch         = refusal(http.StatusForbidden, textos.RevisionTroncoWikiEnciendeMantiene)
)

// fixedTexts es un *Error (errors.As lo encuentra) con su texto en los dos idiomas, para idioma.Mensaje.
type fixedTexts struct {
	e    *Error
	text idioma.Texto
}

func (t fixedTexts) Error() string       { return t.e.Msg }
func (t fixedTexts) Unwrap() error       { return t.e }
func (t fixedTexts) Texto() idioma.Texto { return t.text }

func refusal(status int, text idioma.Texto) error {
	return fixedTexts{&Error{status, text.En(idioma.ES)}, text}
}

// said es como fixedTexts para un texto con datos, que idioma.Mensaje no puede armar: lo dice Message.
type said struct {
	e   *Error
	say func(context.Context) string
}

func (s *said) Error() string { return s.e.Msg }
func (s *said) Unwrap() error { return s.e }

// Message es lo que la web le enseña a una persona de un fallo de la wiki, en el idioma de ctx.
func Message(ctx context.Context, err error) string {
	var own *said
	if errors.As(err, &own) {
		return own.say(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

// Suggestion es una sugerencia vista por quien la pide.
type Suggestion struct {
	Number      int32
	New         bool   // propone una página nueva
	Slug        string // dirección de la página de ahora
	PageTitle   string
	BaseRev     int32 // versión que vio quien sugirió
	BaseTitle   string
	Rev         int32 // versión vigente
	Title       string
	Body        string // solo al leer una
	Current     string // texto vigente de la página, solo al leer una
	Note        string
	AuthorID    *uuid.UUID
	By          string
	ByKind      string
	State       string
	Reason      string
	DecidedBy   string
	DecidedAt   *time.Time
	AcceptedRev int32
	At          time.Time
	Mine        bool
	Stale       bool // la página cambió desde que se sugirió
	Gone        bool // la página se borró
	Withheld    bool // oculta o borrada: no se enseña su texto
}

// SuggestionsOn dice si el proyecto admite sugerencias.
func (s *Service) SuggestionsOn(ctx context.Context, project uuid.UUID) (bool, error) {
	var on bool
	err := s.conv.Pool().QueryRow(ctx, `SELECT suggestions_on FROM wiki_settings WHERE project_id = $1`, project).Scan(&on)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return on, err
}

// SetSuggestions enciende o apaga las sugerencias. Encender es de una persona que mantiene el proyecto; apagar, también de un
// agente con project.settings.
func (s *Service) SetSuggestions(ctx context.Context, p store.Project, who Who, on bool, ip string) error {
	if who.Actor.IsAnonymous() || !s.authz.Can(ctx, who.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
		return ErrSwitch
	}
	if on && !who.Actor.IsHuman() {
		return ErrSwitchPerson
	}
	if err := frozen(p); err != nil {
		return err
	}
	return s.conv.Tx(ctx, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		if _, err := tx.Exec(ctx, `INSERT INTO wiki_settings (project_id, suggestions_on) VALUES ($1, $2)
			ON CONFLICT (project_id) DO UPDATE SET suggestions_on = EXCLUDED.suggestions_on`, p.ID, on); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.WikiSettings, ResourceKind: "project", ResourceID: p.ID.String(),
			IP: ip, Detail: map[string]any{"suggestions_on": on}}.By(who.Actor))
	})
}

// CanSuggest dice si who puede sugerir en la wiki de p; nil: puede.
func (s *Service) CanSuggest(ctx context.Context, p store.Project, who Who) error {
	_, _, err := s.suggester(ctx, p, who)
	return err
}

// suggester es la puerta de las sugerencias: devuelve el proyecto recién leído y si la cuenta tiene un rol en él.
func (s *Service) suggester(ctx context.Context, p store.Project, who Who) (store.Project, bool, error) {
	fresh, err := s.q.GetProjectByID(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return fresh, false, ErrNotFound
	}
	if err != nil {
		return fresh, false, err
	}
	if err := s.canRead(ctx, fresh, who); err != nil {
		return fresh, false, err
	}
	if who.Actor.IsAnonymous() || who.User.ID == uuid.Nil || who.User.ID != who.Actor.ID {
		return fresh, false, ErrSuggestLogin
	}
	if err := frozen(fresh); err != nil {
		return fresh, false, err
	}
	on, err := s.SuggestionsOn(ctx, fresh.ID)
	if err != nil {
		return fresh, false, err
	}
	if !on {
		return fresh, false, ErrSuggestionsOff
	}
	switch err := s.canEdit(ctx, fresh, who); {
	case err == nil:
		return fresh, false, ErrCanEdit
	case !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrMaintainers):
		return fresh, false, err
	}
	res := authz.ProjectRes(fresh)
	if !s.authz.Can(ctx, who.Actor, authz.ProjectComment, res) {
		return fresh, false, ErrSuggestScope
	}
	blocked, err := s.com.BlockedInProject(ctx, fresh.ID, who.User)
	if err != nil {
		return fresh, false, err
	}
	if blocked {
		return fresh, false, ErrBlocked
	}
	member, err := s.authz.HasRole(ctx, who.Actor, res)
	if err != nil {
		return fresh, false, err
	}
	if err := s.com.GateAs(ctx, fresh, who.User, community.ActPropose, member); err != nil {
		if community.IsUser(err) {
			return fresh, false, &Error{http.StatusForbidden, err.Error()}
		}
		return fresh, false, err
	}
	return fresh, member, nil
}

// Suggest guarda una sugerencia y devuelve su número. Sin slug es una página nueva; con él, base es la versión de la que se
// partió. En el borrador, el título vacío de un cambio es el de la página.
func (s *Service) Suggest(ctx context.Context, p store.Project, who Who, slug string, base int32, d Draft) (int32, error) {
	p, member, err := s.suggester(ctx, p, who)
	if err != nil {
		return 0, err
	}
	var pageID *uuid.UUID
	var baseTitle, before string
	var page store.WikiPage
	if slug != "" {
		found, c, hidden, err := s.open(ctx, p, who, slug)
		if err != nil {
			return 0, err
		}
		if hidden {
			return 0, ErrNotFound
		}
		page, before, baseTitle, pageID = found, c.Body, found.Title, &found.ID
		if base != page.Rev {
			return 0, ErrPageMoved
		}
		if strings.TrimSpace(d.Title) == "" {
			d.Title = page.Title
		}
	}
	d, fromTitle, err := clean(ctx, d)
	if err != nil {
		return 0, err
	}
	if pageID != nil {
		if d.Title == page.Title && d.Body == before {
			return 0, ErrSameAsPage
		}
	} else {
		base = 0
		_, _, hidden, err := s.open(ctx, p, who, fromTitle)
		switch {
		case err == nil && !hidden:
			return 0, ErrPageExists
		case err != nil && !errors.Is(err, ErrNotFound):
			return 0, err
		}
	}
	limit := MaxSuggestionsMember
	if !member {
		limit = MaxSuggestionsOutsider
		// Los topes de propuestas abiertas que ya rigen para lo de fuera bajan también este.
		for _, c := range []int{s.com.OutsiderProposalCap(ctx, p, who.User), s.com.OutsiderOrgProposalCap(ctx, p, who.User)} {
			if c > 0 && c < limit {
				limit = c
			}
		}
	}
	owner := community.Root(who.User)
	actor := who.conv()
	var number int32
	err = s.conv.Tx(ctx, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		var on bool
		// Deja la fila del proyecto bloqueada: los topes se cuentan de uno en uno.
		if err := tx.QueryRow(ctx, `INSERT INTO wiki_settings (project_id, last_suggestion) VALUES ($1, 1)
			ON CONFLICT (project_id) DO UPDATE SET last_suggestion = wiki_settings.last_suggestion + 1
			RETURNING last_suggestion, suggestions_on`, p.ID).Scan(&number, &on); err != nil {
			return err
		}
		if !on {
			return ErrSuggestionsOff
		}
		var mine, all int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE owner_id = $2), count(*) FROM wiki_suggestions
			WHERE project_id = $1 AND state = 'abierta'`, p.ID, owner).Scan(&mine, &all); err != nil {
			return err
		}
		if mine >= limit {
			say := func(ctx context.Context) string { return textos.RevisionTroncoWikiDemasiadasTuyas.T(ctx, mine) }
			return &said{&Error{http.StatusConflict, say(idioma.Con(ctx, "es"))}, say}
		}
		if all >= MaxSuggestionsOpen {
			return refusal(http.StatusConflict, textos.RevisionTroncoWikiDemasiadasProyecto)
		}
		if err := s.conv.ChargeIn(ctx, q, actor, p.ID, conv.WriteComment, len(d.Body)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO wiki_suggestions (project_id, number, page_id, base_rev, base_title, title, body, note, author_id, owner_id, author_kind, author_name)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`, p.ID, number, pageID, base, baseTitle, d.Title, d.Body, d.Note,
			who.User.ID, owner, actor.Kind, actor.Name); err != nil {
			return err
		}
		return s.trimSuggestions(ctx, tx, q, p.ID)
	})
	if err != nil {
		return 0, err
	}
	s.tellMaintainers(ctx, p, who)
	return number, nil
}

// trimSuggestions deja las últimas keptDecided resueltas y devuelve al proyecto lo que ocupaban las demás.
func (s *Service) trimSuggestions(ctx context.Context, tx pgx.Tx, q *store.Queries, project uuid.UUID) error {
	rows, err := tx.Query(ctx, `DELETE FROM wiki_suggestions WHERE project_id = $1 AND number IN (
			SELECT number FROM wiki_suggestions WHERE project_id = $1 AND state <> 'abierta'
			ORDER BY decided_at DESC NULLS LAST, number DESC OFFSET $2)
		RETURNING author_id, octet_length(body)`, project, keptDecided)
	if err != nil {
		return err
	}
	type gone struct {
		By    *uuid.UUID
		Bytes int32
	}
	old, err := pgx.CollectRows(rows, pgx.RowToStructByPos[gone])
	if err != nil {
		return err
	}
	for _, o := range old {
		if o.By != nil && o.Bytes > 0 {
			if err := s.conv.ReleaseIn(ctx, q, project, *o.By, int(o.Bytes)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Maintains dice si who resuelve las sugerencias: quien mantiene el proyecto y puede escribir en la wiki con lo que trae.
func (s *Service) Maintains(ctx context.Context, p store.Project, who Who) (bool, error) {
	if who.Actor.IsAnonymous() || who.User.ID == uuid.Nil {
		return false, nil
	}
	res := authz.ProjectRes(p)
	if !s.authz.Can(ctx, who.Actor, authz.ProjectWiki, res) {
		return false, nil
	}
	role, err := s.authz.ProjectRole(ctx, who.Actor, res)
	return role.AtLeast(authz.RoleMaintainer), err
}

const suggestionSelect = `SELECT s.number, s.base_rev, s.base_title, s.title, s.note, s.author_id, s.owner_id, s.author_kind, s.author_name,
		s.state, s.reason, s.decided_name, s.decided_at, s.accepted_rev, s.created_at, p.slug, p.title, p.rev, p.comment_id,
		(p.deleted_at IS NOT NULL),
		EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = p.comment_id AND m.kind = 'hidden')
	FROM wiki_suggestions s LEFT JOIN wiki_pages p ON p.id = s.page_id`

// scanSuggestion lee una fila de suggestionSelect y quita lo que quien mira no debe ver. comment es el texto de la página.
func scanSuggestion(row pgx.Row, who Who, moderator bool) (v Suggestion, comment *uuid.UUID, err error) {
	var owner uuid.UUID
	var slug, title *string
	var rev *int32
	var deleted, hidden bool
	if err = row.Scan(&v.Number, &v.BaseRev, &v.BaseTitle, &v.Title, &v.Note, &v.AuthorID, &owner, &v.ByKind, &v.By,
		&v.State, &v.Reason, &v.DecidedBy, &v.DecidedAt, &v.AcceptedRev, &v.At, &slug, &title, &rev, &comment, &deleted, &hidden); err != nil {
		return v, nil, err
	}
	v.Mine = v.AuthorID != nil && *v.AuthorID == who.User.ID || who.Actor.IsHuman() && owner == who.User.ID
	v.New = v.BaseRev == 0
	if slug != nil && title != nil && rev != nil {
		v.Slug, v.PageTitle, v.Rev = *slug, *title, *rev
		v.Stale = !v.New && v.Rev != v.BaseRev
	}
	v.Gone = deleted
	if deleted {
		v.Slug = ""
	}
	if (deleted || hidden) && !moderator {
		v.Withheld = true
		v.Title, v.Note, v.BaseTitle, v.Slug, v.PageTitle, v.Reason = "", "", "", "", "", ""
		comment = nil
	}
	return v, comment, nil
}

// Suggestions son las sugerencias que who puede ver: todas si mantiene, y si no las suyas. state vacío: todas. Sin el texto.
func (s *Service) Suggestions(ctx context.Context, p store.Project, who Who, state string) ([]Suggestion, error) {
	if err := s.canRead(ctx, p, who); err != nil {
		return nil, err
	}
	if who.Actor.IsAnonymous() || who.User.ID == uuid.Nil {
		return nil, ErrSuggestLogin
	}
	all, err := s.Maintains(ctx, p, who)
	if err != nil {
		return nil, err
	}
	rows, err := s.conv.Pool().Query(ctx, suggestionSelect+`
		WHERE s.project_id = $1 AND ($2::boolean OR s.author_id = $3 OR ($4::boolean AND s.owner_id = $3)) AND ($5::text = '' OR s.state = $5::text)
		ORDER BY (s.state = 'abierta') DESC, s.number DESC LIMIT $6`, p.ID, all, who.User.ID, who.Actor.IsHuman(), state, listedSuggestions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	moderator := s.moderator(ctx, p, who)
	var out []Suggestion
	for rows.Next() {
		v, _, err := scanSuggestion(rows, who, moderator)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Suggestion lee una, con su texto y el vigente de la página. La ve quien la escribió y quien mantiene.
func (s *Service) Suggestion(ctx context.Context, p store.Project, who Who, n int32) (Suggestion, error) {
	var none Suggestion
	if err := s.canRead(ctx, p, who); err != nil {
		return none, err
	}
	if who.Actor.IsAnonymous() || who.User.ID == uuid.Nil {
		return none, ErrSuggestLogin
	}
	v, comment, err := scanSuggestion(s.conv.Pool().QueryRow(ctx, suggestionSelect+` WHERE s.project_id = $1 AND s.number = $2`, p.ID, n),
		who, s.moderator(ctx, p, who))
	if errors.Is(err, pgx.ErrNoRows) {
		return none, ErrNoSuggestion
	}
	if err != nil {
		return none, err
	}
	all, err := s.Maintains(ctx, p, who)
	if err != nil {
		return none, err
	}
	if !all && !v.Mine {
		return none, ErrNoSuggestion
	}
	if v.Withheld {
		return v, nil
	}
	if err := s.conv.Pool().QueryRow(ctx, `SELECT body FROM wiki_suggestions WHERE project_id = $1 AND number = $2`, p.ID, n).Scan(&v.Body); err != nil {
		return none, err
	}
	if comment != nil && !v.Gone {
		c, err := s.conv.Comment(ctx, *comment)
		if err != nil {
			return none, err
		}
		v.Current = c.Body
	}
	return v, nil
}

// OpenSuggestions cuenta las abiertas que who puede ver.
func (s *Service) OpenSuggestions(ctx context.Context, p store.Project, who Who) (int, error) {
	if who.Actor.IsAnonymous() || who.User.ID == uuid.Nil {
		return 0, nil
	}
	all, err := s.Maintains(ctx, p, who)
	if err != nil {
		return 0, err
	}
	var n int
	err = s.conv.Pool().QueryRow(ctx, `SELECT count(*) FROM wiki_suggestions WHERE project_id = $1 AND state = 'abierta'
		AND ($2::boolean OR author_id = $3 OR ($4::boolean AND owner_id = $3))`, p.ID, all, who.User.ID, who.Actor.IsHuman()).Scan(&n)
	return n, err
}

// decider comprueba que who puede resolver sugerencias en p ahora.
func (s *Service) decider(ctx context.Context, p store.Project, who Who) (store.Project, error) {
	fresh, err := s.q.GetProjectByID(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return fresh, ErrNotFound
	}
	if err != nil {
		return fresh, err
	}
	if err := s.canRead(ctx, fresh, who); err != nil {
		return fresh, err
	}
	ok, err := s.Maintains(ctx, fresh, who)
	if err != nil {
		return fresh, err
	}
	if !ok {
		return fresh, ErrDecides
	}
	if err := frozen(fresh); err != nil {
		return fresh, err
	}
	return fresh, nil
}

// Accept guarda el texto sugerido como versión nueva, firmada por quien sugirió, y devuelve la dirección de la página. rev es
// la versión vigente con la que quien acepta comparó; si la página cambió desde que se sugirió, pide además overwrite.
func (s *Service) Accept(ctx context.Context, p store.Project, who Who, n, rev int32, overwrite bool) (string, error) {
	p, err := s.decider(ctx, p, who)
	if err != nil {
		return "", err
	}
	if err := s.canEdit(ctx, p, who); err != nil {
		return "", err
	}
	v, err := s.Suggestion(ctx, p, who, n)
	if err != nil {
		return "", err
	}
	switch {
	case v.State != SuggestionOpen:
		return "", ErrDecided
	case v.Withheld || v.Gone || v.AuthorID == nil:
		return "", ErrSuggestionGone
	case !v.New && rev != v.Rev:
		return "", ErrStale
	case v.Stale && !overwrite:
		return "", ErrSuggestionOld
	}
	author := *v.AuthorID
	actor := conv.User(author, v.By)
	if v.ByKind == "agent" {
		actor.Kind = "agent"
	}
	note := v.Note
	if note == "" {
		note = "Sugerencia aceptada"
	}
	var to, title string
	var number int32
	created, changed := false, false
	pinned := s.conv.PinDoc(ctx, sub(p, 0), v.Body, v.Current) // los enlaces a líneas sin @N se fijan al entrar
	err = s.conv.Tx(ctx, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		var state, body string
		var pageID *uuid.UUID
		err := tx.QueryRow(ctx, `SELECT state, body, page_id FROM wiki_suggestions WHERE project_id = $1 AND number = $2 FOR UPDATE`, p.ID, n).Scan(&state, &body, &pageID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoSuggestion
		}
		if err != nil {
			return err
		}
		if state != SuggestionOpen {
			return ErrDecided
		}
		size := len(body)
		body = pinned
		// El ritmo ya se cobró al sugerir: aquí solo cuenta lo que ocupa.
		charged := conv.Charged(ctx)
		var saved store.ConvComment
		if pageID == nil {
			created, changed, title = true, true, v.Title
			if number, err = q.NextWikiNumber(ctx, p.ID); err != nil {
				return err
			}
			have, err := q.CountWikiPages(ctx, p.ID)
			if err != nil {
				return err
			}
			if have >= MaxPages {
				return ErrTooMany
			}
			if to, err = s.slugFor(ctx, q, p, who, md.WikiSlug(title), uuid.Nil); err != nil {
				return err
			}
			if err := q.DeleteWikiAlias(ctx, store.DeleteWikiAliasParams{ProjectID: p.ID, Slug: to}); err != nil {
				return err
			}
			if saved, err = s.conv.PutDoc(charged, q, sub(p, number), actor, body); err != nil {
				return err
			}
			page, err := q.InsertWikiPage(ctx, store.InsertWikiPageParams{ProjectID: p.ID, Number: number, Slug: to, Title: title, CommentID: saved.ID, Rev: saved.Rev})
			if err != nil {
				return err
			}
			pageID = &page.ID
			if err := q.InsertWikiRevision(ctx, store.InsertWikiRevisionParams{PageID: page.ID, ProjectID: p.ID, Rev: saved.Rev, Title: title,
				Slug: to, Note: note, AuthorID: &author, AuthorKind: actor.Kind, AuthorName: actor.Name}); err != nil {
				return err
			}
		} else {
			cur, err := q.LockWikiPage(ctx, *pageID)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrSuggestionGone
			}
			if err != nil {
				return err
			}
			if cur.Rev != rev {
				return ErrStale
			}
			now, err := q.GetComment(ctx, cur.CommentID)
			if err != nil {
				return err
			}
			number, to, title = cur.Number, cur.Slug, v.Title
			if title == v.BaseTitle { // no quiso cambiar el nombre: no deshace un cambio de nombre posterior
				title = cur.Title
			}
			saved.Rev = cur.Rev
			if title != cur.Title || body != now.Body {
				changed = true
				if title != cur.Title && md.WikiSlug(title) != md.WikiSlug(cur.Title) {
					if to, err = s.slugFor(ctx, q, p, who, md.WikiSlug(title), cur.ID); err != nil {
						return err
					}
				}
				if saved, err = s.conv.PutDoc(charged, q, sub(p, cur.Number), actor, body); err != nil {
					return err
				}
				solo := cur.SoloAuthorID
				if solo != nil && *solo != author {
					solo = nil
				}
				if err := q.UpdateWikiPage(ctx, store.UpdateWikiPageParams{ID: cur.ID, Slug: to, Title: title, Rev: saved.Rev, SoloAuthorID: solo}); err != nil {
					return err
				}
				if err := q.InsertWikiRevision(ctx, store.InsertWikiRevisionParams{PageID: cur.ID, ProjectID: p.ID, Rev: saved.Rev, Title: title,
					Slug: to, Note: note, AuthorID: &author, AuthorKind: actor.Kind, AuthorName: actor.Name}); err != nil {
					return err
				}
				if to != cur.Slug {
					if err := q.DeleteWikiAlias(ctx, store.DeleteWikiAliasParams{ProjectID: p.ID, Slug: to}); err != nil {
						return err
					}
					if err := q.PutWikiAlias(ctx, store.PutWikiAliasParams{ProjectID: p.ID, Slug: cur.Slug, PageID: cur.ID}); err != nil {
						return err
					}
					if err := q.TrimWikiAliases(ctx, store.TrimWikiAliasesParams{PageID: cur.ID, Keep: maxAliases}); err != nil {
						return err
					}
				}
			}
		}
		if changed {
			if err := s.conv.StoredIn(ctx, q, p.ID, len(body)); err != nil {
				return err
			}
		}
		if err := s.conv.ReleaseIn(ctx, q, p.ID, author, size); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE wiki_suggestions SET state = 'aceptada', body = '', page_id = $3, decided_by = $4, decided_name = $5,
			decided_at = now(), accepted_rev = $6 WHERE project_id = $1 AND number = $2`, p.ID, n, pageID, who.User.ID, who.User.Handle, saved.Rev)
		return err
	})
	if unique(err) {
		err = ErrTaken
	}
	if err != nil {
		return "", err
	}
	if changed {
		kind := hechos.WikiEdited
		if created {
			kind = hechos.WikiCreated
		}
		if hidden, err := s.pageHidden(ctx, p, to); err == nil && !hidden {
			s.avisar(ctx, p, who, kind, pageData(number, to, title))
		}
	}
	s.tellAuthor(ctx, p, who, n, author, textos.RevisionTroncoWikiAvisoAceptada, textos.RevisionTroncoWikiAvisoAceptadaCuerpo.T)
	return to, nil
}

// pageHidden dice si la página de slug está oculta por moderación.
func (s *Service) pageHidden(ctx context.Context, p store.Project, slug string) (bool, error) {
	page, err := s.q.GetWikiPage(ctx, store.GetWikiPageParams{ProjectID: p.ID, Slug: slug})
	if err != nil {
		return true, err
	}
	return s.conv.IsHidden(ctx, page.CommentID)
}

// Reject cierra una sugerencia sin aplicarla, con su motivo. El texto se conserva para quien la escribió, que lo puede borrar.
func (s *Service) Reject(ctx context.Context, p store.Project, who Who, n int32, reason string) error {
	p, err := s.decider(ctx, p, who)
	if err != nil {
		return err
	}
	reason, ok := oneLine(reason, MaxReason)
	if !ok || reason == "" {
		return ErrReason
	}
	v, err := s.Suggestion(ctx, p, who, n)
	if err != nil {
		return err
	}
	tag, err := s.conv.Pool().Exec(ctx, `UPDATE wiki_suggestions SET state = 'rechazada', reason = $3, decided_by = $4, decided_name = $5, decided_at = now()
		WHERE project_id = $1 AND number = $2 AND state = 'abierta'`, p.ID, n, reason, who.User.ID, who.User.Handle)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrDecided
	}
	if v.AuthorID != nil {
		why := func(ctx context.Context) string { return textos.RevisionTroncoWikiAvisoMotivo.T(ctx, reason) }
		s.tellAuthor(ctx, p, who, n, *v.AuthorID, textos.RevisionTroncoWikiAvisoRechazada, why)
	}
	return nil
}

// Withdraw borra de verdad el texto de una sugerencia: quien la escribió (o la persona que responde por su agente), abierta o
// rechazada; una persona que mantiene, solo rechazada. Si estaba abierta queda como retirada.
func (s *Service) Withdraw(ctx context.Context, p store.Project, who Who, n int32) error {
	v, err := s.Suggestion(ctx, p, who, n)
	if err != nil {
		return err
	}
	if !s.authz.Can(ctx, who.Actor, authz.ProjectComment, authz.ProjectRes(p)) {
		return ErrSuggestScope
	}
	if !v.Mine {
		maintains, err := s.Maintains(ctx, p, who)
		if err != nil {
			return err
		}
		if !maintains || !who.Actor.IsHuman() {
			return ErrDecides
		}
		if v.State != SuggestionRejected {
			return refusal(http.StatusConflict, textos.RevisionTroncoWikiPrimeroRechaza)
		}
	}
	if v.State != SuggestionOpen && v.State != SuggestionRejected {
		return ErrDecided
	}
	return s.conv.Tx(ctx, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		var size int
		var author *uuid.UUID
		err := tx.QueryRow(ctx, `SELECT octet_length(body), author_id FROM wiki_suggestions
			WHERE project_id = $1 AND number = $2 AND state IN ('abierta', 'rechazada') FOR UPDATE`, p.ID, n).Scan(&size, &author)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDecided
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE wiki_suggestions SET title = '', body = '', note = '',
				state = CASE WHEN state = 'abierta' THEN 'retirada' ELSE state END, decided_at = coalesce(decided_at, now())
			WHERE project_id = $1 AND number = $2`, p.ID, n); err != nil {
			return err
		}
		if author == nil || size == 0 {
			return nil
		}
		return s.conv.ReleaseIn(ctx, q, p.ID, *author, size)
	})
}

// ---------- avisos dentro de jighub, sin correo y sin títulos de páginas ----------

// noticeCtx es el contexto de un aviso: sobrevive a la petición y ve las filas de la organización.
func noticeCtx(ctx context.Context, p store.Project) (context.Context, context.CancelFunc) {
	return context.WithTimeout(rls.WithOrg(context.WithoutCancel(ctx), p.OrgID), 30*time.Second)
}

// tellMaintainers deja un aviso abierto por persona y proyecto a quienes mantienen, menos a quien bloqueó a quien sugiere o
// silenció el proyecto.
func (s *Service) tellMaintainers(ctx context.Context, p store.Project, who Who) {
	ctx, cancel := noticeCtx(ctx, p)
	defer cancel()
	err := func() error {
		org, err := s.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return err
		}
		ids, err := s.q.ListProjectOwnModerators(ctx, store.ListProjectOwnModeratorsParams{OrgID: p.OrgID, Visibility: p.Visibility, ProjectID: p.ID})
		if err != nil {
			return err
		}
		name := org.Slug + "/" + p.Slug
		es, en := idioma.Con(ctx, "es"), idioma.Con(ctx, "en") // cada aviso, en el idioma de quien lo recibe
		_, err = s.conv.Pool().Exec(ctx, `INSERT INTO notifications (user_id, project_id, kind, urgency, group_key, subject, title, body, href, emailed_at)
			SELECT u.id, $2::uuid, $3::text, 'inmediata', $3::text || ':' || ($2::uuid)::text, 'sugerencias de la wiki',
				CASE coalesce(nullif(u.language, ''), $9::text) WHEN 'es' THEN $4::text ELSE $10::text END,
				CASE coalesce(nullif(u.language, ''), $9::text) WHEN 'es' THEN $5::text ELSE $11::text END, $6::text, now()
			FROM users u WHERE u.id = ANY($1::uuid[]) AND u.id <> $7::uuid
			  AND NOT EXISTS (SELECT 1 FROM user_blocks b WHERE b.blocker_id = u.id AND b.blocked_id = $8::uuid)
			  AND NOT EXISTS (SELECT 1 FROM project_subscriptions ps WHERE ps.project_id = $2::uuid AND ps.user_id = u.id AND ps.level = 'silencio')
			ON CONFLICT (user_id, group_key) WHERE group_key <> '' AND state <> 'hecha' DO UPDATE SET count = notifications.count + 1,
				title = EXCLUDED.title, body = EXCLUDED.body, href = EXCLUDED.href, updated_at = now(),
				state = CASE WHEN notifications.state = 'vista' THEN 'nueva' ELSE notifications.state END`,
			ids, p.ID, KindSuggestion, textos.RevisionTroncoWikiAvisoHayTitulo.T(es, name), textos.RevisionTroncoWikiAvisoHayCuerpo.T(es, who.User.Handle),
			"/"+name+"/wiki/-/sugerencias", who.User.ID, community.Root(who.User),
			string(idioma.Actual(idioma.Con(ctx, ""))), textos.RevisionTroncoWikiAvisoHayTitulo.T(en, name), textos.RevisionTroncoWikiAvisoHayCuerpo.T(en, who.User.Handle))
		return err
	}()
	if err != nil {
		slog.WarnContext(ctx, "wiki: no se pudo avisar de una sugerencia", "error", err)
	}
}

// tellAuthor avisa a quien sugirió de cómo quedó.
func (s *Service) tellAuthor(ctx context.Context, p store.Project, who Who, n int32, author uuid.UUID, title idioma.Con1[string], body func(context.Context) string) {
	if author == who.User.ID {
		return
	}
	ctx, cancel := noticeCtx(ctx, p)
	defer cancel()
	err := func() error {
		org, err := s.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return err
		}
		name := org.Slug + "/" + p.Slug
		u, err := s.q.GetUser(ctx, author)
		if err != nil {
			return err
		}
		lang := idioma.Con(ctx, u.Language)
		_, err = s.conv.Pool().Exec(ctx, `INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, body, href, emailed_at)
			SELECT u.id, $2::uuid, $3::text, 'inmediata', 'sugerencia ' || $4::text, $5::text, $6::text, $7::text, now()
			FROM users u WHERE u.id = $1::uuid`,
			author, p.ID, KindSuggestion, strconv.Itoa(int(n)), title.T(lang, name), body(lang), "/"+name+"/wiki/-/sugerencias/"+strconv.Itoa(int(n)))
		return err
	}()
	if err != nil {
		slog.WarnContext(ctx, "wiki: no se pudo avisar a quien sugirió", "error", err)
	}
}
