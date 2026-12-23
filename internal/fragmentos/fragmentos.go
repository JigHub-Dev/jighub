// Package fragmentos son los fragmentos sueltos: archivos de texto de una persona que se comparten con un enlace, sin crear un
// proyecto (docs/diseno/fragmentos.md). Lo usan la web, la API y, a través de ella, /mcp.
//
// Las tablas no son de ninguna organización: cada consulta va en modo mantenimiento (rls) y aquí se decide quién ve y quién
// cambia cada fragmento. Las capas de arriba no vuelven a decidirlo.
package fragmentos

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/politica"
	"jighub/internal/purgados"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Visibilidades. Un secreto lo lee quien tiene el enlace; un privado, solo su dueña; un público sale además en su perfil.
const (
	Secret  = "secreto"
	Private = "privado"
	Public  = "publico"
)

// Topes fijos, también en una instalación sola: protegen la memoria y el disco del servidor.
const (
	MaxFiles       = 20
	MaxFileBytes   = 1 << 20
	MaxTotalBytes  = 2 << 20
	MaxDescription = 500
	MaxName        = 128
	MaxVersions    = 200
	MaxComment     = 40 << 10
	MaxComments    = 1000
)

var (
	ErrNotFound    = errors.New("ese fragmento no existe o no lo puedes ver")
	ErrForbidden   = errors.New("no puedes cambiar este fragmento")
	ErrStale       = errors.New("el fragmento cambió mientras lo editabas: copia tu texto, recarga la página y vuelve a aplicarlo")
	ErrNoAccount   = errors.New("los fragmentos se guardan en el espacio de una persona: un agente de una organización no tiene uno")
	ErrAgentPublic = errors.New("un agente no publica en el perfil de nadie: guárdalo como secreto o privado y pide a tu responsable que lo publique")
	ErrAboveCap    = errors.New("esta instalación no admite fragmentos públicos: guárdalo como secreto o privado")
	ErrAgentWiden  = errors.New("un agente no amplía quién ve un fragmento: pídeselo a tu responsable")
	ErrCursor      = errors.New("la lista cambió desde que empezaste a leerla: pídela desde el principio")
	ErrBlocked     = errors.New("no puedes comentar en los fragmentos de esta persona")
	ErrLastVersion = errors.New("la versión actual no se elimina: cambia el fragmento o bórralo entero")
)

// Invalid es un dato que no vale: el texto dice qué y cómo arreglarlo.
type Invalid string

func (e Invalid) Error() string { return string(e) }

// Limit es un tope alcanzado. Wait distinto de cero: es por tiempo y dice cuándo volver.
type Limit struct {
	Msg  string
	Wait time.Duration
}

func (e *Limit) Error() string          { return e.Msg }
func (e *Limit) RetryIn() time.Duration { return e.Wait }

// Who es quien mira o escribe. El valor cero es una visita sin sesión.
type Who struct {
	Person  uuid.UUID // la persona en cuyo espacio actúa: ella, o quien responde por el agente
	Account uuid.UUID // la cuenta que actúa
	Handle  string
	Agent   bool
	Admin   bool // administra la instalación y actúa con su sesión
}

// Of arma el Who de una cuenta.
func Of(u *store.User) Who {
	if u == nil {
		return Who{}
	}
	w := Who{Person: u.ID, Account: u.ID, Handle: u.Handle, Admin: u.IsInstanceAdmin}
	if u.Kind == "agent" {
		w.Agent, w.Admin, w.Person = true, false, uuid.Nil
		if u.ResponsibleUserID != nil {
			w.Person = *u.ResponsibleUserID
		}
	}
	return w
}

// OfActor es Of para una petición con token: un token nunca actúa como administración.
func OfActor(a authz.Actor, u store.User) Who {
	w := Of(&u)
	if a.Token != nil {
		w.Admin = false
	}
	return w
}

// File es un archivo de un fragmento.
type File struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Size    int    `json:"size,omitempty"` // solo en las listas, que no traen el contenido
}

// Input es lo que se guarda al crear o cambiar.
type Input struct {
	Description string
	Visibility  string
	Files       []File
}

// Fragment es un fragmento con sus archivos actuales.
type Fragment struct {
	ID            uuid.UUID
	Key           string
	Owner         uuid.UUID
	OwnerHandle   string
	CreatedBy     *uuid.UUID
	CreatedByName string
	Agent         bool
	Visibility    string
	Description   string
	Rev           int
	ContentRev    int // la versión cuyo contenido se ve; menor que Rev si lo último fue cambiar la visibilidad
	ForkedFrom    *uuid.UUID
	ForkedOwner   string // nombre de quien tenía el original; vacío si no es una copia
	Hidden        bool
	HiddenReason  string
	Deleted       bool
	Trashed       bool       // en la papelera: no se ve, y se puede recuperar
	TrashedBy     *uuid.UUID // quién lo mandó ahí
	OwnerOff      bool       // la cuenta está suspendida o desactivada
	Reported      bool       // tiene una denuncia abierta, él o un comentario suyo
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Files         []File
}

// Title es el nombre del primer archivo, con el que se conoce el fragmento.
func (f Fragment) Title() string {
	if len(f.Files) == 0 {
		return "fragmento"
	}
	return f.Files[0].Name
}

// File devuelve el archivo de ese nombre.
func (f Fragment) File(name string) (File, bool) {
	for _, x := range f.Files {
		if x.Name == name {
			return x, true
		}
	}
	return File{}, false
}

// Visible dice si w puede leer f. Un secreto lo lee cualquiera que llegue a su dirección. Un privado es «solo tú»: quien
// administra la instalación solo lo lee mientras hay una denuncia o una ocultación por ella, y queda registrado (Get).
func Visible(f Fragment, w Who) bool {
	switch {
	case f.Visibility == Private && !own(f, w):
		return w.Admin && (f.Reported || f.Hidden)
	case f.Deleted || f.Trashed || f.OwnerOff || f.Hidden && !own(f, w):
		return w.Admin
	}
	return true
}

// capped dice si la instalación tiene una visibilidad máxima (internal/politica): con cualquiera no hay nada público.
func (s *Service) capped(ctx context.Context) (bool, error) {
	most, err := politica.MaxVisibility(ctx, store.New(s.pool))
	return most != politica.Public, err
}

// reach ordena las visibilidades por a cuánta gente llegan.
func reach(v string) int {
	switch v {
	case Public:
		return 2
	case Secret:
		return 1
	}
	return 0
}

// own dice si el fragmento es de w: la persona, o el agente que lo creó.
func own(f Fragment, w Who) bool {
	if w.Person == uuid.Nil || w.Person != f.Owner {
		return false
	}
	return !w.Agent || f.CreatedBy != nil && *f.CreatedBy == w.Account
}

// CanEdit dice si w puede cambiarlo y borrarlo. La administración no edita lo ajeno: lo oculta.
func CanEdit(f Fragment, w Who) bool {
	return !f.Deleted && !f.Trashed && own(f, w) && !(w.Agent && f.Visibility == Public)
}

// Service guarda y lee fragmentos.
type Service struct {
	pool *pgxpool.Pool
	// PerHour es cuántas escrituras (versiones y comentarios) admite cada cuenta por hora y PerPerson cuántos fragmentos
	// guarda una persona. 0: sin tope.
	PerHour, PerPerson int
	// Fits comprueba que a la persona le caben add bytes más en su espacio. nil: sin tope.
	Fits func(ctx context.Context, person uuid.UUID, add int64) error
	// Purged anota lo que se elimina de verdad, para que un respaldo anterior no lo devuelva. nil: no se anota.
	Purged *purgados.List
}

// New arma el servicio.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

func maintenance(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "fragmentos: son de una persona, no de una organización; internal/fragmentos filtra por cuenta")
}

func newKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// ValidKey dice si el texto tiene la forma de una dirección de fragmento.
func ValidKey(k string) bool {
	if len(k) != 22 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(k)
	return err == nil
}

func validName(n string) bool {
	if n == "" || n == "." || n == ".." || len(n) > MaxName || !utf8.ValidString(n) || strings.ContainsAny(n, `/\`) {
		return false
	}
	return !strings.ContainsFunc(n, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

// Clean valida y completa lo que se quiere guardar. Un archivo sin nombre recibe «fragmentoN.txt».
func Clean(in Input) (Input, error) {
	in.Description = strings.TrimSpace(in.Description)
	if in.Visibility == "" {
		in.Visibility = Secret
	}
	if in.Visibility != Secret && in.Visibility != Private && in.Visibility != Public {
		return in, campoerr.Con(Invalid("La visibilidad es «secreto», «privado» o «publico»."), campoerr.Dato{Field: "visibility", Allowed: []string{Secret, Private, Public}})
	}
	if utf8.RuneCountInString(in.Description) > MaxDescription || !utf8.ValidString(in.Description) || strings.ContainsRune(in.Description, 0) {
		return in, Invalid(fmt.Sprintf("La descripción admite hasta %d caracteres.", MaxDescription))
	}
	if len(in.Files) == 0 {
		return in, Invalid("Añade al menos un archivo con contenido.")
	}
	if len(in.Files) > MaxFiles {
		return in, Invalid(fmt.Sprintf("Un fragmento admite hasta %d archivos. Parte lo demás en otro.", MaxFiles))
	}
	files, seen, total := slices.Clone(in.Files), map[string]bool{}, 0
	for i := range files {
		f := &files[i]
		f.Name = strings.TrimSpace(f.Name)
		if f.Name == "" {
			f.Name = "fragmento" + strconv.Itoa(i+1) + ".txt"
		}
		switch {
		case !validName(f.Name):
			return in, Invalid(fmt.Sprintf("El nombre del archivo %d no vale: hasta %d bytes, sin «/», «\\» ni caracteres invisibles.", i+1, MaxName))
		case seen[strings.ToLower(f.Name)]:
			return in, Invalid("Hay dos archivos llamados «" + f.Name + "»: cambia el nombre de uno.")
		case f.Content == "":
			return in, Invalid("«" + f.Name + "» está vacío.")
		case !utf8.ValidString(f.Content) || strings.ContainsRune(f.Content, 0):
			return in, Invalid("«" + f.Name + "» no es texto. Los fragmentos solo guardan texto.")
		case len(f.Content) > MaxFileBytes:
			return in, Invalid("«" + f.Name + "» pasa de 1 MiB. Súbelo a un proyecto o a los adjuntos de una versión.")
		}
		seen[strings.ToLower(f.Name)] = true
		total += len(f.Content)
	}
	if total > MaxTotalBytes {
		return in, Invalid("Entre todos los archivos pasan de 2 MiB. Parte el fragmento.")
	}
	in.Files = files
	return in, nil
}

func size(files []File) int {
	n := 0
	for _, f := range files {
		n += len(f.Name) + len(f.Content)
	}
	return n
}

// inTx corre f en una transacción de mantenimiento con el cerrojo de la persona: dos escrituras suyas no pasan juntas un tope.
func (s *Service) inTx(ctx context.Context, person uuid.UUID, f func(ctx context.Context, tx pgx.Tx) error) error {
	ctx = maintenance(ctx)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fragmentos:' || $1::text, 0))`, person.String()); err != nil {
		return err
	}
	if err := f(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// writeKind es la clase de estas escrituras en el contador de ritmo (text_writes), que no baja al borrar.
const writeKind = "fragmento"

// rate apunta una escritura de w en la transacción, o la niega. Cuenta por persona: sus agentes gastan el mismo cupo.
func (s *Service) rate(ctx context.Context, tx pgx.Tx, w Who) error {
	if s.PerHour <= 0 {
		return nil
	}
	account := w.Person
	if account == uuid.Nil {
		account = w.Account
	}
	q, now := store.New(tx), time.Now()
	if err := q.LockTextLimit(ctx, account); err != nil {
		return err
	}
	if err := q.PruneTextWrites(ctx, store.PruneTextWritesParams{Account: account, Before: pgtype.Timestamptz{Time: now.Add(-24 * time.Hour), Valid: true}}); err != nil {
		return err
	}
	rows, err := q.ListTextWrites(ctx, store.ListTextWritesParams{Account: account, Since: pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true}})
	if err != nil {
		return err
	}
	var at []time.Time
	for _, r := range rows {
		if r.Kind == writeKind {
			at = append(at, r.CreatedAt.Time)
		}
	}
	if len(at) >= s.PerHour {
		wait := max(at[len(at)-s.PerHour].Add(time.Hour).Sub(now), time.Second)
		return &Limit{Msg: fmt.Sprintf("Llegaste al máximo de %d cambios y comentarios en fragmentos por hora (lo de tus agentes cuenta). Vuelve a intentarlo dentro de %s.", s.PerHour, tope.Wait(wait)), Wait: wait}
	}
	return q.AddTextWrite(ctx, store.AddTextWriteParams{Account: account, Kind: writeKind, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true}})
}

func (s *Service) fits(ctx context.Context, person uuid.UUID, add int) error {
	if s.Fits == nil {
		return nil
	}
	err := s.Fits(ctx, person, int64(add))
	var full *quota.Exceeded
	if errors.As(err, &full) {
		return &Limit{Msg: "No queda espacio en tu cuenta. Libera sitio en Ajustes → Espacio."}
	}
	return err
}

func insertVersion(ctx context.Context, tx pgx.Tx, id uuid.UUID, rev int, in Input, w Who) error {
	raw, err := json.Marshal(in.Files)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO snippet_versions (snippet_id, rev, description, files, bytes, by_id, by_name) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		id, rev, in.Description, raw, size(in.Files), w.Account, w.Handle)
	return err
}

// Create guarda un fragmento nuevo.
func (s *Service) Create(ctx context.Context, w Who, in Input) (Fragment, error) {
	return s.create(ctx, w, in, nil)
}

func (s *Service) create(ctx context.Context, w Who, in Input, from *Fragment) (Fragment, error) {
	if w.Person == uuid.Nil {
		return Fragment{}, ErrNoAccount
	}
	in, err := Clean(in)
	if err != nil {
		return Fragment{}, err
	}
	if w.Agent && in.Visibility == Public {
		return Fragment{}, ErrAgentPublic
	}
	if in.Visibility == Public {
		if capped, err := s.capped(ctx); err != nil || capped {
			return Fragment{}, cmp.Or(err, ErrAboveCap)
		}
	}
	if err := s.fits(ctx, w.Person, size(in.Files)); err != nil {
		return Fragment{}, err
	}
	key := newKey()
	var fromID, fromOwner *uuid.UUID
	if from != nil {
		fromID, fromOwner = &from.ID, &from.Owner
	}
	err = s.inTx(ctx, w.Person, func(ctx context.Context, tx pgx.Tx) error {
		if err := s.rate(ctx, tx, w); err != nil {
			return err
		}
		if s.PerPerson > 0 {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM snippets WHERE owner_id = $1 AND deleted_at IS NULL`, w.Person).Scan(&n); err != nil {
				return err
			}
			if n >= s.PerPerson {
				return &Limit{Msg: fmt.Sprintf("Tienes %d fragmentos, que es el máximo (los de la papelera cuentan). Elimina alguno para crear otro.", n)}
			}
		}
		var id uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO snippets (key, owner_id, created_by, created_by_name, agent, visibility, description, forked_from, forked_owner)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, key, w.Person, w.Account, w.Handle, w.Agent, in.Visibility, in.Description, fromID, fromOwner).Scan(&id); err != nil {
			return err
		}
		return insertVersion(ctx, tx, id, 1, in, w)
	})
	if err != nil {
		return Fragment{}, err
	}
	return s.Get(ctx, w, key)
}

const reportedSQL = `EXISTS (SELECT 1 FROM reports r WHERE r.state = 'abierto' AND (r.target_kind = 'snippet' AND r.target_id = s.id::text
	OR r.target_kind = 'snippet-comment' AND r.target_id IN (SELECT c.id::text FROM snippet_comments c WHERE c.snippet_id = s.id)))`

const fragmentColumns = `SELECT s.id, s.key, s.owner_id, o.handle, s.created_by, s.created_by_name, s.agent, s.visibility, s.description, s.rev, s.content_rev,
	s.forked_from, coalesce(fo.handle, ''), s.hidden_at IS NOT NULL, s.hidden_reason, s.deleted_at IS NOT NULL,
	o.disabled_at IS NOT NULL OR o.deleted_at IS NOT NULL, s.created_at, s.updated_at, s.trashed_at IS NOT NULL, s.trashed_by, ` + reportedSQL

const fragmentFrom = ` FROM snippets s JOIN users o ON o.id = s.owner_id AND s.quarantined_at IS NULL LEFT JOIN users fo ON fo.id = s.forked_owner
JOIN snippet_versions v ON v.snippet_id = s.id AND v.rev = s.content_rev`

const fragmentSelect = fragmentColumns + `, v.files` + fragmentFrom

// listSelect es fragmentSelect sin el contenido: la base manda solo el nombre y el tamaño de cada archivo.
const listSelect = fragmentColumns + `, (SELECT jsonb_agg(jsonb_build_object('name', x.e->>'name', 'size', octet_length(x.e->>'content')) ORDER BY x.n)
	FROM jsonb_array_elements(v.files) WITH ORDINALITY AS x(e, n))` + fragmentFrom

func scan(row pgx.Row) (Fragment, error) {
	var f Fragment
	var raw []byte
	err := row.Scan(&f.ID, &f.Key, &f.Owner, &f.OwnerHandle, &f.CreatedBy, &f.CreatedByName, &f.Agent, &f.Visibility, &f.Description, &f.Rev, &f.ContentRev,
		&f.ForkedFrom, &f.ForkedOwner, &f.Hidden, &f.HiddenReason, &f.Deleted, &f.OwnerOff, &f.CreatedAt, &f.UpdatedAt, &f.Trashed, &f.TrashedBy, &f.Reported, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, ErrNotFound
	}
	if err != nil {
		return f, err
	}
	return f, json.Unmarshal(raw, &f.Files)
}

// Get lee un fragmento por su dirección. Lo que w no puede ver responde como lo que no existe.
func (s *Service) Get(ctx context.Context, w Who, key string) (Fragment, error) {
	if !ValidKey(key) {
		return Fragment{}, ErrNotFound
	}
	f, err := scan(s.pool.QueryRow(maintenance(ctx), fragmentSelect+` WHERE s.key = $1`, key))
	if err != nil {
		return Fragment{}, err
	}
	if !Visible(f, w) {
		return Fragment{}, ErrNotFound
	}
	if w.Person == uuid.Nil && !w.Admin { // con la visibilidad máxima puesta, sin cuenta no se lee ni con la dirección
		if capped, err := s.capped(ctx); err != nil || capped {
			return Fragment{}, cmp.Or(err, ErrNotFound)
		}
	}
	if f.Visibility == Private && !own(f, w) { // solo llega aquí la administración: sin registro no se enseña
		if err := audit.Write(maintenance(ctx), store.New(s.pool), audit.Event{Action: audit.SnippetPrivateRead, ResourceKind: "snippet", ResourceID: f.ID.String()}.
			By(authz.Actor{ID: w.Account, Handle: w.Handle, Kind: "person", Admin: true})); err != nil {
			return Fragment{}, err
		}
	}
	return f, nil
}

// ByID lee un fragmento sin comprobar quién mira: para moderación y avisos. No trae más que para saber qué es.
func (s *Service) ByID(ctx context.Context, id uuid.UUID) (Fragment, error) {
	return scan(s.pool.QueryRow(maintenance(ctx), listSelect+` WHERE s.id = $1`, id))
}

// MaxSearch es lo más largo que puede ser el texto que se busca en una lista, en bytes.
const MaxSearch = 200

// Page es qué trozo de una lista se quiere: desde la posición Offset (la web) o detrás del fragmento After (la API).
type Page struct {
	After         string
	Offset, Limit int
	// Text deja solo los que lo llevan en la descripción o en el nombre o el contenido de un archivo de la versión que se ve,
	// sin distinguir mayúsculas. Se suma a las condiciones de la lista: no alcanza nada que ella no alcance.
	Text string
}

// list lee un trozo de la lista de where, el cambiado más reciente primero, sin el contenido de los archivos.
func (s *Service) list(ctx context.Context, p Page, where string, args ...any) ([]Fragment, error) {
	ctx = maintenance(ctx)
	if p.Text != "" { // antes del cursor: también él se busca dentro de lo filtrado
		args = append(args, p.Text)
		t := `lower($` + strconv.Itoa(len(args)) + `::text)`
		where += ` AND (strpos(lower(s.description), ` + t + `) > 0 OR EXISTS (SELECT 1 FROM snippet_versions sv, jsonb_array_elements(sv.files) AS x(e)
			WHERE sv.snippet_id = s.id AND sv.rev = s.content_rev AND (strpos(lower(x.e->>'name'), ` + t + `) > 0 OR strpos(lower(x.e->>'content'), ` + t + `) > 0)))`
	}
	if p.After != "" {
		var id uuid.UUID
		var at time.Time
		err := s.pool.QueryRow(ctx, `SELECT s.id, s.updated_at FROM snippets s JOIN users o ON o.id = s.owner_id WHERE `+where+
			` AND s.key = $`+strconv.Itoa(len(args)+1), append(slices.Clone(args), p.After)...).Scan(&id, &at)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCursor
		}
		if err != nil {
			return nil, err
		}
		where += ` AND (s.updated_at, s.id) < ($` + strconv.Itoa(len(args)+1) + `, $` + strconv.Itoa(len(args)+2) + `)`
		args = append(args, at, id)
	}
	sql := listSelect + ` WHERE ` + where + ` ORDER BY s.updated_at DESC, s.id DESC LIMIT $` + strconv.Itoa(len(args)+1) + ` OFFSET $` + strconv.Itoa(len(args)+2)
	rows, err := s.pool.Query(ctx, sql, append(args, p.Limit, p.Offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Fragment
	for rows.Next() {
		f, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Mine son los fragmentos de w. Un agente solo ve los que él creó.
func (s *Service) Mine(ctx context.Context, w Who, p Page) ([]Fragment, error) {
	if w.Person == uuid.Nil {
		return nil, ErrNoAccount
	}
	var by *uuid.UUID
	if w.Agent {
		by = &w.Account
	}
	return s.list(ctx, p, `s.owner_id = $1 AND ($2::uuid IS NULL OR s.created_by = $2) AND s.deleted_at IS NULL AND s.trashed_at IS NULL`, w.Person, by)
}

// Trashed es la papelera de w. Un agente solo ve lo que creó y mandó él: lo que quitó una persona no lo recupera él.
func (s *Service) Trashed(ctx context.Context, w Who, p Page) ([]Fragment, error) {
	if w.Person == uuid.Nil {
		return nil, ErrNoAccount
	}
	var by *uuid.UUID
	if w.Agent {
		by = &w.Account
	}
	return s.list(ctx, p, `s.owner_id = $1 AND ($2::uuid IS NULL OR s.created_by = $2 AND s.trashed_by = $2) AND s.deleted_at IS NULL AND s.trashed_at IS NOT NULL`, w.Person, by)
}

// PublicOf son los públicos de una persona, los que salen en su perfil.
func (s *Service) PublicOf(ctx context.Context, person uuid.UUID, p Page) ([]Fragment, error) {
	return s.list(ctx, p, `s.owner_id = $1 AND s.visibility = 'publico' AND s.hidden_at IS NULL AND s.deleted_at IS NULL AND s.trashed_at IS NULL
		AND o.disabled_at IS NULL AND o.deleted_at IS NULL`, person)
}

// CountPublic es cuántos públicos tiene, para el enlace del perfil.
func (s *Service) CountPublic(ctx context.Context, person uuid.UUID) (n int, err error) {
	err = s.pool.QueryRow(maintenance(ctx), `SELECT count(*) FROM snippets WHERE owner_id = $1 AND visibility = 'publico' AND quarantined_at IS NULL AND hidden_at IS NULL AND deleted_at IS NULL AND trashed_at IS NULL`, person).Scan(&n)
	return n, err
}

// editable lee y bloquea el fragmento que w quiere cambiar.
func editable(ctx context.Context, tx pgx.Tx, w Who, key string) (Fragment, error) {
	f, err := scan(tx.QueryRow(ctx, fragmentSelect+` WHERE s.key = $1 FOR UPDATE OF s`, key))
	if err != nil {
		return f, err
	}
	if !Visible(f, w) {
		return f, ErrNotFound
	}
	if !CanEdit(f, w) {
		return f, ErrForbidden
	}
	return f, nil
}

// Update cambia un fragmento. Con base distinto de 0 no pisa una versión que quien edita no vio. Cambiar solo la visibilidad
// sube el número (un formulario viejo ya no vale) sin crear otra versión: la historia y sus direcciones no cambian.
func (s *Service) Update(ctx context.Context, w Who, key string, base int, in Input) (Fragment, error) {
	in, err := Clean(in)
	if err != nil {
		return Fragment{}, err
	}
	if w.Agent && in.Visibility == Public {
		return Fragment{}, ErrAgentPublic
	}
	if in.Visibility == Public {
		if capped, err := s.capped(ctx); err != nil || capped {
			return Fragment{}, cmp.Or(err, ErrAboveCap)
		}
	}
	cur, err := s.Get(ctx, w, key)
	if err != nil {
		return Fragment{}, err
	}
	if !CanEdit(cur, w) {
		return Fragment{}, ErrForbidden
	}
	changed := cur.Description != in.Description || !slices.Equal(cur.Files, in.Files)
	if changed {
		if err := s.fits(ctx, w.Person, size(in.Files)); err != nil {
			return Fragment{}, err
		}
	}
	err = s.inTx(ctx, w.Person, func(ctx context.Context, tx pgx.Tx) error {
		f, err := editable(ctx, tx, w, key)
		if err != nil {
			return err
		}
		if base != 0 && base != f.Rev || f.Rev != cur.Rev {
			return ErrStale
		}
		if w.Agent && reach(in.Visibility) > reach(f.Visibility) {
			return ErrAgentWiden
		}
		rev, content := f.Rev, f.ContentRev
		if changed {
			if err := s.rate(ctx, tx, w); err != nil {
				return err
			}
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM snippet_versions WHERE snippet_id = $1`, f.ID).Scan(&n); err != nil {
				return err
			}
			if n >= MaxVersions {
				return &Limit{Msg: fmt.Sprintf("Este fragmento ya guarda %d versiones, el máximo. Elimina alguna desde su historia o cópialo en uno nuevo.", n)}
			}
			rev++ // solo sube: el número de una versión eliminada no se vuelve a usar
			if err := insertVersion(ctx, tx, f.ID, rev, in, w); err != nil {
				return err
			}
			content = rev
		} else if in.Visibility != f.Visibility {
			// Sin contenido nuevo: un formulario abierto antes no devuelve la visibilidad de entonces.
			rev++
		}
		_, err = tx.Exec(ctx, `UPDATE snippets SET visibility = $2, description = $3, rev = $4, content_rev = $5, updated_at = now() WHERE id = $1`, f.ID, in.Visibility, in.Description, rev, content)
		return err
	})
	if err != nil {
		return Fragment{}, err
	}
	return s.Get(ctx, w, key)
}

func openReport(ctx context.Context, tx pgx.Tx, kind string, id uuid.UUID) (open bool, err error) {
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM reports WHERE state = 'abierto' AND target_kind = $1 AND target_id = $2)`, kind, id.String()).Scan(&open)
	return open, err
}

// held dice si hay un reporte abierto del fragmento o de alguno de sus comentarios.
func held(ctx context.Context, tx pgx.Tx, id uuid.UUID) (open bool, err error) {
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM reports r WHERE r.state = 'abierto' AND
		(r.target_kind = 'snippet' AND r.target_id = $1::text
		 OR r.target_kind = 'snippet-comment' AND r.target_id IN (SELECT c.id::text FROM snippet_comments c WHERE c.snippet_id = $1::uuid)))`, id).Scan(&open)
	return open, err
}

// Delete elimina de verdad el fragmento, con su historia y sus comentarios, también si estaba en la papelera. Eso es de una
// persona: lo que borra un agente va a la papelera (Trash). Con un reporte abierto deja de verse en el acto y se elimina al
// cerrarse el reporte (Sweep), la misma norma que en las conversaciones.
func (s *Service) Delete(ctx context.Context, w Who, key string) (f Fragment, err error) {
	if w.Person == uuid.Nil {
		return f, ErrNoAccount
	}
	if w.Agent {
		return s.Trash(ctx, w, key)
	}
	err = s.inTx(ctx, w.Person, func(ctx context.Context, tx pgx.Tx) error {
		if f, err = scan(tx.QueryRow(ctx, fragmentSelect+` WHERE s.key = $1 FOR UPDATE OF s`, key)); err != nil {
			return err
		}
		if !f.Trashed || f.Deleted || !own(f, w) {
			if !Visible(f, w) {
				return ErrNotFound
			}
			if !CanEdit(f, w) {
				return ErrForbidden
			}
		}
		keep, err := held(ctx, tx, f.ID)
		if err != nil {
			return err
		}
		if keep {
			_, err = tx.Exec(ctx, `UPDATE snippets SET deleted_at = now() WHERE id = $1`, f.ID)
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM snippets WHERE id = $1`, f.ID); err != nil {
			return err
		}
		return s.Purged.Record(ctx, store.New(tx), purgados.NewRow(purgados.Snippet, uuid.Nil, f.ID))
	})
	return f, err
}

// Trash manda un fragmento a la papelera: deja de verse y no se pierde nada.
func (s *Service) Trash(ctx context.Context, w Who, key string) (f Fragment, err error) {
	if w.Person == uuid.Nil {
		return f, ErrNoAccount
	}
	err = s.inTx(ctx, w.Person, func(ctx context.Context, tx pgx.Tx) error {
		if f, err = editable(ctx, tx, w, key); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE snippets SET trashed_at = now(), trashed_by = $2 WHERE id = $1`, f.ID, w.Account)
		return err
	})
	return f, err
}

// Restore saca un fragmento de la papelera. La persona dueña recupera cualquiera de los suyos; un agente, solo lo que creó y
// mandó él, y nunca uno público: volvería a publicarlo.
func (s *Service) Restore(ctx context.Context, w Who, key string) (Fragment, error) {
	if w.Person == uuid.Nil {
		return Fragment{}, ErrNoAccount
	}
	if !ValidKey(key) {
		return Fragment{}, ErrNotFound
	}
	err := s.inTx(ctx, w.Person, func(ctx context.Context, tx pgx.Tx) error {
		f, err := scan(tx.QueryRow(ctx, fragmentSelect+` WHERE s.key = $1 FOR UPDATE OF s`, key))
		if err != nil {
			return err
		}
		if !own(f, w) || !f.Trashed || f.Deleted || w.Agent && (f.TrashedBy == nil || *f.TrashedBy != w.Account) {
			return ErrNotFound
		}
		if w.Agent && f.Visibility == Public {
			return ErrForbidden
		}
		_, err = tx.Exec(ctx, `UPDATE snippets SET trashed_at = NULL, trashed_by = NULL WHERE id = $1`, f.ID)
		return err
	})
	if err != nil {
		return Fragment{}, err
	}
	return s.Get(ctx, w, key)
}

// Sweep elimina lo borrado que ya no tiene reportes abiertos. Se llama al cerrar un reporte.
func (s *Service) Sweep(ctx context.Context) error {
	ctx = maintenance(ctx)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var gone []purgados.Entry
	for _, x := range []struct {
		kind purgados.Kind
		sql  string
	}{
		{purgados.Snippet, `DELETE FROM snippets s WHERE s.deleted_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM reports r WHERE r.state = 'abierto' AND
			(r.target_kind = 'snippet' AND r.target_id = s.id::text
			 OR r.target_kind = 'snippet-comment' AND r.target_id IN (SELECT c.id::text FROM snippet_comments c WHERE c.snippet_id = s.id))) RETURNING s.id`},
		{purgados.SnippetComment, `DELETE FROM snippet_comments c WHERE c.deleted_at IS NOT NULL AND NOT EXISTS
			(SELECT 1 FROM reports r WHERE r.state = 'abierto' AND r.target_kind = 'snippet-comment' AND r.target_id = c.id::text) RETURNING c.id`},
	} {
		rows, err := tx.Query(ctx, x.sql)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		for _, id := range ids {
			gone = append(gone, purgados.NewRow(x.kind, uuid.Nil, id))
		}
	}
	if err := s.Purged.Record(ctx, store.New(tx), gone...); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Reapply vuelve a eliminar lo que dice una línea de la lista de lo eliminado, al restaurar un respaldo anterior. Repetirlo no
// hace nada. Si la versión eliminada es la que ese respaldo tenía a la vista, el fragmento pasa a enseñar la anterior; si no
// hay otra, se elimina entero.
func (s *Service) Reapply(ctx context.Context, e purgados.Entry) error {
	return s.inTx(ctx, e.ID, func(ctx context.Context, tx pgx.Tx) error {
		var sql []string
		args := []any{e.ID}
		switch e.Kind {
		case purgados.Snippet:
			sql = []string{`DELETE FROM snippets WHERE id = $1`}
		case purgados.SnippetComment:
			sql = []string{`DELETE FROM snippet_comments WHERE id = $1`}
		case purgados.SnippetVersion:
			args = append(args, e.Number)
			sql = []string{
				`UPDATE snippets s SET content_rev = o.rev FROM (SELECT max(rev) AS rev FROM snippet_versions WHERE snippet_id = $1 AND rev <> $2) o
					WHERE s.id = $1 AND s.content_rev = $2 AND o.rev IS NOT NULL`,
				`DELETE FROM snippets s WHERE s.id = $1 AND s.content_rev = $2`,
				`DELETE FROM snippet_versions WHERE snippet_id = $1 AND rev = $2`,
			}
		default:
			return fmt.Errorf("fragmentos: no se sabe volver a eliminar «%s»", e.Kind)
		}
		for _, q := range sql {
			if _, err := tx.Exec(ctx, q, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// Copy guarda como propios los archivos actuales de un fragmento que w puede ver, diciendo de dónde salen.
func (s *Service) Copy(ctx context.Context, w Who, key string) (Fragment, error) {
	from, err := s.Get(ctx, w, key)
	if err != nil {
		return Fragment{}, err
	}
	// Lo privado ajeno que ve la administración por una denuncia no se copia.
	if from.Hidden || from.Deleted || from.Trashed || from.OwnerOff || from.Visibility == Private && !own(from, w) {
		return Fragment{}, ErrNotFound
	}
	// La copia nace secreta (o privada, si el original lo era): publicar es una decisión aparte.
	vis := Secret
	if from.Visibility == Private {
		vis = Private
	}
	return s.create(ctx, w, Input{Description: from.Description, Visibility: vis, Files: from.Files}, &from)
}

// Origin es el original de una copia si w puede enlazarlo: es público o es suyo. El enlace de un secreto ajeno no se enseña,
// porque la copia la leen otros.
func (s *Service) Origin(ctx context.Context, w Who, f Fragment) (Fragment, bool) {
	if f.ForkedFrom == nil {
		return Fragment{}, false
	}
	from, err := s.ByID(ctx, *f.ForkedFrom)
	if err != nil || !Visible(from, w) || from.Visibility != Public && !own(from, w) {
		return Fragment{}, false
	}
	return from, true
}

// Version es una versión de la historia.
type Version struct {
	Rev         int
	Description string
	ByName      string
	Bytes       int
	At          time.Time
	Files       []File // solo en VersionAt
}

// Versions es la historia, la más nueva primero. Quien la pide ya pasó por Get.
func (s *Service) Versions(ctx context.Context, f Fragment) ([]Version, error) {
	rows, err := s.pool.Query(maintenance(ctx), `SELECT rev, description, by_name, bytes, created_at FROM snippet_versions WHERE snippet_id = $1 ORDER BY rev DESC`, f.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Version
	for rows.Next() {
		var v Version
		if err := rows.Scan(&v.Rev, &v.Description, &v.ByName, &v.Bytes, &v.At); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// VersionAt es una versión con sus archivos.
func (s *Service) VersionAt(ctx context.Context, f Fragment, rev int) (Version, error) {
	if rev == f.Rev { // el número actual, aunque solo haya cambiado la visibilidad
		rev = f.ContentRev
	}
	v := Version{Rev: rev}
	var raw []byte
	err := s.pool.QueryRow(maintenance(ctx), `SELECT description, by_name, bytes, created_at, files FROM snippet_versions WHERE snippet_id = $1 AND rev = $2`, f.ID, rev).
		Scan(&v.Description, &v.ByName, &v.Bytes, &v.At, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	if err != nil {
		return v, err
	}
	return v, json.Unmarshal(raw, &v.Files)
}

// DeleteVersion elimina de verdad una versión anterior (algo que no debió guardarse). Con un reporte abierto no se puede.
func (s *Service) DeleteVersion(ctx context.Context, w Who, key string, rev int) (f Fragment, err error) {
	if w.Person == uuid.Nil || w.Agent {
		return f, ErrForbidden
	}
	err = s.inTx(ctx, w.Person, func(ctx context.Context, tx pgx.Tx) error {
		if f, err = editable(ctx, tx, w, key); err != nil {
			return err
		}
		if rev == f.Rev || rev == f.ContentRev {
			return ErrLastVersion
		}
		keep, err := held(ctx, tx, f.ID)
		if err != nil {
			return err
		}
		if keep {
			return Invalid("Hay un reporte abierto sobre este fragmento: la versión se podrá eliminar cuando se cierre.")
		}
		tag, err := tx.Exec(ctx, `DELETE FROM snippet_versions WHERE snippet_id = $1 AND rev = $2`, f.ID, rev)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return s.Purged.Record(ctx, store.New(tx), purgados.NewSnippetVersion(f.ID, rev))
	})
	return f, err
}

// Comment es un comentario de un fragmento.
type Comment struct {
	ID         uuid.UUID
	Snippet    uuid.UUID
	AuthorID   *uuid.UUID
	AuthorName string
	Agent      bool
	Body       string
	Hidden     bool
	CreatedAt  time.Time
}

const commentSelect = `SELECT id, snippet_id, author_id, author_name, agent, body, hidden_at IS NOT NULL, created_at FROM snippet_comments`

func scanComment(row pgx.Row) (c Comment, err error) {
	err = row.Scan(&c.ID, &c.Snippet, &c.AuthorID, &c.AuthorName, &c.Agent, &c.Body, &c.Hidden, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return c, err
}

// CommentsPerPage es cuántos comentarios pinta una página: con MaxComment, 2 MiB de texto como mucho.
const CommentsPerPage = 50

// Comments da como mucho limit comentarios, en orden, de un fragmento que ya se leyó con Get: los que siguen al comentario
// after («» desde el primero) saltando offset; more dice si quedan. Nunca todos de una vez: un fragmento admite MaxComments de
// MaxComment cada uno. El texto de uno oculto solo va a quien lo escribió y a la administración.
func (s *Service) Comments(ctx context.Context, w Who, f Fragment, after string, offset, limit int) (out []Comment, more bool, err error) {
	sql, args := commentSelect+` WHERE snippet_id = $1 AND deleted_at IS NULL`, []any{f.ID, limit + 1, offset}
	if after != "" {
		id, err := uuid.Parse(after)
		if err != nil {
			return nil, false, ErrCursor
		}
		var at time.Time
		err = s.pool.QueryRow(maintenance(ctx), `SELECT created_at FROM snippet_comments WHERE snippet_id = $1 AND id = $2 AND deleted_at IS NULL`, f.ID, id).Scan(&at)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, ErrCursor
		}
		if err != nil {
			return nil, false, err
		}
		sql, args = sql+` AND (created_at, id) > ($4, $5)`, append(args, at, id)
	}
	rows, err := s.pool.Query(maintenance(ctx), sql+` ORDER BY created_at, id LIMIT $2 OFFSET $3`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, false, err
		}
		if c.Hidden && !w.Admin && !(c.AuthorID != nil && *c.AuthorID == w.Account) {
			c.Body = ""
		}
		out = append(out, c)
	}
	if more = len(out) > limit; more {
		out = out[:limit]
	}
	return out, more, rows.Err()
}

// CommentPage es en qué página (desde 1, de CommentsPerPage) sale el comentario id del fragmento.
func (s *Service) CommentPage(ctx context.Context, f Fragment, id uuid.UUID) (int, error) {
	var before int
	err := s.pool.QueryRow(maintenance(ctx), `SELECT count(*) FROM snippet_comments c, snippet_comments x
		WHERE x.id = $2 AND c.snippet_id = $1 AND c.deleted_at IS NULL AND (c.created_at, c.id) < (x.created_at, x.id)`, f.ID, id).Scan(&before)
	return before/CommentsPerPage + 1, err
}

// CommentAuthors son las cuentas que comentaron el fragmento, sin traer sus textos.
func (s *Service) CommentAuthors(ctx context.Context, f Fragment) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(maintenance(ctx), `SELECT DISTINCT author_id FROM snippet_comments WHERE snippet_id = $1 AND deleted_at IS NULL AND author_id IS NOT NULL`, f.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// CommentByID lee un comentario sin comprobar quién mira: para moderación.
func (s *Service) CommentByID(ctx context.Context, id uuid.UUID) (Comment, error) {
	return scanComment(s.pool.QueryRow(maintenance(ctx), commentSelect+` WHERE id = $1`, id))
}

// AddComment comenta un fragmento que w puede ver. Quien bloqueó la dueña no comenta.
func (s *Service) AddComment(ctx context.Context, w Who, key, body string) (Fragment, Comment, error) {
	f, err := s.Get(ctx, w, key)
	if err != nil {
		return f, Comment{}, err
	}
	if w.Account == uuid.Nil || f.Hidden || f.Deleted || f.Trashed || f.OwnerOff || f.Visibility == Private && !own(f, w) {
		return f, Comment{}, ErrForbidden
	}
	body = strings.ReplaceAll(strings.TrimSpace(body), "\r\n", "\n")
	switch {
	case body == "":
		return f, Comment{}, Invalid("El comentario está vacío.")
	case len(body) > MaxComment || !utf8.ValidString(body) || strings.ContainsRune(body, 0):
		return f, Comment{}, Invalid("El comentario es demasiado largo: el máximo son 40 KiB.")
	}
	if w.Person != uuid.Nil { // ocupa el espacio de quien lo escribe, no el de la dueña
		if err := s.fits(ctx, w.Person, len(body)); err != nil {
			return f, Comment{}, err
		}
	}
	var c Comment
	err = s.inTx(ctx, f.Owner, func(ctx context.Context, tx pgx.Tx) error {
		var blocked bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_blocks WHERE blocker_id = $1 AND blocked_id = ANY($2))`,
			f.Owner, []uuid.UUID{w.Account, w.Person}).Scan(&blocked); err != nil {
			return err
		}
		if blocked {
			return ErrBlocked
		}
		if err := s.rate(ctx, tx, w); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM snippet_comments WHERE snippet_id = $1`, f.ID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxComments {
			return &Limit{Msg: fmt.Sprintf("Este fragmento ya tiene %d comentarios, el máximo.", n)}
		}
		c, err = scanComment(tx.QueryRow(ctx, `INSERT INTO snippet_comments (snippet_id, author_id, author_name, agent, body) VALUES ($1,$2,$3,$4,$5)
			RETURNING id, snippet_id, author_id, author_name, agent, body, hidden_at IS NOT NULL, created_at`, f.ID, w.Account, w.Handle, w.Agent, body))
		return err
	})
	return f, c, err
}

// CanDeleteComment: quien lo escribió, la dueña del fragmento y la administración. Borrar un comentario lo elimina de verdad,
// así que es de personas: un agente no, tampoco los suyos.
func CanDeleteComment(f Fragment, c Comment, w Who) bool {
	if w.Account == uuid.Nil || w.Agent {
		return false
	}
	return w.Admin || c.AuthorID != nil && *c.AuthorID == w.Account || w.Person == f.Owner
}

// DeleteComment elimina de verdad un comentario; con un reporte abierto, al cerrarse (Sweep).
func (s *Service) DeleteComment(ctx context.Context, w Who, key string, id uuid.UUID) (Fragment, Comment, error) {
	f, err := s.Get(ctx, w, key)
	if err != nil {
		return f, Comment{}, err
	}
	c, err := s.CommentByID(ctx, id)
	if err != nil || c.Snippet != f.ID {
		return f, c, ErrNotFound
	}
	if !CanDeleteComment(f, c, w) {
		return f, c, ErrForbidden
	}
	err = s.inTx(ctx, f.Owner, func(ctx context.Context, tx pgx.Tx) error {
		keep, err := openReport(ctx, tx, "snippet-comment", id)
		if err != nil {
			return err
		}
		q := `DELETE FROM snippet_comments WHERE id = $1`
		if keep {
			q = `UPDATE snippet_comments SET deleted_at = now() WHERE id = $1`
		}
		if _, err = tx.Exec(ctx, q, id); err != nil || keep {
			return err
		}
		return s.Purged.Record(ctx, store.New(tx), purgados.NewRow(purgados.SnippetComment, uuid.Nil, id))
	})
	return f, c, err
}

// Hide oculta un fragmento (moderación): deja de verse, salvo para su dueña y la administración. No borra nada.
func (s *Service) Hide(ctx context.Context, id, by uuid.UUID, reason string) (bool, error) {
	tag, err := s.pool.Exec(maintenance(ctx), `UPDATE snippets SET hidden_at = now(), hidden_reason = $3, hidden_by = $2 WHERE id = $1 AND hidden_at IS NULL`, id, by, reason)
	return tag.RowsAffected() > 0, err
}

// Show vuelve a enseñar un fragmento oculto.
func (s *Service) Show(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := s.pool.Exec(maintenance(ctx), `UPDATE snippets SET hidden_at = NULL, hidden_reason = '', hidden_by = NULL WHERE id = $1 AND hidden_at IS NOT NULL`, id)
	return tag.RowsAffected() > 0, err
}

// ShowComment vuelve a enseñar un comentario oculto.
func (s *Service) ShowComment(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := s.pool.Exec(maintenance(ctx), `UPDATE snippet_comments SET hidden_at = NULL WHERE id = $1 AND hidden_at IS NOT NULL`, id)
	return tag.RowsAffected() > 0, err
}

// HideComment oculta un comentario.
func (s *Service) HideComment(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := s.pool.Exec(maintenance(ctx), `UPDATE snippet_comments SET hidden_at = now() WHERE id = $1 AND hidden_at IS NULL`, id)
	return tag.RowsAffected() > 0, err
}

// ExportTextBytes es cuánto texto mete «Descargar tus datos» de cada sección de fragmentos: el archivo se arma en memoria y
// una cuenta puede guardar GiB. Lo que no cabe se nombra igual y dice dónde está; va primero lo de ahora y lo más nuevo.
const ExportTextBytes = 16 << 20

const exportElsewhere = `'No cabe en este archivo: está en /fragmentos/' || s.key`

// Export es la sección «fragmentos» de «Descargar tus datos»: los suyos con su historia, sin los comentarios ajenos.
func Export(ctx context.Context, pool *pgxpool.Pool, person uuid.UUID) (raw []byte, err error) {
	err = pool.QueryRow(maintenance(ctx), `WITH fit AS (
			SELECT v.id, sum(octet_length(v.files::text)) OVER (ORDER BY (v.rev = s.content_rev) DESC, v.created_at DESC, v.id DESC) <= $2 AS fits
			FROM snippet_versions v JOIN snippets s ON s.id = v.snippet_id WHERE s.owner_id = $1)
		SELECT coalesce(json_agg(x ORDER BY x.creado), '[]')::text FROM (
		SELECT s.key AS direccion, s.visibility AS visibilidad, s.description AS descripcion, s.created_by_name AS creado_por, s.created_at AS creado,
			(SELECT json_agg(CASE WHEN fit.fits THEN json_build_object('version', v.rev, 'fecha', v.created_at, 'por', v.by_name, 'archivos', v.files)
					ELSE json_build_object('version', v.rev, 'fecha', v.created_at, 'por', v.by_name, 'contenido_omitido', `+exportElsewhere+` || '/historia') END ORDER BY v.rev)
			 FROM snippet_versions v JOIN fit ON fit.id = v.id WHERE v.snippet_id = s.id) AS versiones
		FROM snippets s WHERE s.owner_id = $1 AND s.quarantined_at IS NULL) x`, person, ExportTextBytes).Scan(&raw)
	return raw, err
}

// ExportComments son los comentarios que escribieron esas cuentas (la persona y sus agentes).
func ExportComments(ctx context.Context, pool *pgxpool.Pool, accounts []uuid.UUID) (raw []byte, err error) {
	err = pool.QueryRow(maintenance(ctx), `WITH fit AS (
			SELECT id, sum(octet_length(to_json(body)::text)) OVER (ORDER BY created_at DESC, id) <= $2 AS fits
			FROM snippet_comments WHERE author_id = ANY($1))
		SELECT coalesce(json_agg(json_strip_nulls(to_json(x)) ORDER BY x.fecha), '[]')::text FROM (
		SELECT c.author_name AS autor, CASE WHEN fit.fits THEN c.body END AS texto,
			CASE WHEN NOT fit.fits THEN `+exportElsewhere+` END AS texto_omitido, c.created_at AS fecha
		FROM snippet_comments c JOIN fit ON fit.id = c.id JOIN snippets s ON s.id = c.snippet_id) x`, accounts, ExportTextBytes).Scan(&raw)
	return raw, err
}
