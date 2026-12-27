// Package wiki es la wiki de un proyecto (docs/diseno/WIKI.md): páginas en Markdown con historia, guardadas en la base de
// jighub y no en jig para que se puedan eliminar de verdad. El texto de una página es la descripción de un sujeto de la
// conversación (conv/wiki.go); aquí van los permisos, los títulos, las direcciones, el porqué de cada versión y las
// imágenes. Web, API y MCP pasan por este servicio: cada método recibe quién pide y comprueba lo que puede.
package wiki

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/hechos"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/udiff"
)

// Topes de la wiki.
const (
	MaxBody       = conv.DocMax
	MaxPages      = 500
	MaxTitle      = 120 // caracteres
	MaxNote       = 200 // caracteres
	MaxImages     = 500
	MaxImageBytes = 200 << 20 // por proyecto
	PageSize      = 30        // versiones por tanda de la historia
	maxAliases    = 20        // direcciones viejas que redirigen, por página
	minSearch     = 2
	maxSearch     = 100
)

// Error es un rechazo que se le muestra tal cual a quien lo pidió; Status es el código HTTP que le corresponde. Los topes de
// ritmo y de espacio no son de este tipo: salen como los de cualquier otro texto (accounts.Error, quota.Exceeded).
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

// translated son los dos idiomas de los rechazos fijos; Msg es siempre el español, que es lo que leen la API y jh. Solo se
// escribe al arrancar.
var translated = map[*Error]idioma.Texto{}

func newError(status int, t idioma.Texto) *Error {
	e := &Error{status, t.En(idioma.ES)}
	translated[e] = t
	return e
}

// counted es un texto cuyo número es fijo.
func counted(t idioma.Con1[int], n int) idioma.Texto {
	return idioma.Nuevo(t.T(idioma.Con(context.Background(), string(idioma.EN)), n), t.T(idioma.Con(context.Background(), string(idioma.ES)), n))
}

// Mensaje es el rechazo en el idioma de quien lo lee en la web.
func (e *Error) Mensaje(ctx context.Context) string {
	if t, ok := translated[e]; ok {
		return t.T(ctx)
	}
	return e.Msg
}

var (
	ErrNotFound    = newError(http.StatusNotFound, textos.IssuesDWikiErrNoExiste)
	ErrGone        = newError(http.StatusNotFound, textos.IssuesDWikiErrSinTexto)
	ErrLogin       = newError(http.StatusUnauthorized, textos.IssuesDWikiErrEntra)
	ErrForbidden   = newError(http.StatusForbidden, textos.IssuesDWikiErrRol)
	ErrMaintainers = newError(http.StatusForbidden, textos.IssuesDWikiErrSoloMantiene)
	ErrArchived    = newError(http.StatusForbidden, textos.IssuesDWikiErrArchivado)
	ErrReadOnly    = newError(http.StatusForbidden, textos.IssuesDWikiErrSoloLectura)
	ErrBlocked     = newError(http.StatusForbidden, textos.IssuesDWikiErrLimitado)
	ErrStale       = newError(http.StatusConflict, textos.IssuesDWikiErrChoque)
	ErrTaken       = newError(http.StatusConflict, textos.IssuesDWikiErrOcupada)
	ErrTooMany     = newError(http.StatusConflict, counted(textos.IssuesDWikiErrLlena, MaxPages))
	ErrImagesFull  = newError(http.StatusConflict, textos.IssuesDWikiErrImagenesLleno)
	ErrTitle       = newError(http.StatusUnprocessableEntity, textos.IssuesDWikiErrTitulo)
	ErrEmpty       = newError(http.StatusUnprocessableEntity, textos.IssuesDWikiErrVacia)
	ErrTooLong     = newError(http.StatusUnprocessableEntity, textos.IssuesDWikiErrLarga)
	ErrNote        = newError(http.StatusUnprocessableEntity, textos.IssuesDWikiErrMotivo)
	ErrText        = newError(http.StatusUnprocessableEntity, textos.IssuesDWikiErrUtf8)

	errWhoEdits   = newError(http.StatusForbidden, textos.IssuesDWikiErrQuienEdita)
	errAgentOpens = newError(http.StatusForbidden, textos.IssuesDWikiErrAgenteAbre)
)

// Who es quién pide: la cuenta y el actor con el que se deciden los permisos (con el alcance de su token, si lo usa). El
// visitante sin cuenta es Who{Actor: authz.Anonymous()}.
type Who struct {
	User  store.User
	Actor authz.Actor
}

func (w Who) conv() conv.Actor {
	a := conv.User(w.User.ID, w.User.Handle)
	if w.User.Kind == "agent" {
		a.Kind = "agent"
	}
	return a
}

// Room es el tope de espacio del dueño (espacio.Service); nil: sin tope.
type Room interface {
	ReserveStorage(ctx context.Context, q store.Querier, org uuid.UUID, add int64, insert func(context.Context, store.Querier) error) error
}

// Service es la wiki.
type Service struct {
	q     store.Querier
	conv  *conv.Service
	authz *authz.Authorizer
	com   *community.Service
	Room  Room
}

// New arma el servicio sobre el de conversación, que guarda los textos y cobra los topes.
func New(q store.Querier, c *conv.Service, az *authz.Authorizer, com *community.Service) *Service {
	return &Service{q: q, conv: c, authz: az, com: com}
}

// Access dice qué puede hacer quien mira. Why es por qué no puede editar (nil si puede).
type Access struct {
	Edit       bool
	Why        error
	Moderator  bool // ve lo oculto y puede borrar imágenes ajenas
	Maintainer bool // además cambia quién edita
}

// Access lee lo que puede hacer who en la wiki de p.
func (s *Service) Access(ctx context.Context, p store.Project, who Who) (Access, error) {
	a := Access{Moderator: s.moderator(ctx, p, who)}
	a.Maintainer = a.Moderator && frozen(p) == nil
	err := s.canEdit(ctx, p, who)
	var we *Error
	switch {
	case err == nil:
		a.Edit = true
	case errors.As(err, &we):
		a.Why = err
	default:
		return a, err
	}
	return a, nil
}

func (s *Service) canRead(ctx context.Context, p store.Project, who Who) error {
	if !s.authz.Can(ctx, who.Actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return ErrNotFound
	}
	return nil
}

// frozen es por qué la wiki de p no admite escritura: el proyecto archivado o la sección en solo lectura. nil: la admite.
func frozen(p store.Project) error {
	if p.ArchivedAt.Valid {
		return ErrArchived
	}
	if secciones.ReadOnly(p, secciones.Wiki) {
		return ErrReadOnly
	}
	return nil
}

// canEdit es la única puerta de las escrituras: sin archivar, con cuenta, con rol de escritura (o de mantenedor, si el
// proyecto lo pide) y sin un bloqueo. Se llama con lo recibido ya entero.
func (s *Service) canEdit(ctx context.Context, p store.Project, who Who) error {
	fresh, err := s.q.GetProjectByID(ctx, p.ID) // pudo archivarse o hacerse privado mientras llegaba el envío
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := s.canRead(ctx, fresh, who); err != nil {
		return err
	}
	if who.Actor.IsAnonymous() || who.User.ID == uuid.Nil || who.User.ID != who.Actor.ID {
		return ErrLogin
	}
	if err := frozen(fresh); err != nil {
		return err
	}
	res := authz.ProjectRes(fresh)
	if !s.authz.Can(ctx, who.Actor, authz.ProjectWiki, res) {
		return ErrForbidden
	}
	only, err := s.MaintainersOnly(ctx, p.ID)
	if err != nil {
		return err
	}
	if only {
		role, err := s.authz.ProjectRole(ctx, who.Actor, res)
		if err != nil {
			return err
		}
		if !role.AtLeast(authz.RoleMaintainer) {
			return ErrMaintainers
		}
	}
	blocked, err := s.com.BlockedInProject(ctx, p.ID, who.User)
	if err != nil {
		return err
	}
	if blocked {
		return ErrBlocked
	}
	if err := s.com.GateAs(ctx, fresh, who.User, community.ActComment, true); err != nil {
		if community.IsUser(err) {
			return &Error{http.StatusForbidden, err.Error()}
		}
		return err
	}
	return nil
}

func (s *Service) moderator(ctx context.Context, p store.Project, who Who) bool {
	return who.Actor.IsHuman() && !who.Actor.IsAnonymous() && s.authz.Can(ctx, who.Actor, authz.ProjectSettings, authz.ProjectRes(p))
}

// MaintainersOnly dice si solo quien mantiene edita la wiki.
func (s *Service) MaintainersOnly(ctx context.Context, project uuid.UUID) (bool, error) {
	set, err := s.q.GetWikiSettings(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return set.MaintainersOnly, err
}

// SetMaintainersOnly cambia quién edita la wiki. Lo decide quien mantiene el proyecto; un agente con project.settings solo
// puede cerrarla (encenderlo), no abrirla.
func (s *Service) SetMaintainersOnly(ctx context.Context, p store.Project, who Who, only bool, ip string) error {
	if who.Actor.IsAnonymous() || !s.authz.Can(ctx, who.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
		return errWhoEdits
	}
	if !only && !who.Actor.IsHuman() {
		return errAgentOpens
	}
	if err := frozen(p); err != nil {
		return err
	}
	return s.conv.DocTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.SetWikiMaintainersOnly(ctx, store.SetWikiMaintainersOnlyParams{ProjectID: p.ID, MaintainersOnly: only}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.WikiSettings, ResourceKind: "project", ResourceID: p.ID.String(),
			IP: ip, Detail: map[string]any{"maintainers_only": only}}.By(who.Actor))
	})
}

// sub es el sujeto de conversación de la página número n de p.
func sub(p store.Project, n int32) conv.Subject {
	return conv.Subject{Project: conv.Project{ID: p.ID, OrgID: p.OrgID, Slug: p.Slug}, Kind: conv.WikiKind, Key: strconv.Itoa(int(n))}
}

// Draft es lo que se escribe de una página. Note es el porqué del cambio (opcional).
type Draft struct {
	Title, Body, Note string
	// Source es el origen del que se trae la página (solo Import): quien la vuelve a traer puede completarla (Complete).
	Source string
	// Older son sus versiones anteriores, la más vieja primero, y Author quién dejó esta en el origen (solo Import): quedan en
	// la historia a ese nombre, que no es una cuenta de aquí.
	Older  []Draft
	Author string
}

// oneLine deja un texto de una línea sin caracteres invisibles; ok dice si cabe en max.
func oneLine(v string, max int) (string, bool) {
	v = strings.TrimSpace(v)
	return v, utf8.ValidString(v) && utf8.RuneCountInString(v) <= max && !strings.ContainsFunc(v, udiff.HiddenRune)
}

// clean comprueba lo escrito y lo normaliza: saltos «\n», sin líneas en blanco al principio ni espacios al final.
func clean(ctx context.Context, d Draft) (out Draft, slug string, err error) {
	title, ok := oneLine(d.Title, MaxTitle)
	if slug = md.WikiSlug(title); !ok || slug == "" {
		return out, "", ErrTitle
	}
	note, ok := oneLine(d.Note, MaxNote)
	if !ok {
		return out, "", ErrNote
	}
	body := strings.ReplaceAll(d.Body, "\r\n", "\n")
	body = strings.TrimRight(strings.TrimLeft(body, "\r\n"), " \t\r\n")
	switch {
	case !utf8.ValidString(body) || strings.ContainsRune(body, 0):
		return out, "", ErrText
	case strings.TrimSpace(body) == "":
		return out, "", ErrEmpty
	case len(body) > MaxBody:
		return out, "", ErrTooLong
	}
	if err := conv.CheckText(ctx, body); err != nil {
		return out, "", err
	}
	return Draft{Title: title, Body: body, Note: note}, slug, nil
}

// Seen es la página que quien escribe tenía delante: su id, la versión de la que partió y el título que vio. La dirección no
// basta para saber cuál es: renombrada una, otra puede ocupar el título viejo y llevar el mismo número de versión.
type Seen struct {
	Page  uuid.UUID
	Rev   int32
	Title string
}

// is dice si cur sigue siendo lo que se vio. Se pregunta con la fila bloqueada.
func (v Seen) is(cur store.WikiPage) bool {
	return cur.ID == v.Page && cur.Rev == v.Rev && cur.Title == v.Title
}

func unique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// Create crea una página y devuelve su dirección.
func (s *Service) Create(ctx context.Context, p store.Project, who Who, d Draft) (string, error) {
	if err := s.canEdit(ctx, p, who); err != nil {
		return "", err
	}
	d, slug, err := clean(ctx, d)
	if err != nil {
		return "", err
	}
	d.Body = s.conv.PinDoc(ctx, sub(p, 0), d.Body, "") // los enlaces a líneas sin @N se fijan al escribirlos
	actor := who.conv()
	var to string
	var number int32
	err = s.conv.DocTx(ctx, func(ctx context.Context, q *store.Queries) error {
		n, err := q.NextWikiNumber(ctx, p.ID) // bloquea la fila del proyecto: las altas van de una en una
		if err != nil {
			return err
		}
		have, err := q.CountWikiPages(ctx, p.ID)
		if err != nil {
			return err
		}
		if have >= MaxPages {
			return ErrTooMany
		}
		number = n
		if to, err = s.slugFor(ctx, q, p, who, slug, uuid.Nil); err != nil {
			return err
		}
		if err := q.DeleteWikiAlias(ctx, store.DeleteWikiAliasParams{ProjectID: p.ID, Slug: to}); err != nil {
			return err
		}
		saved, err := s.conv.PutDoc(ctx, q, sub(p, n), actor, d.Body)
		if err != nil {
			return err
		}
		page, err := q.InsertWikiPage(ctx, store.InsertWikiPageParams{ProjectID: p.ID, Number: n, Slug: to, Title: d.Title,
			CommentID: saved.ID, Rev: saved.Rev, SoloAuthorID: &who.User.ID})
		if err != nil {
			return err
		}
		return q.InsertWikiRevision(ctx, store.InsertWikiRevisionParams{PageID: page.ID, ProjectID: p.ID, Rev: saved.Rev, Title: d.Title,
			Slug: to, Note: d.Note, AuthorID: &who.User.ID, AuthorKind: actor.Kind, AuthorName: actor.Name})
	})
	if unique(err) {
		err = ErrTaken
	}
	if err != nil {
		return "", err
	}
	s.avisar(ctx, p, who, hechos.WikiCreated, pageData(number, to, d.Title))
	return to, nil
}

// slugFor da la dirección con la que se guarda una página cuyo título pide slug (self es su id; uuid.Nil si es nueva). Si la
// tiene otra es un choque (ErrTaken), salvo que esa esté oculta y quien pide no modere: para esa persona no existe, así que su
// petición sigue y es la suya la que lleva un final que ningún título produce por casualidad. La oculta no se toca.
func (s *Service) slugFor(ctx context.Context, q *store.Queries, p store.Project, who Who, slug string, self uuid.UUID) (string, error) {
	other, err := q.GetWikiPage(ctx, store.GetWikiPageParams{ProjectID: p.ID, Slug: slug})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && other.ID == self {
		return slug, nil
	}
	if err != nil {
		return "", err
	}
	if s.moderator(ctx, p, who) {
		return "", ErrTaken
	}
	if _, err := q.GetConvHidden(ctx, &other.CommentID); errors.Is(err, pgx.ErrNoRows) {
		return "", ErrTaken
	} else if err != nil {
		return "", err
	}
	return suffixed(slug), nil
}

// suffixed es slug con un final que ningún título produce por casualidad.
func suffixed(slug string) string {
	base := slug[:min(len(slug), 71)] // con el final, hasta los 80 de md.WikiSlug
	return strings.TrimRight(base, "-") + "-" + uuid.NewString()[:8]
}

// open lee la página que who puede tocar o mirar; una oculta solo la tiene quien modera, y para el resto no existe.
func (s *Service) open(ctx context.Context, p store.Project, who Who, slug string) (store.WikiPage, store.ConvComment, bool, error) {
	var none store.ConvComment
	page, err := s.q.GetWikiPage(ctx, store.GetWikiPageParams{ProjectID: p.ID, Slug: slug})
	if errors.Is(err, pgx.ErrNoRows) {
		return page, none, false, ErrNotFound
	}
	if err != nil {
		return page, none, false, err
	}
	c, err := s.conv.Comment(ctx, page.CommentID)
	if errors.Is(err, conv.ErrNotFound) || err == nil && c.DeletedAt.Valid {
		return page, none, false, ErrNotFound
	}
	if err != nil {
		return page, none, false, err
	}
	hidden, err := s.conv.IsHidden(ctx, c.ID)
	if err != nil {
		return page, none, false, err
	}
	if hidden && !s.moderator(ctx, p, who) {
		return page, none, false, ErrNotFound
	}
	return page, c, hidden, nil
}

// Save guarda una versión nueva de la página slug. seen es lo que tenía delante quien escribe: si en la dirección ya no está
// esa página, o no en esa versión, no se guarda nada (ErrStale). Cambiar el título cambia la dirección y la vieja redirige.
// Devuelve la dirección.
func (s *Service) Save(ctx context.Context, p store.Project, who Who, slug string, seen Seen, d Draft) (string, error) {
	if err := s.canEdit(ctx, p, who); err != nil {
		return "", err
	}
	d, fromTitle, err := clean(ctx, d)
	if err != nil {
		return "", err
	}
	page, before, hidden, err := s.open(ctx, p, who, slug)
	if err != nil {
		return "", err
	}
	d.Body = s.conv.PinDoc(ctx, sub(p, page.Number), d.Body, before.Body) // lo que ya estaba suelto se queda suelto
	actor := who.conv()
	to := page.Slug
	changed := false
	err = s.conv.DocTx(ctx, func(ctx context.Context, q *store.Queries) error {
		cur, err := q.LockWikiPage(ctx, page.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !seen.is(cur) {
			return ErrStale
		}
		now, err := q.GetComment(ctx, cur.CommentID)
		if err != nil {
			return err
		}
		to = cur.Slug
		if d.Title == cur.Title && now.Body == d.Body {
			return nil // nada cambió: ni versión nueva ni cobro
		}
		changed = true
		// La dirección solo cambia si el título pide otra que antes: cambiar mayúsculas o acentos no le quita a la página su
		// final (slugFor).
		if d.Title != cur.Title && fromTitle != md.WikiSlug(cur.Title) {
			if to, err = s.slugFor(ctx, q, p, who, fromTitle, cur.ID); err != nil {
				return err
			}
		}
		saved, err := s.conv.PutDoc(ctx, q, sub(p, cur.Number), actor, d.Body)
		if err != nil {
			return err
		}
		solo := cur.SoloAuthorID
		if solo != nil && *solo != who.User.ID {
			solo = nil
		}
		if err := q.UpdateWikiPage(ctx, store.UpdateWikiPageParams{ID: cur.ID, Slug: to, Title: d.Title, Rev: saved.Rev, SoloAuthorID: solo}); err != nil {
			return err
		}
		if err := q.InsertWikiRevision(ctx, store.InsertWikiRevisionParams{PageID: cur.ID, ProjectID: p.ID, Rev: saved.Rev, Title: d.Title,
			Slug: to, Note: d.Note, AuthorID: &who.User.ID, AuthorKind: actor.Kind, AuthorName: actor.Name}); err != nil {
			return err
		}
		if to == cur.Slug {
			return nil
		}
		if err := q.DeleteWikiAlias(ctx, store.DeleteWikiAliasParams{ProjectID: p.ID, Slug: to}); err != nil {
			return err
		}
		if err := q.PutWikiAlias(ctx, store.PutWikiAliasParams{ProjectID: p.ID, Slug: cur.Slug, PageID: cur.ID}); err != nil {
			return err
		}
		return q.TrimWikiAliases(ctx, store.TrimWikiAliasesParams{PageID: cur.ID, Keep: maxAliases})
	})
	if unique(err) {
		err = ErrTaken
	}
	if err != nil {
		return "", err
	}
	if changed && !hidden {
		s.avisar(ctx, p, who, hechos.WikiEdited, pageData(page.Number, to, d.Title))
	}
	return to, nil
}

// Restore vuelve al texto de la versión rev creando una versión nueva, con el título de ahora. seen, como en Save.
func (s *Service) Restore(ctx context.Context, p store.Project, who Who, slug string, seen Seen, rev int32) error {
	if err := s.canEdit(ctx, p, who); err != nil {
		return err
	}
	page, old, err := s.Version(ctx, p, who, slug, rev)
	// Antes que lo demás: si la dirección es ya de otra página, su versión rev no es la que se eligió.
	if page.ID != uuid.Nil && page.ID != seen.Page {
		return ErrStale
	}
	if err != nil {
		return err
	}
	if !old.Kept {
		return ErrGone
	}
	_, err = s.Save(ctx, p, who, slug, seen, Draft{Title: page.Title, Body: old.Body,
		Note: fmt.Sprintf("Vuelve a la versión del %s UTC", old.At.UTC().Format("2006-01-02 15:04"))})
	return err
}

// Delete quita la página de la wiki. Su texto queda en Ajustes → Borrado hasta que se elimine de verdad. seen, como en Save.
func (s *Service) Delete(ctx context.Context, p store.Project, who Who, slug string, seen Seen, ip string) error {
	if err := s.canEdit(ctx, p, who); err != nil {
		return err
	}
	page, c, hidden, err := s.open(ctx, p, who, slug)
	if err != nil {
		return err
	}
	byAuthor, err := s.conv.IsWriter(ctx, c, who.User.ID) // antes de abrir la transacción, como al borrar un comentario
	if err != nil {
		return err
	}
	actor := who.conv()
	err = s.conv.DocTx(ctx, func(ctx context.Context, q *store.Queries) error {
		cur, err := q.LockWikiPage(ctx, page.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !seen.is(cur) {
			return ErrStale
		}
		if err := s.conv.RetireDoc(ctx, q, cur.CommentID, actor, byAuthor); err != nil {
			return err
		}
		if err := q.DeleteWikiPage(ctx, cur.ID); err != nil {
			return err
		}
		// Sin el título: la auditoría no se puede borrar.
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.WikiPageDelete, ResourceKind: "project", ResourceID: p.ID.String(),
			IP: ip, Detail: map[string]any{"page": cur.Number}}.By(who.Actor))
	})
	if err == nil {
		hechos.Apuntar(ctx, s.q, p, hechos.WikiDeleted, who.Actor, nil) // sin el título
		if !hidden {
			s.avisar(ctx, p, who, hechos.WikiDeleted, map[string]any{"page": page.Number}) // tampoco aquí
		}
	}
	return err
}

// sorted ordena las direcciones: la petición de pintado es la clave de su caché y md busca en ellas por mitades.
func sorted(v []string) []string {
	slices.Sort(v)
	return v
}
