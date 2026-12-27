package community

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/campoerr"
	"jighub/internal/db"
	"jighub/internal/textos"
)

// Perfil completo (docs/COMUNIDAD-WEB.md, «Perfil completo»): estado de la cuenta, enlaces propios y listas de proyectos destacados.
// Aquí solo viven las reglas y la base; quién puede editar qué lo decide la capa web antes de llamar.

// Límites del perfil completo.
const (
	MaxStatusMessage = 80
	MaxProfileLinks  = 5
	MaxLinkLabel     = 40
	MaxLinkURL       = 300
	MaxProjectLists  = 10
	MaxListName      = 60
	MaxListDesc      = 280
	MaxListItems     = 100
)

// Disponibilidad declarada de una cuenta. Vacía es «sin decir».
const (
	AvailAvailable = "disponible"
	AvailBusy      = "ocupada"
	AvailAway      = "fuera"
)

// Availabilities son los valores válidos, en el orden en que se ofrecen.
var Availabilities = []string{AvailAvailable, AvailBusy, AvailAway}

// AvailabilityLabel es el texto de la disponibilidad ("" si no hay).
func AvailabilityLabel(a string) string { return AvailabilityLabelIn(enEspanol, a) }

// AvailabilityLabelIn es AvailabilityLabel en el idioma de ctx.
func AvailabilityLabelIn(ctx context.Context, a string) string {
	switch a {
	case AvailAvailable:
		return textos.ComunidadDominioDisponible.T(ctx)
	case AvailBusy:
		return textos.ComunidadDominioOcupada.T(ctx)
	case AvailAway:
		return textos.ComunidadDominioFuera.T(ctx)
	}
	return ""
}

// siteLabel es el nombre con el que se avisa de un fallo en la web de una organización.
const siteLabel = "Sitio" // idioma: no

// linkName es el nombre de un enlace como se dice en un aviso.
func linkName(ctx context.Context, l string) string {
	if l == siteLabel {
		return textos.ComunidadDominioSitio.T(ctx)
	}
	return l
}

// Cuándo vence un estado, lo que elige la persona. «hasta-<segundos Unix>» conserva el vencimiento que ya tenía.
const (
	ExpiryNever = "nunca"
	ExpiryHour  = "hora"
	ExpiryToday = "hoy"
	ExpiryWeek  = "semana"

	expiryKeep = "hasta-"
	maxExpiry  = 367 * 24 * time.Hour // nada dura más de un año
)

// StatusExpiry convierte la elección en el momento en que vence (cero: nunca). «hoy» y «semana» terminan a medianoche UTC (la semana,
// en la del lunes), porque jighub no sabe la zona horaria de la persona. Una fecha (AAAA-MM-DD) dura hasta el final de ese día
// en UTC, a un año como mucho («de vacaciones hasta el 5»).
func StatusExpiry(choice string, now time.Time) (time.Time, error) {
	now = now.UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	switch choice {
	case "", ExpiryNever:
		return time.Time{}, nil
	case ExpiryHour:
		return now.Add(time.Hour), nil
	case ExpiryToday:
		return midnight.AddDate(0, 0, 1), nil
	case ExpiryWeek:
		toMonday := (8 - int(now.Weekday())) % 7
		if toMonday == 0 {
			toMonday = 7
		}
		return midnight.AddDate(0, 0, toMonday), nil
	}
	if v, ok := strings.CutPrefix(choice, expiryKeep); ok {
		if sec, err := strconv.ParseInt(v, 10, 64); err == nil && sec > 0 {
			if t := time.Unix(sec, 0).UTC(); t.Before(now.Add(maxExpiry)) {
				return t, nil
			}
		}
	}
	if day, err := time.Parse(time.DateOnly, choice); err == nil {
		switch end := day.AddDate(0, 0, 1); {
		case !end.After(now):
			return time.Time{}, userError{textos.ComunidadDominioFechaPasada}
		case end.After(now.Add(maxExpiry)):
			return time.Time{}, userError{textos.ComunidadDominioEstadoUnAnio}
		default:
			return end, nil
		}
	}
	return time.Time{}, userError{textos.ComunidadDominioEstadoVence}
}

// KeepExpiry es el valor de la opción «como está» para un estado que vence en t.
func KeepExpiry(t time.Time) string { return expiryKeep + strconv.FormatInt(t.Unix(), 10) }

// Status es el estado de una cuenta: mensaje corto y disponibilidad. El valor cero es «sin estado».
type Status struct {
	Message      string
	Availability string
	UpdatedAt    time.Time
	ExpiresAt    time.Time // cero: no vence. Un estado vencido no se lee.
}

// Empty dice si no hay nada que mostrar.
func (s Status) Empty() bool { return s.Message == "" && s.Availability == "" }

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// CleanStatus normaliza y valida un estado: el mensaje hasta 80 caracteres en una línea, sin emoji obligatorio.
func CleanStatus(message, availability string) (Status, error) {
	m := strings.Join(strings.Fields(message), " ")
	if utf8.RuneCountInString(m) > MaxStatusMessage {
		return Status{}, userError{textos.ComunidadDominioEstadoLargo}
	}
	if hasControl(m) {
		return Status{}, userError{textos.ComunidadDominioEstadoUnaLinea}
	}
	a := strings.ToLower(strings.TrimSpace(availability))
	if a != "" && AvailabilityLabel(a) == "" {
		return Status{}, campoerr.Con(userError{textos.ComunidadDominioDisponibilidad}, campoerr.Dato{Field: "availability", Allowed: Availabilities})
	}
	return Status{Message: m, Availability: a}, nil
}

// liveStatus filtra al leer los estados vencidos: no hay tarea que los borre.
const liveStatus = `(ps.expires_at IS NULL OR ps.expires_at > now())`

// StatusOf devuelve el estado de una cuenta (vacío si no puso ninguno o ya venció).
func (s *Service) StatusOf(ctx context.Context, userID uuid.UUID) (Status, error) {
	var st Status
	var until *time.Time
	err := db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT ps.message, ps.availability, ps.updated_at, ps.expires_at FROM profile_status ps WHERE ps.user_id = $1 AND `+liveStatus, userID).
		Scan(&st.Message, &st.Availability, &st.UpdatedAt, &until)
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{}, nil
	}
	if until != nil {
		st.ExpiresAt = until.UTC()
	}
	return st, err
}

// StatusByHandles devuelve el estado de varias cuentas a la vez, por usuario en minúsculas (para las tarjetas de persona). Las que no
// tienen estado no aparecen.
func (s *Service) StatusByHandles(ctx context.Context, handles []string) (map[string]Status, error) {
	out := map[string]Status{}
	if len(handles) == 0 {
		return out, nil
	}
	rows, err := s.joined().Query(ctx, `SELECT u.handle, ps.message, ps.availability, ps.updated_at, ps.expires_at FROM profile_status ps JOIN users u ON u.id = ps.user_id
		WHERE u.handle = ANY($1) AND (ps.message <> '' OR ps.availability <> '') AND `+liveStatus, handles)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h string
		var st Status
		var until *time.Time
		if err := rows.Scan(&h, &st.Message, &st.Availability, &st.UpdatedAt, &until); err != nil {
			return nil, err
		}
		if until != nil {
			st.ExpiresAt = until.UTC()
		}
		out[h] = st
	}
	return out, rows.Err()
}

// SetStatus guarda el estado ya validado; uno vacío borra la fila.
func (s *Service) SetStatus(ctx context.Context, userID uuid.UUID, st Status) error {
	if st.Empty() {
		_, err := s.joined().Exec(ctx, `DELETE FROM profile_status WHERE user_id = $1`, userID)
		return err
	}
	var until *time.Time
	if !st.ExpiresAt.IsZero() {
		until = &st.ExpiresAt
	}
	_, err := s.joined().Exec(ctx, `
		INSERT INTO profile_status (user_id, message, availability, expires_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET message = EXCLUDED.message, availability = EXCLUDED.availability, expires_at = EXCLUDED.expires_at,
			updated_at = now()`,
		userID, st.Message, st.Availability, until)
	return err
}

// ---------- enlaces propios ----------

// Link es un enlace del perfil.
type Link struct {
	Label string
	URL   string
}

// CleanLink valida un enlace: etiqueta de 1 a 40 caracteres y una URL https con servidor, sin credenciales, espacios ni controles.
// Rechaza javascript:, data: y cualquier otro esquema. Devuelve la URL normalizada.
func CleanLink(label, raw string) (Link, error) {
	l := strings.Join(strings.Fields(label), " ")
	if l == "" || utf8.RuneCountInString(l) > MaxLinkLabel || hasControl(l) {
		return Link{}, userError{textos.ComunidadDominioEnlaceEtiqueta}
	}
	u := strings.TrimSpace(raw)
	if u == "" || len(u) > MaxLinkURL || hasControl(u) || strings.ContainsAny(u, " \\") {
		return Link{}, userData(func(ctx context.Context) string {
			return textos.ComunidadDominioEnlaceNoValido.T(ctx, linkName(ctx, l))
		})
	}
	p, err := url.Parse(u)
	if err != nil || !strings.EqualFold(p.Scheme, "https") || p.Opaque != "" || p.User != nil || p.Hostname() == "" || strings.HasPrefix(p.Hostname(), ".") {
		return Link{}, userData(func(ctx context.Context) string { return textos.ComunidadDominioEnlaceHttps.T(ctx, linkName(ctx, l)) })
	}
	p.Scheme = "https"
	return Link{Label: l, URL: p.String()}, nil
}

// CleanLinks valida la lista completa: los pares vacíos (sin etiqueta ni URL) se saltan, hasta 5.
func CleanLinks(labels, urls []string) ([]Link, error) {
	n := max(len(labels), len(urls))
	var out []Link
	for i := 0; i < n; i++ {
		var lb, u string
		if i < len(labels) {
			lb = labels[i]
		}
		if i < len(urls) {
			u = urls[i]
		}
		if strings.TrimSpace(lb) == "" && strings.TrimSpace(u) == "" {
			continue
		}
		l, err := CleanLink(lb, u)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	if len(out) > MaxProfileLinks {
		return nil, userError{textos.ComunidadDominioMaxEnlaces}
	}
	return out, nil
}

// LinksOf devuelve los enlaces de una cuenta en su orden.
func (s *Service) LinksOf(ctx context.Context, userID uuid.UUID) ([]Link, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT label, url FROM profile_links WHERE user_id = $1 ORDER BY position`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Link
	for rows.Next() {
		var l Link
		if err := rows.Scan(&l.Label, &l.URL); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetLinks reemplaza los enlaces (ya validados con CleanLinks).
func (s *Service) SetLinks(ctx context.Context, userID uuid.UUID, links []Link) error {
	if len(links) > MaxProfileLinks {
		return userError{textos.ComunidadDominioMaxEnlaces}
	}
	tx, err := s.joined().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM profile_links WHERE user_id = $1`, userID); err != nil {
		return err
	}
	for i, l := range links {
		if _, err := tx.Exec(ctx, `INSERT INTO profile_links (user_id, position, label, url) VALUES ($1, $2, $3, $4)`, userID, i, l.Label, l.URL); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ---------- listas de proyectos destacados ----------

// ProjectList es una lista de proyectos de una cuenta (los que destacó) o de una organización (los suyos públicos). Exactamente uno de
// UserID y OrgID no es nulo. N cuenta todos los proyectos de la lista (sin filtrar por quién mira).
type ProjectList struct {
	ID          uuid.UUID
	UserID      uuid.UUID
	OrgID       uuid.UUID
	Slug        string
	Name        string
	Description string
	Public      bool
	N           int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ListSlug deriva la dirección de una lista a partir de su nombre. Nunca es «nueva», que es una ruta reservada.
func ListSlug(name string) string {
	if slug := titleSlug(name); slug != "" {
		return slug
	}
	return "lista"
}

// ValidListSlug dice si es una dirección válida para una lista.
func ValidListSlug(s string) bool { return ValidCollectionSlug(s) }

// CleanList valida y normaliza el nombre y la descripción de una lista.
func CleanList(name, desc string) (string, string, error) {
	n := strings.Join(strings.Fields(name), " ")
	if n == "" || utf8.RuneCountInString(n) > MaxListName || hasControl(n) {
		return "", "", userError{textos.ComunidadDominioListaNombre}
	}
	d := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(desc, "\r\n", "\n"), "\r", "\n"))
	if utf8.RuneCountInString(d) > MaxListDesc || strings.ContainsRune(d, 0) {
		return "", "", userError{textos.ComunidadDominioListaDescripcion}
	}
	return n, d, nil
}

// listOwner es la columna y el id del dueño de una lista.
func listOwner(o Owner) (string, uuid.UUID) {
	if o.Org != nil {
		return "org_id", *o.Org
	}
	return "user_id", *o.User
}

const listCols = `l.id, l.user_id, l.org_id, l.slug, l.name, l.description, l.is_public, l.created_at, l.updated_at,
	(SELECT count(*) FROM project_list_items i WHERE i.list_id = l.id)`

type rowScanner interface{ Scan(dest ...any) error }

func scanList(r rowScanner) (ProjectList, error) {
	var l ProjectList
	var user, org *uuid.UUID
	err := r.Scan(&l.ID, &user, &org, &l.Slug, &l.Name, &l.Description, &l.Public, &l.CreatedAt, &l.UpdatedAt, &l.N)
	if user != nil {
		l.UserID = *user
	}
	if org != nil {
		l.OrgID = *org
	}
	return l, err
}

// ListsOf devuelve las listas de una cuenta u organización. Sin includePrivate solo las públicas (las de organización siempre lo son).
// Primero la más reciente.
func (s *Service) ListsOf(ctx context.Context, o Owner, includePrivate bool) ([]ProjectList, error) {
	col, id := listOwner(o)
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT `+listCols+` FROM project_lists l
		WHERE l.`+col+` = $1 AND (l.is_public OR $2) ORDER BY l.created_at DESC, l.slug`, id, includePrivate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectList
	for rows.Next() {
		l, err := scanList(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ListBySlug devuelve una lista del dueño (ErrNotFound si no existe). Si es privada, decidir si quien mira la ve es de la capa web.
func (s *Service) ListBySlug(ctx context.Context, o Owner, slug string) (ProjectList, error) {
	col, id := listOwner(o)
	l, err := scanList(s.pool.QueryRow(ctx, `SELECT `+listCols+` FROM project_lists l WHERE l.`+col+` = $1 AND l.slug = $2`, id, slug))
	if errors.Is(err, pgx.ErrNoRows) {
		return ProjectList{}, ErrNotFound
	}
	return l, err
}

// CreateList crea una lista (hasta 10 por cuenta u organización). La dirección sale del nombre; si ya existe, se le suma -2, -3…
// Las de una organización son públicas pida lo que pida quien llama. Con add, la lista nace con esos proyectos en ese orden,
// o no nace.
func (s *Service) CreateList(ctx context.Context, o Owner, name, desc string, public bool, add ...uuid.UUID) (ProjectList, error) {
	col, owner := listOwner(o)
	public = public || o.Org != nil
	name, desc, err := CleanList(name, desc)
	if err != nil {
		return ProjectList{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ProjectList{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Un candado por dueño: dos altas a la vez no se saltan el tope.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('project_lists:' || $1::text, 0))`, owner.String()); err != nil {
		return ProjectList{}, err
	}
	var have int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM project_lists WHERE `+col+` = $1`, owner).Scan(&have); err != nil {
		return ProjectList{}, err
	}
	if have >= MaxProjectLists {
		return ProjectList{}, userError{textos.ComunidadDominioListasMax}
	}
	base := ListSlug(name)
	if len(base) > 56 {
		base = strings.Trim(base[:56], "-")
	}
	for i := 1; i <= 50; i++ {
		slug := base
		if i > 1 {
			slug = base + "-" + strconv.Itoa(i)
		}
		l, err := scanList(tx.QueryRow(ctx, `
			WITH ins AS (INSERT INTO project_lists (`+col+`, slug, name, description, is_public) VALUES ($1, $2, $3, $4, $5)
			             ON CONFLICT DO NOTHING RETURNING *)
			SELECT `+listCols+` FROM ins l`, owner, slug, name, desc, public))
		if errors.Is(err, pgx.ErrNoRows) { // esa dirección ya existe
			continue
		}
		if err != nil {
			return ProjectList{}, err
		}
		if err := addToList(ctx, tx, l, add); err != nil {
			return ProjectList{}, err
		}
		l.N = len(add)
		return l, tx.Commit(ctx)
	}
	return ProjectList{}, userError{textos.ComunidadDominioListaSinDireccion}
}

// UpdateList cambia nombre, descripción y visibilidad. La dirección no cambia.
func (s *Service) UpdateList(ctx context.Context, l ProjectList, name, desc string, public bool) error {
	name, desc, err := CleanList(name, desc)
	if err != nil {
		return err
	}
	return updateList(ctx, s.pool, l, name, desc, public)
}

func updateList(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, l ProjectList, name, desc string, public bool) error {
	public = public || l.OrgID != uuid.Nil
	tag, err := q.Exec(ctx, `UPDATE project_lists SET name = $2, description = $3, is_public = $4, updated_at = now() WHERE id = $1`, l.ID, name, desc, public)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ListEdit es un cambio de una lista que ya existe: sus datos, lo que se quita, lo que se pone (queda al principio, en ese
// orden) y, si Move no es cero, un proyecto que sube o baja un puesto.
type ListEdit struct {
	Name, Desc  string
	Public      bool
	Add, Remove []uuid.UUID
	Move        uuid.UUID
	Up          bool
	Visible     func(uuid.UUID) bool // con qué vecinos se cambia Move (MoveInList)
}

// EditList aplica e entero o no aplica nada.
func (s *Service) EditList(ctx context.Context, l ProjectList, e ListEdit) error {
	name, desc, err := CleanList(e.Name, e.Desc)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := updateList(ctx, tx, l, name, desc, e.Public); err != nil {
		return err
	}
	if len(e.Remove) > 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM project_list_items WHERE list_id = $1 AND project_id = ANY($2)`, l.ID, e.Remove); err != nil {
			return err
		}
	}
	if err := addToList(ctx, tx, l, e.Add); err != nil {
		return err
	}
	if e.Move != uuid.Nil {
		if err := moveInList(ctx, tx, l, e.Move, e.Up, e.Visible); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// DeleteList borra la lista y sus elementos (no los proyectos).
func (s *Service) DeleteList(ctx context.Context, l ProjectList) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM project_lists WHERE id = $1`, l.ID)
	return err
}

// listOrder es el orden de una lista: el que eligió quien la administra y, a igualdad, lo último añadido primero.
const listOrder = ` ORDER BY position, created_at DESC, project_id`

// ListItems devuelve los proyectos de la lista en su orden. No filtra por quién mira: la capa web lo hace al leer.
func (s *Service) ListItems(ctx context.Context, listID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT project_id FROM project_list_items WHERE list_id = $1`+listOrder, listID)
	if err != nil {
		return nil, err
	}
	return collectIDs(rows)
}

// ItemsOfLists son los proyectos de cada lista, en una sola consulta y sin orden (para contarlos). Como ListItems, no filtra
// por quién mira.
func (s *Service) ItemsOfLists(ctx context.Context, lists []ProjectList) (map[uuid.UUID][]uuid.UUID, error) {
	ids := make([]uuid.UUID, len(lists))
	for i, l := range lists {
		ids[i] = l.ID
	}
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT list_id, project_id FROM project_list_items WHERE list_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID][]uuid.UUID{}
	var list, project uuid.UUID
	_, err = pgx.ForEachRow(rows, []any{&list, &project}, func() error {
		out[list] = append(out[list], project)
		return nil
	})
	return out, err
}

func collectIDs(rows pgx.Rows) ([]uuid.UUID, error) {
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// AddToList añade un proyecto al principio de la lista (hasta 100). A una lista de cuenta solo entra lo que la cuenta destacó; a una de
// organización, sus proyectos públicos. Añadir uno que ya está no hace nada.
func (s *Service) AddToList(ctx context.Context, l ProjectList, projectID uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := addToList(ctx, tx, l, []uuid.UUID{projectID}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// addToList pone los proyectos al principio de la lista, en el orden dado, dentro de tx.
func addToList(ctx context.Context, tx pgx.Tx, l ProjectList, ids []uuid.UUID) error {
	// Del último al primero: cada uno entra delante del anterior.
	for _, projectID := range slices.Backward(ids) {
		var allowed bool
		if l.OrgID != uuid.Nil {
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1 AND org_id = $2 AND visibility = 'public')`, projectID, l.OrgID).Scan(&allowed); err != nil {
				return err
			}
			if !allowed {
				return userError{textos.ComunidadDominioListaOrgPublicos}
			}
		} else {
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM stars WHERE user_id = $1 AND project_id = $2)`, l.UserID, projectID).Scan(&allowed); err != nil {
				return err
			}
			if !allowed {
				return userError{textos.ComunidadDominioListaSoloDestacados}
			}
		}
		// Un candado por lista: dos altas a la vez no se saltan el tope.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('project_list_items:' || $1::text, 0))`, l.ID.String()); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM project_list_items WHERE list_id = $1`, l.ID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxListItems {
			return userError{textos.ComunidadDominioListaMaxProyectos}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO project_list_items (list_id, project_id, position)
			VALUES ($1, $2, coalesce((SELECT min(position) FROM project_list_items WHERE list_id = $1), 1) - 1) ON CONFLICT DO NOTHING`, l.ID, projectID); err != nil {
			return err
		}
	}
	return nil
}

// MoveInList sube o baja un proyecto un puesto. Se cambia con el vecino que quien administra ve (visible): los ocultos se quedan en
// medio sin gastar un clic. En el extremo, o si el proyecto no está, no hace nada.
func (s *Service) MoveInList(ctx context.Context, l ProjectList, projectID uuid.UUID, up bool, visible func(uuid.UUID) bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := moveInList(ctx, tx, l, projectID, up, visible); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func moveInList(ctx context.Context, tx pgx.Tx, l ProjectList, projectID uuid.UUID, up bool, visible func(uuid.UUID) bool) error {
	rows, err := tx.Query(ctx, `SELECT project_id FROM project_list_items WHERE list_id = $1`+listOrder+` FOR UPDATE`, l.ID)
	if err != nil {
		return err
	}
	ids, err := collectIDs(rows)
	if err != nil {
		return err
	}
	next, moved := MoveID(ids, projectID, up, visible)
	if !moved {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE project_list_items i SET position = o.pos
		FROM unnest($2::uuid[]) WITH ORDINALITY AS o (id, pos) WHERE i.list_id = $1 AND i.project_id = o.id`, l.ID, next); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE project_lists SET updated_at = now() WHERE id = $1`, l.ID)
	return err
}

// MoveID intercambia id con el vecino visible más cercano hacia arriba o hacia abajo. Devuelve false si no se mueve.
func MoveID(ids []uuid.UUID, id uuid.UUID, up bool, visible func(uuid.UUID) bool) ([]uuid.UUID, bool) {
	at := slices.Index(ids, id)
	if at < 0 {
		return ids, false
	}
	step := 1
	if up {
		step = -1
	}
	for j := at + step; j >= 0 && j < len(ids); j += step {
		if visible == nil || visible(ids[j]) {
			out := slices.Clone(ids)
			out[at], out[j] = out[j], out[at]
			return out, true
		}
	}
	return ids, false
}

// RemoveFromList quita un proyecto de la lista.
func (s *Service) RemoveFromList(ctx context.Context, l ProjectList, projectID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM project_list_items WHERE list_id = $1 AND project_id = $2`, l.ID, projectID)
	return err
}

// StarredIDs son los proyectos que la cuenta destacó, el último primero (para elegir qué añadir a una lista). No filtra por quién mira.
func (s *Service) StarredIDs(ctx context.Context, userID uuid.UUID, limit int) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT project_id FROM stars WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	return collectIDs(rows)
}

// ---------- datos del feed Atom ----------

// ProjectAt es un proyecto con la fecha de un hecho (destacado, alta).
type ProjectAt struct {
	ProjectID uuid.UUID
	At        time.Time
}

// StarsOf devuelve los proyectos destacados por la cuenta con la fecha, solo entre los proyectos dados, lo más nuevo primero.
func (s *Service) StarsOf(ctx context.Context, userID uuid.UUID, projects []uuid.UUID, limit int) ([]ProjectAt, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	return s.projectsAt(ctx, `SELECT project_id, created_at FROM stars WHERE user_id = $1 AND project_id = ANY($2) ORDER BY created_at DESC LIMIT $3`, userID, projects, limit)
}

// CreatedBy devuelve los proyectos que creó la cuenta, solo entre los proyectos dados, lo más nuevo primero.
func (s *Service) CreatedBy(ctx context.Context, userID uuid.UUID, projects []uuid.UUID, limit int) ([]ProjectAt, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	return s.projectsAt(ctx, `SELECT id, created_at FROM projects WHERE created_by = $1 AND id = ANY($2) ORDER BY created_at DESC LIMIT $3`, userID, projects, limit)
}

// FeedDiscussion es una discusión que abrió la cuenta.
type FeedDiscussion struct {
	ProjectID uuid.UUID
	Number    int
	Title     string
	At        time.Time
}

// DiscussionsBy devuelve las discusiones visibles (no ocultas, con las discusiones encendidas) que abrieron esas cuentas, solo en los
// proyectos dados, la más nueva primero.
func (s *Service) DiscussionsBy(ctx context.Context, authors, projects []uuid.UUID, limit int) ([]FeedDiscussion, error) {
	if len(authors) == 0 || len(projects) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT d.project_id, d.number, d.title, d.created_at FROM discussions d JOIN projects p ON p.id = d.project_id
		WHERE d.author_id = ANY($1) AND d.project_id = ANY($2) AND NOT d.hidden AND p.discussions_on
		ORDER BY d.created_at DESC LIMIT $3`, authors, projects, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (FeedDiscussion, error) {
		var d FeedDiscussion
		err := r.Scan(&d.ProjectID, &d.Number, &d.Title, &d.At)
		return d, err
	})
}

// FeedRelease es una versión publicada.
type FeedRelease struct {
	ProjectID uuid.UUID
	Tag       string
	Title     string
	At        time.Time
}

// ReleasesOfAuthor devuelve las versiones publicadas de los proyectos dados donde la cuenta es autora: tiene lands que siguen en el
// tronco (handles) o creó la versión (ids). La más nueva primero.
func (s *Service) ReleasesOfAuthor(ctx context.Context, handles []string, ids, projects []uuid.UUID, limit int) ([]FeedRelease, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT r.project_id, r.tag, r.title, r.published_at FROM releases r
		WHERE r.state = 'published' AND r.published_at IS NOT NULL AND r.project_id = ANY($2)
		  AND (r.created_by_id = ANY($3) OR r.project_id IN (SELECT m.project_id FROM (`+landsOf+`) m WHERE NOT m.rv))
		ORDER BY r.published_at DESC LIMIT $4`, handles, projects, ids, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (FeedRelease, error) {
		var v FeedRelease
		err := r.Scan(&v.ProjectID, &v.Tag, &v.Title, &v.At)
		return v, err
	})
}

func (s *Service) projectsAt(ctx context.Context, q string, args ...any) ([]ProjectAt, error) {
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectAt
	for rows.Next() {
		var p ProjectAt
		if err := rows.Scan(&p.ProjectID, &p.At); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
