package oauthsrv

// Directorio de aplicaciones (docs/diseno/directorio-aplicaciones.md): la ficha que presenta quien tiene una aplicación, el
// visto bueno de quien administra la instalación, la búsqueda y la retirada. La instalación está en instalar.go.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/gallery"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// Estados de una ficha.
const (
	ListingDraft    = "borrador"
	ListingPending  = "pendiente"
	ListingApproved = "aprobada"
	ListingRejected = "rechazada"
)

// Category es una categoría del directorio. Label va en español; Text es el nombre en los dos idiomas.
type Category struct {
	Key, Label string
	Text       idioma.Texto
}

func category(key string, text idioma.Texto) Category {
	return Category{Key: key, Label: text.En(idioma.ES), Text: text}
}

// Categories son las categorías, en el orden en que se ofrecen. Las claves están en la migración.
var Categories = []Category{
	category("agentes", textos.CuentasOauthCategoriaAgentes),
	category("ci", textos.CuentasOauthCategoriaCI),
	category("revision", textos.CuentasOauthCategoriaRevision),
	category("planificacion", textos.CuentasOauthCategoriaPlanificacion),
	category("avisos", textos.CuentasOauthCategoriaAvisos),
	category("seguridad", textos.CuentasOauthCategoriaSeguridad),
	category("otras", textos.CuentasOauthCategoriaOtras),
}

// CategoryLabel es el nombre de una categoría; vacío si no existe.
func CategoryLabel(key string) string {
	for _, c := range Categories {
		if c.Key == key {
			return c.Label
		}
	}
	return ""
}

// CategoryText es CategoryLabel en el idioma de ctx.
func CategoryText(ctx context.Context, key string) string {
	for _, c := range Categories {
		if c.Key == key {
			return c.Text.T(ctx)
		}
	}
	return ""
}

const (
	// MaxShots es cuántas capturas admite una ficha.
	MaxShots = 5
	// DirectoryPage es cuántas fichas trae una página del directorio.
	DirectoryPage = 30
)

// ListingInput es lo que escribe quien presenta la aplicación.
type ListingInput struct {
	Summary    string
	Details    string
	Category   string
	HelpURL    string
	PrivacyURL string
	Reasons    map[string]string // alcance -> por qué lo pide
}

// Listing es la ficha como está guardada.
type Listing struct {
	ListingInput
	Status     string
	Revision   int
	ReviewNote string
	Withdrawn  string // motivo, si la aplicación está retirada de la instalación
}

// Shot es una captura, sin sus bytes.
type Shot struct {
	ID      uuid.UUID
	Alt     string
	Version string
}

// Card es una aplicación como se ve en el directorio.
type Card struct {
	Listing
	AppID       uuid.UUID
	ClientID    string
	Name        string
	Description string // la frase de la pantalla de consentimiento
	HomepageURL string
	HasLogo     bool
	OwnerUserID *uuid.UUID
	OwnerOrgID  *uuid.UUID
	Scopes      []string
	Redirects   []string
	Shots       []Shot
}

// visibleSQL es lo que hace falta para que una ficha se vea: aprobada, de una aplicación con dueño que no esté retirada ni
// suspendida. a es oauth_apps y l, app_listings.
const visibleSQL = ` l.status = 'aprobada' AND NOT a.dynamic AND NOT a.builtin
	AND NOT EXISTS (SELECT 1 FROM app_withdrawals w WHERE w.app_id = a.id)
	AND NOT EXISTS (SELECT 1 FROM account_suspensions s WHERE s.user_id = a.owner_user_id OR s.hidden->'closed' @> to_jsonb(a.owner_org_id))`

const cardColumns = `a.id, a.client_id, a.name, a.description, a.homepage_url, a.logo IS NOT NULL, a.owner_user_id, a.owner_org_id,
	a.scopes, a.redirect_uris, l.summary, l.details, l.category, l.help_url, l.privacy_url, l.reasons, l.status, l.revision, l.review_note,
	coalesce((SELECT w.reason FROM app_withdrawals w WHERE w.app_id = a.id), '')`

func scanCard(row pgx.Row) (Card, error) {
	var c Card
	err := row.Scan(&c.AppID, &c.ClientID, &c.Name, &c.Description, &c.HomepageURL, &c.HasLogo, &c.OwnerUserID, &c.OwnerOrgID,
		&c.Scopes, &c.Redirects, &c.Summary, &c.Details, &c.Category, &c.HelpURL, &c.PrivacyURL, &c.Reasons, &c.Status, &c.Revision, &c.ReviewNote, &c.Withdrawn)
	return c, err
}

// raw son las consultas escritas a mano: van por la transacción del contexto si la hay.
func (s *Service) raw() db.Joined { return db.Joined{Pool: s.pool} }

func (s *Service) shotsOf(ctx context.Context, app uuid.UUID) ([]Shot, error) {
	rows, err := s.raw().Query(ctx, `SELECT id, alt, version FROM app_screenshots WHERE app_id = $1 ORDER BY created_at, id`, app)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Shot, error) {
		var x Shot
		err := r.Scan(&x.ID, &x.Alt, &x.Version)
		return x, err
	})
}

// txDir es s.tx para lo que además usa consultas escritas a mano: dentro, raw() va por la misma transacción.
func (s *Service) txDir(ctx context.Context, fn func(ctx context.Context, q *store.Queries) error) error {
	tx, err := db.Begin(ctx, s.pool)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	inner, end := db.WithTx(ctx, tx)
	defer end()
	if err := fn(inner, store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// likePattern arma un patrón de ILIKE que busca el texto tal cual.
func likePattern(q string) string {
	if q == "" {
		return ""
	}
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q) + "%"
}

// Search busca en el directorio, por nombre. Devuelve como mucho DirectoryPage fichas y si quedan más. No hay orden por
// popularidad ni cifras: jighub no las publica.
func (s *Service) Search(ctx context.Context, q, category string, offset int) ([]Card, bool, error) {
	q = strings.TrimSpace(q)
	if utf8.RuneCountInString(q) > 80 {
		q = string([]rune(q)[:80])
	}
	if CategoryLabel(category) == "" {
		category = ""
	}
	offset = max(0, min(offset, 10_000))
	rows, err := s.raw().Query(ctx, `SELECT `+cardColumns+` FROM app_listings l JOIN oauth_apps a ON a.id = l.app_id
		WHERE `+visibleSQL+`
		AND ($1 = '' OR a.name ILIKE $1 OR l.summary ILIKE $1 OR l.details ILIKE $1)
		AND ($2 = '' OR l.category = $2)
		ORDER BY lower(a.name), a.id LIMIT $3 OFFSET $4`, likePattern(q), category, DirectoryPage+1, offset)
	if err != nil {
		return nil, false, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Card, error) { return scanCard(r) })
	if err != nil {
		return nil, false, err
	}
	if len(out) > DirectoryPage {
		return out[:DirectoryPage], true, nil
	}
	return out, false, nil
}

// Card es la ficha pública de una aplicación por su identificador de cliente. Lo que no está publicado no existe.
func (s *Service) Card(ctx context.Context, clientID string) (Card, error) {
	if len(clientID) > 100 {
		return Card{}, notFound()
	}
	c, err := scanCard(s.raw().QueryRow(ctx, `SELECT `+cardColumns+` FROM app_listings l JOIN oauth_apps a ON a.id = l.app_id
		WHERE a.client_id = $1 AND `+visibleSQL, clientID))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, notFound()
	}
	if err != nil {
		return c, err
	}
	c.Shots, err = s.shotsOf(ctx, c.AppID)
	return c, err
}

// cardByID lee la ficha esté como esté. Quien llama ya comprobó que puede verla.
func (s *Service) cardByID(ctx context.Context, app uuid.UUID) (Card, error) {
	c, err := scanCard(s.raw().QueryRow(ctx, `SELECT `+cardColumns+` FROM app_listings l JOIN oauth_apps a ON a.id = l.app_id WHERE a.id = $1`, app))
	if err != nil {
		return c, err
	}
	c.Shots, err = s.shotsOf(ctx, app)
	return c, err
}

// Listing es la ficha de una aplicación para quien la gestiona. Sin ficha guardada devuelve un borrador vacío.
func (s *Service) Listing(ctx context.Context, c accounts.Caller, appID uuid.UUID) (store.OauthApp, Card, error) {
	app, err := s.appFor(ctx, c, appID)
	if err != nil {
		return app, Card{}, err
	}
	card, err := s.cardByID(ctx, appID)
	if errors.Is(err, pgx.ErrNoRows) {
		card = Card{AppID: app.ID, ClientID: app.ClientID, Name: app.Name, Scopes: app.Scopes, Listing: Listing{Status: ListingDraft, Revision: 1, ListingInput: ListingInput{Category: "otras"}}}
		err = s.raw().QueryRow(ctx, `SELECT coalesce((SELECT reason FROM app_withdrawals WHERE app_id = $1), '')`, appID).Scan(&card.Withdrawn)
	}
	return app, card, err
}

// listingText limpia un texto de la ficha: tope de caracteres, sin controles (salvo saltos de línea si multi) ni caracteres
// que no se ven.
func listingText(label idioma.Texto, v string, limit int, multi bool) (string, error) {
	v = strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n"))
	if utf8.RuneCountInString(v) > limit {
		return v, badWith(func(ctx context.Context) string { return textos.CuentasOauthCampoLargo.T(ctx, label.T(ctx), limit) })
	}
	for _, r := range v {
		if unicode.IsControl(r) && !(multi && r == '\n') {
			return v, badWith(func(ctx context.Context) string { return textos.CuentasOauthCampoNoAdmitidos.T(ctx, label.T(ctx)) })
		}
	}
	if _, hidden := md.CopyableText(v); hidden {
		return v, badWith(func(ctx context.Context) string { return textos.CuentasOauthCampoOcultos.T(ctx, label.T(ctx)) })
	}
	return v, nil
}

func validateListing(in ListingInput, appScopes []string) (ListingInput, error) {
	var err error
	if in.Summary, err = listingText(textos.CuentasOauthCampoResumen, in.Summary, 140, false); err != nil {
		return in, err
	}
	if in.Details, err = listingText(textos.CuentasOauthCampoExplicacion, in.Details, 4000, true); err != nil {
		return in, err
	}
	if CategoryLabel(in.Category) == "" {
		return in, bad(textos.CuentasOauthEligeCategoria)
	}
	for _, f := range []struct {
		bad idioma.Texto
		v   *string
	}{{textos.CuentasOauthAyudaHTTPS, &in.HelpURL}, {textos.CuentasOauthPrivacidadHTTPS, &in.PrivacyURL}} {
		*f.v = strings.TrimSpace(*f.v)
		if *f.v != "" && validWebURL(*f.v) != nil {
			return in, bad(f.bad)
		}
	}
	reasons := map[string]string{}
	for _, sc := range appScopes {
		v, err := listingText(textos.CuentasOauthCampoMotivoPermiso, in.Reasons[sc], 200, false)
		if err != nil {
			return in, err
		}
		if v != "" {
			reasons[sc] = v
		}
	}
	in.Reasons = reasons
	return in, nil
}

// missingForDirectory dice qué le falta a la ficha para poder publicarse; vacío si nada.
func missingForDirectory(c Card) []idioma.Texto {
	var miss []idioma.Texto
	if utf8.RuneCountInString(c.Summary) < 10 {
		miss = append(miss, textos.CuentasOauthFaltaResumen)
	}
	if c.Details == "" {
		miss = append(miss, textos.CuentasOauthFaltaExplicacion)
	}
	if c.HomepageURL == "" {
		miss = append(miss, textos.CuentasOauthFaltaPagina)
	}
	if c.HelpURL == "" {
		miss = append(miss, textos.CuentasOauthFaltaAyuda)
	}
	if c.PrivacyURL == "" {
		miss = append(miss, textos.CuentasOauthFaltaPrivacidad)
	}
	for _, sc := range c.Scopes {
		if c.Reasons[sc] == "" {
			miss = append(miss, textos.CuentasOauthFaltaMotivos)
			break
		}
	}
	return miss
}

func joinTexts(ctx context.Context, list []idioma.Texto) string {
	out := make([]string, len(list))
	for i, t := range list {
		out[i] = t.T(ctx)
	}
	return strings.Join(out, ", ")
}

// SaveListing guarda la ficha. Si estaba aprobada y cambia, vuelve a pedir visto bueno (lo hace la base).
func (s *Service) SaveListing(ctx context.Context, c accounts.Caller, appID uuid.UUID, in ListingInput) error {
	app, err := s.appFor(ctx, c, appID)
	if err != nil {
		return err
	}
	in, err = validateListing(in, app.Scopes)
	if err != nil {
		return err
	}
	_, err = s.raw().Exec(ctx, `INSERT INTO app_listings (app_id, summary, details, category, help_url, privacy_url, reasons)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (app_id) DO UPDATE SET summary = EXCLUDED.summary, details = EXCLUDED.details, category = EXCLUDED.category,
			help_url = EXCLUDED.help_url, privacy_url = EXCLUDED.privacy_url, reasons = EXCLUDED.reasons, updated_at = now()`,
		appID, in.Summary, in.Details, in.Category, in.HelpURL, in.PrivacyURL, in.Reasons)
	return err
}

func (s *Service) listingAudit(ctx context.Context, c accounts.Caller, action string, app store.OauthApp, extra map[string]any) audit.Event {
	d := map[string]any{"aplicación": app.Name, "cliente": app.ClientID, "alcances": app.Scopes} // idioma: no
	for k, v := range extra {
		d[k] = v
	}
	return audit.Event{OrgID: app.OwnerOrgID, Action: action, ResourceKind: "oauth_app", ResourceID: app.ID.String(), IP: c.IP, Detail: d}.By(c.Actor)
}

// SubmitListing pide el visto bueno para que la ficha salga en el directorio.
func (s *Service) SubmitListing(ctx context.Context, c accounts.Caller, appID uuid.UUID) error {
	app, card, err := s.Listing(ctx, c, appID)
	if err != nil {
		return err
	}
	if card.Withdrawn != "" {
		return badWith(func(ctx context.Context) string { return textos.CuentasOauthRetiradaNoPublica.T(ctx, card.Withdrawn) })
	}
	if miss := missingForDirectory(card); len(miss) > 0 {
		return badWith(func(ctx context.Context) string {
			return textos.CuentasOauthParaPublicarFalta.T(ctx, joinTexts(ctx, miss))
		})
	}
	return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error {
		tag, err := s.raw().Exec(ctx, `UPDATE app_listings SET status = 'pendiente', submitted_at = now() WHERE app_id = $1 AND status IN ('borrador', 'rechazada')`, appID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return bad(textos.CuentasOauthFichaYaPublicada)
		}
		return audit.Write(ctx, q, s.listingAudit(ctx, c, audit.AppListingSubmitted, app, nil))
	})
}

// UnpublishListing saca la ficha del directorio. Quien ya la instaló la conserva.
func (s *Service) UnpublishListing(ctx context.Context, c accounts.Caller, appID uuid.UUID) error {
	app, err := s.appFor(ctx, c, appID)
	if err != nil {
		return err
	}
	return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error {
		tag, err := s.raw().Exec(ctx, `UPDATE app_listings SET status = 'borrador', submitted_at = NULL WHERE app_id = $1 AND status <> 'borrador'`, appID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return bad(textos.CuentasOauthFichaNoPublicada)
		}
		return audit.Write(ctx, q, s.listingAudit(ctx, c, audit.AppListingHidden, app, nil))
	})
}

// ---- capturas ----

// AddShot guarda una captura, recodificada a JPEG sin metadatos. Cuenta en el espacio del dueño de la aplicación.
func (s *Service) AddShot(ctx context.Context, c accounts.Caller, appID uuid.UUID, data []byte, alt string) error {
	app, err := s.appFor(ctx, c, appID)
	if err != nil {
		return err
	}
	alt, err = listingText(textos.CuentasOauthCampoCaptura, alt, 200, false)
	if err != nil {
		return err
	}
	if alt == "" {
		return bad(textos.CuentasOauthDescribeCaptura)
	}
	if authz.DiskFull() {
		return badCause(authz.DiskFullMessage, authz.ErrDiskFull)
	}
	cover, err := gallery.PrepareCover(ctx, data)
	var upload gallery.UploadError
	var busy *tope.MemoryError
	switch {
	case errors.As(err, &upload):
		return badCause(upload.Error(), upload)
	case errors.As(err, &busy):
		return badCause(busy.UserMessage(), busy)
	case err != nil:
		return err
	}
	write := func(ctx context.Context, _ store.Querier) error {
		j := s.raw()
		if _, err := j.Exec(ctx, `INSERT INTO app_listings (app_id) VALUES ($1) ON CONFLICT DO NOTHING`, appID); err != nil {
			return err
		}
		// El cerrojo de la ficha hace que dos subidas a la vez no pasen las dos del tope.
		if _, err := j.Exec(ctx, `SELECT 1 FROM app_listings WHERE app_id = $1 FOR UPDATE`, appID); err != nil {
			return err
		}
		tag, err := j.Exec(ctx, `INSERT INTO app_screenshots (app_id, alt, data, version) SELECT $1, $2, $3, $4
			WHERE (SELECT count(*) FROM app_screenshots WHERE app_id = $1) < $5`, appID, alt, cover.Data, cover.Version, MaxShots)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return badWith(func(ctx context.Context) string { return textos.CuentasOauthMaximoCapturas.T(ctx, MaxShots) })
		}
		return nil
	}
	return s.keepBytes(ctx, app, int64(len(cover.Data)), textos.CuentasOauthSinEspacioDeCaptura, write)
}

// DeleteShot borra una captura.
func (s *Service) DeleteShot(ctx context.Context, c accounts.Caller, appID, shot uuid.UUID) error {
	if _, err := s.appFor(ctx, c, appID); err != nil {
		return err
	}
	tag, err := s.raw().Exec(ctx, `DELETE FROM app_screenshots WHERE id = $1 AND app_id = $2`, shot, appID)
	if err == nil && tag.RowsAffected() == 0 {
		return refuse(accounts.KindNotFound, textos.CuentasOauthCapturaNoExiste)
	}
	return err
}

// ShotData son los bytes de una captura (JPEG). public dice si la ve cualquiera (ficha publicada); si no, solo quien gestiona
// la aplicación o administra la instalación.
func (s *Service) ShotData(ctx context.Context, c accounts.Caller, clientID string, shot uuid.UUID) (data []byte, public bool, err error) {
	var app uuid.UUID
	err = s.raw().QueryRow(ctx, `SELECT a.id, x.data, coalesce((`+visibleSQL+`), false) FROM app_screenshots x
		JOIN app_listings l ON l.app_id = x.app_id JOIN oauth_apps a ON a.id = x.app_id
		WHERE x.id = $1 AND a.client_id = $2`, shot, clientID).Scan(&app, &data, &public)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, notFound()
	}
	if err != nil || public {
		return data, public, err
	}
	if s.instanceAdmin(ctx, c) == nil {
		return data, false, nil
	}
	if c.Actor.IsAnonymous() {
		return nil, false, notFound()
	}
	if _, err := s.appFor(ctx, c, app); err != nil {
		return nil, false, err
	}
	return data, false, nil
}

// ---- revisión y retirada ----

// instanceAdmin deja pasar solo a una persona con sesión que administra la instalación; para los demás nada existe.
func (s *Service) instanceAdmin(ctx context.Context, c accounts.Caller) error {
	if c.Actor.IsHuman() && c.Actor.Token == nil && !c.Actor.Disabled && s.az.Can(ctx, c.Actor, authz.InstanceRead, authz.Resource{Kind: authz.KindInstance}) {
		return nil
	}
	return notFound()
}

// ReviewQueue son las fichas que esperan visto bueno, la más antigua primero (como mucho 50).
func (s *Service) ReviewQueue(ctx context.Context, c accounts.Caller) ([]Card, error) {
	if err := s.instanceAdmin(ctx, c); err != nil {
		return nil, err
	}
	rows, err := s.raw().Query(ctx, `SELECT `+cardColumns+` FROM app_listings l JOIN oauth_apps a ON a.id = l.app_id
		WHERE l.status = 'pendiente' AND NOT EXISTS (SELECT 1 FROM app_withdrawals w WHERE w.app_id = a.id)
		ORDER BY l.submitted_at, a.id LIMIT 50`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Card, error) { return scanCard(r) })
	if err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Shots, err = s.shotsOf(ctx, out[i].AppID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ApproveListing publica la revisión leída de una ficha. Si cambió desde entonces, no aprueba nada.
func (s *Service) ApproveListing(ctx context.Context, c accounts.Caller, appID uuid.UUID, revision int) error {
	return s.review(ctx, c, appID, revision, ListingApproved, "")
}

// RejectListing devuelve la ficha a quien la presentó, con el motivo.
func (s *Service) RejectListing(ctx context.Context, c accounts.Caller, appID uuid.UUID, revision int, note string) error {
	note, err := listingText(textos.CuentasOauthCampoMotivo, note, 1000, true)
	if err != nil {
		return err
	}
	if note == "" {
		return bad(textos.CuentasOauthExplicaCambio)
	}
	return s.review(ctx, c, appID, revision, ListingRejected, note)
}

func (s *Service) review(ctx context.Context, c accounts.Caller, appID uuid.UUID, revision int, status, note string) error {
	if err := s.instanceAdmin(ctx, c); err != nil {
		return err
	}
	app, err := s.q.GetOAuthApp(ctx, appID)
	if err != nil {
		return notFound()
	}
	card, err := s.cardByID(ctx, appID)
	if err != nil {
		return notFound()
	}
	action := audit.AppListingRejected
	if status == ListingApproved {
		action = audit.AppListingApproved
		if miss := missingForDirectory(card); len(miss) > 0 {
			return badWith(func(ctx context.Context) string {
				return textos.CuentasOauthNoSePuedeAprobar.T(ctx, joinTexts(ctx, miss))
			})
		}
	}
	return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error {
		tag, err := s.raw().Exec(ctx, `UPDATE app_listings SET status = $3, review_note = $4, reviewed_by = $5, reviewed_at = now()
			WHERE app_id = $1 AND revision = $2 AND status = 'pendiente'`, appID, revision, status, note, c.Actor.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return bad(textos.CuentasOauthFichaCambio)
		}
		return audit.Write(ctx, q, s.listingAudit(ctx, c, action, app, map[string]any{"revisión": revision, "motivo": note})) // idioma: no
	})
}

// Withdrawn es una aplicación retirada de la instalación.
type Withdrawn struct {
	AppID    uuid.UUID
	ClientID string
	Name     string
	Reason   string
	At       time.Time
}

// WithdrawnApps lista las retiradas.
func (s *Service) WithdrawnApps(ctx context.Context, c accounts.Caller) ([]Withdrawn, error) {
	if err := s.instanceAdmin(ctx, c); err != nil {
		return nil, err
	}
	rows, err := s.raw().Query(ctx, `SELECT a.id, a.client_id, a.name, w.reason, w.created_at FROM app_withdrawals w
		JOIN oauth_apps a ON a.id = w.app_id ORDER BY w.created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Withdrawn, error) {
		var w Withdrawn
		err := r.Scan(&w.AppID, &w.ClientID, &w.Name, &w.Reason, &w.At)
		return w, err
	})
}

// Withdraw retira una aplicación de toda la instalación: revoca todas sus autorizaciones, tokens y códigos, y mientras dure
// no se puede autorizar ni canjear. Las máquinas de jig (builtin) no se retiran.
func (s *Service) Withdraw(ctx context.Context, c accounts.Caller, clientID, reason string) error {
	if err := s.instanceAdmin(ctx, c); err != nil {
		return err
	}
	reason, err := listingText(textos.CuentasOauthCampoMotivo, reason, 1000, true)
	if err != nil {
		return err
	}
	if reason == "" {
		return bad(textos.CuentasOauthExplicaRetirada)
	}
	var appID uuid.UUID
	err = s.raw().QueryRow(ctx, `SELECT id FROM oauth_apps WHERE client_id = $1 AND NOT builtin`, strings.TrimSpace(clientID)).Scan(&appID)
	if errors.Is(err, pgx.ErrNoRows) {
		return bad(textos.CuentasOauthSinAplicacionConEseID)
	}
	if err != nil {
		return err
	}
	app, err := s.q.GetOAuthApp(ctx, appID)
	if err != nil {
		return err
	}
	return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error {
		j := s.raw()
		if _, err := j.Exec(ctx, `INSERT INTO app_withdrawals (app_id, reason, by_id) VALUES ($1, $2, $3)
			ON CONFLICT (app_id) DO UPDATE SET reason = EXCLUDED.reason, by_id = EXCLUDED.by_id`, appID, reason, c.Actor.ID); err != nil {
			return err
		}
		revoked, err := s.cutApp(ctx, appID, c.Actor.ID)
		if err != nil {
			return err
		}
		if _, err := j.Exec(ctx, `UPDATE app_listings SET status = 'rechazada', review_note = $2 WHERE app_id = $1`, appID, reason); err != nil {
			return err
		}
		return audit.Write(ctx, q, s.listingAudit(ctx, c, audit.AppWithdrawn, app, map[string]any{"motivo": reason, "autorizaciones": revoked})) // idioma: no
	})
}

// cutApp corta todo acceso de una aplicación y devuelve cuántas autorizaciones revocó. Va dentro de la transacción de ctx.
// Primero los códigos sin canjear (como cortar.sql): el canje bloquea su código, así que borrarlo espera a que termine y las
// consultas de después ya ven la autorización que creó. Al revés, esa autorización quedaba viva.
func (s *Service) cutApp(ctx context.Context, app, by uuid.UUID) (int64, error) {
	j := s.raw()
	if _, err := j.Exec(ctx, `DELETE FROM oauth_codes WHERE app_id = $1`, app); err != nil {
		return 0, err
	}
	if _, err := j.Exec(ctx, `DELETE FROM device_codes WHERE app_id = $1`, app); err != nil {
		return 0, err
	}
	// Después las autorizaciones, en orden de id, y después sus tokens: el orden de quien refresca (oauth.sql).
	tag, err := j.Exec(ctx, `WITH en_orden AS (SELECT id FROM oauth_grants WHERE app_id = $1 AND revoked_at IS NULL ORDER BY id FOR NO KEY UPDATE)
		UPDATE oauth_grants g SET revoked_at = now(), revoked_by = $2, revoked_reason = 'aplicación retirada de la instalación'
		FROM en_orden WHERE g.id = en_orden.id`, app, by)
	if err != nil {
		return 0, err
	}
	_, err = j.Exec(ctx, `UPDATE oauth_tokens SET revoked_at = now()
		WHERE grant_id IN (SELECT id FROM oauth_grants WHERE app_id = $1) AND revoked_at IS NULL`, app)
	return tag.RowsAffected(), err
}

// Restore levanta una retirada. Los accesos revocados no vuelven y la ficha se tiene que presentar otra vez.
func (s *Service) Restore(ctx context.Context, c accounts.Caller, appID uuid.UUID) error {
	if err := s.instanceAdmin(ctx, c); err != nil {
		return err
	}
	app, err := s.q.GetOAuthApp(ctx, appID)
	if err != nil {
		return notFound()
	}
	return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error {
		// Otra barrida antes de levantarla: una autorización que se estaba dando al retirarla no puede revivir ahora.
		if _, err := s.cutApp(ctx, appID, c.Actor.ID); err != nil {
			return err
		}
		tag, err := s.raw().Exec(ctx, `DELETE FROM app_withdrawals WHERE app_id = $1`, appID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(accounts.KindNotFound, textos.CuentasOauthNoEstabaRetirada)
		}
		return audit.Write(ctx, q, s.listingAudit(ctx, c, audit.AppRestored, app, nil))
	})
}
