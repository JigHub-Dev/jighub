// Package issueload mete en un proyecto sin issues ni propuestas el archivo que otra instalación exportó (formato en
// internal/issuefile; diseño en docs/diseno/EXPORTAR-ISSUES.md).
//
// Reglas: solo una persona que mantiene el proyecto; el archivo se da por hostil; primero se comprueba entero y se enseña lo que
// trae, y al confirmar entra todo en una transacción o no entra nada; nadie recibe avisos; los autores son «importado:nombre»,
// sin cuenta, y un nombre solo se enlaza a una cuenta de aquí cuando esa persona lo confirma.
package issueload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/espacio"
	"jighub/internal/idioma"
	"jighub/internal/issuefile"
	"jighub/internal/md"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// TTL es cuánto espera un archivo subido a que se confirme.
const TTL = 24 * time.Hour

// dirName cuelga de JIGHUB_DATA_DIR; el respaldo no la lleva (deploy/backup/backup.sh).
const dirName = "importaciones-issues"

// Las fases de un trabajo: comprobar el archivo y, tras confirmar, meterlo.
const (
	PhaseCheck = "check"
	PhaseApply = "apply"
)

// Los rechazos que se le enseñan a una persona.
var (
	ErrNotAllowed = idioma.NuevoError(textos.IssuesICargaNoPermitido)
	ErrNotEmpty   = idioma.NuevoError(textos.IssuesICargaNoVacio)
	ErrBusy       = idioma.NuevoError(textos.IssuesICargaEsperando)
	ErrNotFound   = idioma.NuevoError(textos.IssuesICargaNoExiste)
	ErrNotReady   = idioma.NuevoError(textos.IssuesICargaNoLista)
	ErrNoPerson   = idioma.NuevoError(textos.IssuesICargaSinPersona)
	ErrNoName     = idioma.NuevoError(textos.IssuesICargaSinNombre)
	ErrTaken      = idioma.NuevoError(textos.IssuesICargaTomado)
)

// Service recibe, comprueba, mete y barre los archivos. Q, Authz y Conv tienen que consultar por db.Joined.
type Service struct {
	Pool  *pgxpool.Pool
	Q     store.Querier
	Authz *authz.Authorizer
	Conv  *conv.Service
	Space *espacio.Service // nil: sin cuota de espacio
	Audit *audit.Recorder
	Dir   string // JIGHUB_DATA_DIR
	// Enqueue encola la fase del archivo.
	Enqueue func(ctx context.Context, id uuid.UUID, phase string) error
	// Images es JIGHUB_ISSUE_IMAGES: apagado, las imágenes del archivo no entran y sus textos se quedan sin ellas.
	Images bool
	// Max son los topes del archivo; el cero son los de issuefile.
	Max issuefile.Limits
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) max() issuefile.Limits {
	if s.Max == (issuefile.Limits{}) {
		return issuefile.DefaultLimits
	}
	return s.Max
}

func (s *Service) path(id uuid.UUID) string { return filepath.Join(s.Dir, dirName, id.String()+".zip") }

// Allowed es la regla de quién importa: una persona que mantiene el proyecto, o su agente. La API la pregunta además del permiso
// del token.
func (s *Service) Allowed(ctx context.Context, p store.Project, u store.User) bool {
	if u.Kind == "agent" { // con authz.IssuesImport marcado en un token y quien responde por él pudiendo hoy
		return s.Authz.RecheckBacked(ctx, &u.ID, authz.IssuesImport, authz.ProjectRes(p)) == nil
	}
	return s.Authz.Can(ctx, authz.ActorOf(u), authz.ProjectSettings, authz.ProjectRes(p))
}

func (s *Service) log(ctx context.Context, p store.Project, u store.User, action, result, ip string, detail map[string]any) {
	s.Audit.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "project", ResourceID: p.ID.String(), Result: result, IP: ip, Detail: detail}.By(authz.ActorIn(ctx, u)))
}

// Empty dice si el proyecto puede recibir un archivo: sin issues, sin propuestas y sin ningún número repartido.
func (s *Service) Empty(ctx context.Context, p store.Project) (bool, error) {
	has, err := s.Q.ProjectHasNumbered(ctx, p.ID)
	return !has, err
}

// Receive guarda el archivo que llega en body y encola su comprobación. body no se carga en memoria.
func (s *Service) Receive(ctx context.Context, p store.Project, u store.User, body io.Reader, ip string) (store.IssueFileImport, error) {
	var none store.IssueFileImport
	if !s.Allowed(ctx, p, u) {
		return none, ErrNotAllowed
	}
	if authz.DiskFull() {
		return none, authz.ErrDiskFull
	}
	if empty, err := s.Empty(ctx, p); err != nil {
		return none, err
	} else if !empty {
		return none, ErrNotEmpty
	}
	list, err := s.Q.ListFileImports(ctx, p.ID)
	if err != nil {
		return none, err
	}
	for _, x := range list {
		if waiting(x.State) && x.ExpiresAt.Time.After(s.now()) {
			return none, ErrBusy
		}
	}
	if err := s.Space.CheckRoom(ctx, p.OrgID, 1); err != nil {
		return none, err
	}
	if err := os.MkdirAll(filepath.Join(s.Dir, dirName), 0o700); err != nil {
		return none, err
	}
	tmp, err := os.CreateTemp(filepath.Join(s.Dir, dirName), "subida-*.part")
	if err != nil {
		return none, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name()) // ya renombrado: no queda nada que borrar
	}()
	max := s.max()
	n, err := io.Copy(tmp, io.LimitReader(body, max.ArchiveBytes+1))
	if err != nil {
		return none, err
	}
	// Lo que se ve sin recorrerlo se rechaza ya, con el motivo delante de quien sube.
	a, err := issuefile.Open(tmp, n, max)
	if err != nil {
		return none, err
	}
	if _, err := a.Manifest(); err != nil {
		return none, err
	}
	if err := tmp.Close(); err != nil {
		return none, err
	}
	row, err := s.Q.InsertFileImport(ctx, store.InsertFileImportParams{ProjectID: p.ID, RequestedBy: u.ID, Bytes: n,
		ExpiresAt: pgtype.Timestamptz{Time: s.now().Add(TTL), Valid: true}})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return none, ErrBusy
	}
	if err != nil {
		return none, err
	}
	if s.Space.Enforced() {
		if err := s.Space.HoldFor(ctx, p.OrgID, row.ID, n, TTL); err != nil {
			s.Fail(ctx, row.ID, "No cabe en el espacio de la organización.")
			return none, err
		}
	}
	if err := os.Rename(tmp.Name(), s.path(row.ID)); err != nil {
		s.Fail(ctx, row.ID, "No se pudo guardar el archivo. Súbelo otra vez.")
		return none, err
	}
	if err := s.Enqueue(ctx, row.ID, PhaseCheck); err != nil {
		s.Fail(ctx, row.ID, "No se pudo encolar. Súbelo otra vez.")
		return none, err
	}
	s.log(ctx, p, u, audit.IssueLoadUploaded, audit.OK, ip, map[string]any{"import": row.ID.String(), "bytes": n})
	return row, nil
}

func waiting(state string) bool {
	return state == "uploaded" || state == "checked" || state == "confirmed"
}

// ShownState es el estado que se enseña: lo que esperaba y ya venció sale como caducado aunque el barrido no haya pasado.
func ShownState(x store.IssueFileImport, now time.Time) string {
	if waiting(x.State) && !x.ExpiresAt.Time.After(now) {
		return "expired"
	}
	return x.State
}

// own devuelve la fila id si es de ese proyecto.
func (s *Service) own(ctx context.Context, p store.Project, id uuid.UUID) (store.IssueFileImport, error) {
	row, err := s.Q.GetFileImport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.ProjectID != p.ID) {
		return store.IssueFileImport{}, ErrNotFound
	}
	return row, err
}

// Confirm manda meter un archivo ya comprobado. Solo quien lo subió: es quien vio de dónde sale.
func (s *Service) Confirm(ctx context.Context, p store.Project, u store.User, id uuid.UUID, ip string) error {
	if !s.Allowed(ctx, p, u) {
		return ErrNotAllowed
	}
	row, err := s.own(ctx, p, id)
	if err != nil {
		return err
	}
	if row.RequestedBy != u.ID {
		return ErrNotFound
	}
	if empty, err := s.Empty(ctx, p); err != nil {
		return err
	} else if !empty {
		return ErrNotEmpty
	}
	n, err := s.Q.ConfirmFileImport(ctx, store.ConfirmFileImportParams{ID: id, RequestedBy: u.ID})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotReady
	}
	s.log(ctx, p, u, audit.IssueLoadConfirmed, audit.OK, ip, map[string]any{"import": id.String()})
	if err := s.Enqueue(ctx, id, PhaseApply); err != nil {
		s.Fail(ctx, id, "No se pudo encolar. Súbelo otra vez.")
		return err
	}
	return nil
}

// Discard tira un archivo que aún no se confirmó.
func (s *Service) Discard(ctx context.Context, p store.Project, u store.User, id uuid.UUID, ip string) error {
	if !s.Allowed(ctx, p, u) {
		return ErrNotAllowed
	}
	n, err := s.Q.DiscardFileImport(ctx, store.DiscardFileImportParams{ID: id, ProjectID: p.ID})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	s.remove(ctx, id)
	s.log(ctx, p, u, audit.IssueLoadDiscarded, audit.OK, ip, map[string]any{"import": id.String()})
	return nil
}

// Fail deja el archivo como fallido con why, que se le enseña a quien lo subió, y lo borra. Anotarlo no depende de ctx: la
// petición pudo cortarse o el plazo del trabajo vencer.
func (s *Service) Fail(ctx context.Context, id uuid.UUID, why string) {
	ctx = context.WithoutCancel(ctx)
	if _, err := s.Q.FailFileImport(ctx, store.FailFileImportParams{ID: id, Error: why}); err != nil {
		slog.Error("importar issues: no se pudo anotar el fallo", "archivo", id, "error", err)
		return
	}
	s.remove(ctx, id)
}

// remove borra el archivo y suelta su sitio.
func (s *Service) remove(ctx context.Context, id uuid.UUID) {
	if err := os.Remove(s.path(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Error("importar issues: no se pudo borrar el archivo", "archivo", id, "error", err)
		return
	}
	if s.Space.Enforced() {
		if err := s.Space.Unhold(ctx, id); err != nil {
			slog.Warn("importar issues: no se soltó el espacio apartado", "archivo", id, "error", err)
		}
	}
}

// Run hace la fase que le toque al archivo id: comprobarlo o meterlo. Devuelve error solo si merece la pena reintentar; lo
// demás queda anotado en la fila.
func (s *Service) Run(ctx context.Context, id uuid.UUID) error {
	row, err := s.Q.GetFileImport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if (row.State != "uploaded" && row.State != "confirmed") || !row.ExpiresAt.Time.After(s.now()) {
		return nil
	}
	p, err := s.Q.GetProjectByID(ctx, row.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		s.Fail(ctx, id, "El proyecto ya no existe.")
		return nil
	}
	if err != nil {
		return err
	}
	u, err := s.Q.GetUser(ctx, row.RequestedBy)
	if err != nil {
		return err
	}
	// abort deshace la transacción que importa, si ya se abrió: anotar el fallo toca la fila que ella tiene tomada.
	abort := func() {}
	deny := func(why string) error {
		abort()
		s.Fail(ctx, id, why)
		s.log(context.WithoutCancel(ctx), p, u, audit.IssueLoadFailed, audit.Denied, "", map[string]any{"import": id.String(), "reason": why})
		return nil
	}
	recheck := func() (bool, error) {
		act := authz.ProjectSettings
		if u.Kind == "agent" {
			act = authz.IssuesImport
		}
		err := s.Authz.RecheckBacked(ctx, &u.ID, act, authz.ProjectRes(p))
		if errors.Is(err, authz.ErrRevoked) {
			return false, deny(err.Error())
		}
		return err == nil, err
	}
	if ok, err := recheck(); !ok {
		return err
	}
	if authz.DiskFull() {
		return deny(authz.ErrDiskFull.Error())
	}
	f, err := os.Open(s.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return deny("El archivo ya no está. Súbelo otra vez.")
	}
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	a, err := issuefile.Open(f, st.Size(), s.max())
	if errors.Is(err, issuefile.ErrInvalid) {
		return deny(err.Error())
	}
	if err != nil {
		return err
	}

	l := &loading{a: a, max: s.max(), p: p, q: s.Q, dry: row.State == "uploaded", now: s.now(), images: s.Images, importer: u.ID}
	// room dice si lo que entraría cabe: el texto en el espacio de la organización y las imágenes en el de quien importa. Si
	// no, no entra nada.
	room := func() (bool, error) {
		err := s.room(ctx, p.OrgID, u.ID, int64(l.stored), l.imageBytes+l.fileBytes)
		var full *quota.Exceeded
		if errors.As(err, &full) {
			return false, deny("No cabe en el espacio: " + full.Error())
		}
		return err == nil, err
	}
	// final rechaza del todo lo que volvería a salir igual; lo demás se devuelve y se reintenta.
	final := func(err error) error {
		if why, ok := fixed(ctx, err); ok {
			return deny(why)
		}
		return err
	}

	// Comprobar solo lee: sin transacción, que en un archivo grande tendría ocupada una conexión y la instantánea media hora.
	if l.dry {
		if err := l.run(ctx); err != nil {
			return final(err)
		}
		if ok, err := room(); !ok {
			return err
		}
		sum := l.sum
		_, err := s.Q.SetFileImportChecked(ctx, store.SetFileImportCheckedParams{
			ID:           id,
			Source:       sum.source,
			ExportedBy:   sum.exportedBy,
			ExportedAt:   pgtype.Timestamptz{Time: sum.exportedAt, Valid: true},
			Issues:       int32(sum.issues),
			Comments:     int32(sum.comments),
			Neutralised:  int32(sum.neutralised),
			Untyped:      int32(sum.untyped),
			UnknownTypes: sum.unknownTypes,
			Images:       int32(sum.images),
			ImagesLost:   int32(sum.imagesLost),
		})
		return err
	}

	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	abort = func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }
	defer abort()
	inTx, done := db.WithTx(ctx, tx)
	defer done()
	q := store.New(tx)
	l.q = q
	// La fila queda tomada hasta el final: el barrido no la caduca a media importación.
	if _, err := l.q.LockConfirmedFileImport(inTx, id); errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	// El texto de búsqueda se llena una vez, con todo escrito: fila a fila, cada comentario era una sentencia más.
	if err := q.DeferIssueSearch(inTx); err != nil {
		return err
	}
	if err := l.run(inTx); err != nil {
		return final(err)
	}
	var created []uuid.UUID
	for _, info := range l.infos {
		created = append(created, info.id)
	}
	if err := q.FillIssueSearch(inTx, created); err != nil {
		return final(err)
	}
	if ok, err := room(); !ok {
		return err
	}
	sum := l.sum
	if err := s.Conv.StoredIn(inTx, q, p.ID, l.stored); err != nil {
		return final(err)
	}
	if ok, err := recheck(); !ok {
		return err
	}
	n, err := l.q.FinishFileImport(inTx, store.FinishFileImportParams{ID: id, Issues: int32(sum.issues), Comments: int32(sum.comments), Neutralised: int32(sum.neutralised),
		Untyped: int32(sum.untyped), UnknownTypes: sum.unknownTypes, Images: int32(sum.images), ImagesLost: int32(sum.imagesLost)})
	if err != nil {
		return err
	}
	if n == 0 { // caducó o se canceló mientras entraba
		return nil
	}
	if err := tx.Commit(inTx); err != nil {
		return final(err)
	}
	s.remove(ctx, id)
	s.log(ctx, p, u, audit.IssueLoadDone, audit.OK, "", map[string]any{"import": id.String(), "source": sum.source, "issues": sum.issues, "comments": sum.comments})
	return nil
}

// room comprueba que quepan text bytes en el espacio de la organización y pictures en el de la persona que importa, juntos
// si son el mismo.
func (s *Service) room(ctx context.Context, org, importer uuid.UUID, text, pictures int64) error {
	if !s.Space.Enforced() {
		return nil
	}
	mine := espacio.Person(importer)
	owner, err := s.Space.OwnerOf(ctx, org)
	if err != nil {
		return err
	}
	if owner == mine {
		text, pictures = text+pictures, 0
	}
	if _, err := s.Space.Balance(ctx, owner, max(text, 1), nil); err != nil {
		return err
	}
	if pictures > 0 {
		_, err = s.Space.Balance(ctx, mine, pictures, nil)
	}
	return err
}

// fixed dice si err volvería a salir igual al repetir todo el archivo, y qué se le cuenta a quien lo subió.
func fixed(ctx context.Context, err error) (string, bool) {
	var full *quota.Exceeded
	var pe *pgconn.PgError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "Tardó más de lo que puede durar una importación: el archivo es demasiado grande. No entró nada.", true
	case errors.Is(err, issuefile.ErrInvalid), errors.Is(err, ErrNotEmpty), errors.Is(err, md.ErrUnreadable):
		return err.Error(), true
	case errors.As(err, &full), accounts.KindOf(err) == accounts.KindConflict: // la cuota o el tope de texto del proyecto
		return err.Error(), true
	// Datos que la base no admite (22), restricciones (23) y topes de la base (54).
	case errors.As(err, &pe) && (strings.HasPrefix(pe.Code, "22") || strings.HasPrefix(pe.Code, "23") || strings.HasPrefix(pe.Code, "54")):
		return "Algo del archivo no se puede guardar aquí. No entró nada.", true
	}
	return "", false
}

// Sweep caduca lo que nadie confirmó y borra los archivos que ya no tienen fila que los sostenga.
func (s *Service) Sweep(ctx context.Context) error {
	if _, err := s.Q.ExpireOverdueFileImports(ctx); err != nil {
		return err
	}
	if _, err := s.Q.ForgetOldFileImports(ctx); err != nil {
		return err
	}
	// Primero la carpeta y después las filas: un archivo que aparezca entre las dos lecturas no se toca.
	files, err := os.ReadDir(filepath.Join(s.Dir, dirName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := s.Q.ListLiveFileImports(ctx)
	if err != nil {
		return err
	}
	live := map[uuid.UUID]bool{}
	for _, id := range rows {
		live[id] = true
	}
	for _, f := range files {
		switch filepath.Ext(f.Name()) {
		case ".zip":
			id, err := uuid.Parse(strings.TrimSuffix(f.Name(), ".zip"))
			if err == nil && !live[id] {
				s.remove(ctx, id)
			}
		case ".part": // una subida que se cortó
			info, err := f.Info()
			if err == nil && s.now().Sub(info.ModTime()) > time.Hour {
				if err := os.Remove(filepath.Join(s.Dir, dirName, f.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return fmt.Errorf("borrar %s: %w", f.Name(), err)
				}
			}
		}
	}
	return nil
}

// ---- quién es quién ----

// Link es un nombre del origen propuesto o confirmado para una cuenta de aquí.
type Link struct {
	Name      string
	UserID    uuid.UUID
	Handle    string
	Confirmed bool
}

// Links son las propuestas y confirmaciones de un proyecto.
func (s *Service) Links(ctx context.Context, p store.Project) ([]Link, error) {
	rows, err := s.Q.ListImportPeople(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Link, len(rows))
	for i, r := range rows {
		out[i] = Link{Name: r.Name, UserID: r.UserID, Handle: r.Handle, Confirmed: r.ConfirmedAt.Valid}
	}
	return out, nil
}

// Names son los nombres del origen que hay en los issues del proyecto.
func (s *Service) Names(ctx context.Context, p store.Project) ([]store.ListImportedNamesRow, error) {
	return s.Q.ListImportedNames(ctx, p.ID)
}

// Propose anota que name podría ser la cuenta handle. No enlaza nada: falta que esa cuenta lo confirme.
func (s *Service) Propose(ctx context.Context, p store.Project, u store.User, name, handle string) error {
	if !s.Allowed(ctx, p, u) {
		return ErrNotAllowed
	}
	names, err := s.Names(ctx, p)
	if err != nil {
		return err
	}
	found := false
	for _, n := range names {
		found = found || n.Name == name
	}
	if !found {
		return ErrNoName
	}
	other, err := s.Q.GetUserByHandle(ctx, strings.ToLower(strings.TrimPrefix(strings.TrimSpace(handle), "@")))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoPerson
	}
	if err != nil {
		return err
	}
	// La misma respuesta si no existe que si no ve el proyecto: proponer no sirve para averiguar quién hay.
	if other.Kind == "agent" || other.DeletedAt.Valid || !s.Authz.Can(ctx, authz.ActorOf(other), authz.ProjectRead, authz.ProjectRes(p)) {
		return ErrNoPerson
	}
	return s.Q.ProposeImportPerson(ctx, store.ProposeImportPersonParams{ProjectID: p.ID, Name: name, UserID: other.ID, ProposedBy: &u.ID})
}

// Accept confirma que name es u. Solo vale para la cuenta propuesta, que es la de la sesión.
func (s *Service) Accept(ctx context.Context, p store.Project, u store.User, name, ip string) error {
	if u.Kind == "agent" || !s.Authz.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(p)) {
		return ErrNotFound
	}
	n, err := s.Q.ConfirmImportPerson(ctx, store.ConfirmImportPersonParams{ProjectID: p.ID, Name: name, UserID: u.ID})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return ErrTaken
	}
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	s.log(ctx, p, u, audit.IssueLoadLinked, audit.OK, ip, map[string]any{"name": name})
	return nil
}

// Unlink quita la propuesta o la confirmación de name con userID: la propia cuenta o quien mantiene el proyecto.
func (s *Service) Unlink(ctx context.Context, p store.Project, u store.User, name string, userID uuid.UUID, ip string) error {
	if userID != u.ID && !s.Allowed(ctx, p, u) {
		return ErrNotAllowed
	}
	n, err := s.Q.DeleteImportPerson(ctx, store.DeleteImportPersonParams{ProjectID: p.ID, Name: name, UserID: userID})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	s.log(ctx, p, u, audit.IssueLoadUnlinked, audit.OK, ip, map[string]any{"name": name, "user": userID.String()})
	return nil
}
