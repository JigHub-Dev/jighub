// Package projectexport prepara en segundo plano un zip con todo lo de un proyecto (código y su historia, issues, propuestas,
// versiones, wiki y discusiones) y lo entrega a quien lo pidió (docs/diseno/exportar-proyecto.md).
//
// Reglas: solo el dueño del proyecto, una persona; en el archivo no entran secretos, correos, miembros, avisos de seguridad,
// texto oculto por moderación ni borradores ajenos; el permiso se mira al pedirlo, al prepararlo, antes de darlo por listo y en
// cada descarga; lo que no cabe se nombra en el índice; el archivo caduca a las 24 horas, o antes si se borra, oculta o elimina
// algo del proyecto (disparadores de la migración 20261231656000). No ejecuta nada del proyecto.
package projectexport

import (
	"context"
	"errors"
	"fmt"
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

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/espacio"
	"jighub/internal/idioma"
	"jighub/internal/issueexport"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/wiki"
)

// TTL es cuánto se conserva un archivo listo.
const TTL = 24 * time.Hour

// Cuelga de la carpeta de exportaciones de los issues, que el respaldo no lleva (deploy/backup/backup.sh) y cuyo barrido no
// entra en subcarpetas.
var dirParts = []string{"exportaciones", "proyecto"} // idioma: no (nombres de carpeta)

// Los rechazos que se le enseñan a quien pide o descarga.
var (
	ErrNotAllowed = idioma.NuevoError(textos.EntregaEExportSoloDueno)
	ErrBusy       = idioma.NuevoError(textos.EntregaEExportEnMarcha)
	ErrNotFound   = idioma.NuevoError(textos.EntregaEExportNoHay)
	ErrNotReady   = idioma.NuevoError(textos.EntregaEExportNoDisponible)
	ErrLostAccess = idioma.NuevoError(textos.EntregaEExportPerdioAcceso)
	errTooBig     = errors.New("El archivo del proyecto pasa del tamaño máximo y no se puede preparar.") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
)

// Limits son los topes del archivo. Lo que no cabe se queda fuera y el índice lo dice.
type Limits struct {
	ArchiveBytes     int64 // el zip entero
	Proposals        int
	DiffBytes        int64 // todos los diffs juntos
	Releases         int
	AttachmentBytes  int64 // cada adjunto
	AttachmentsBytes int64 // todos juntos
	WikiImagesBytes  int64
	// DiscussionFilesBytes es lo que suman las imágenes y archivos que enlazan las discusiones.
	DiscussionFilesBytes int64
	LeftFilesBytes       int64 // lo dejado en pedidos, todo junto
	WikiVersions         int   // versiones de la historia de la wiki, entre todas las páginas
	WikiHistoryBytes     int64 // el texto de todas ellas
	HistoryBytes         int64 // el bundle con la historia del código: entero o nada
	Discussions          int
}

// DefaultLimits son los de producción.
var DefaultLimits = Limits{
	ArchiveBytes: 2 << 30, Proposals: 5000, DiffBytes: 64 << 20, Releases: 1000,
	AttachmentBytes: 100 << 20, AttachmentsBytes: 512 << 20, WikiImagesBytes: 100 << 20, DiscussionFilesBytes: 100 << 20,
	LeftFilesBytes: 256 << 20,
	WikiVersions:   5000, WikiHistoryBytes: 64 << 20,
	HistoryBytes: 1 << 30, Discussions: 5000,
}

// Service pide, prepara, entrega y barre las exportaciones de proyecto.
type Service struct {
	Pool     *pgxpool.Pool
	Q        store.Querier
	Authz    *authz.Authorizer
	Audit    *audit.Recorder
	Space    *espacio.Service // nil: sin cuota de espacio
	Wiki     *wiki.Service
	Releases *releases.Service
	Issues   *issueexport.Service
	// Code escribe los archivos de la punta; la pone la web, que tiene el recorrido de la descarga.
	Code CodeSource
	// History trae la historia del código; la pone la web, como Code.
	History HistorySource
	// Markers trae los marcadores, que guarda jig; la pone la web.
	Markers MarkerSource
	Dir     string // JIGHUB_DATA_DIR
	// Remote es la dirección de jigd para `jig login` desde otra máquina; vacía si no está expuesto.
	Remote string
	// Enqueue encola la preparación.
	Enqueue func(ctx context.Context, id uuid.UUID) error
	// Max son los topes del archivo; el cero son los de DefaultLimits.
	Max Limits
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) max() Limits {
	if s.Max == (Limits{}) {
		return DefaultLimits
	}
	return s.Max
}

func (s *Service) dir() string { return filepath.Join(append([]string{s.Dir}, dirParts...)...) } // idioma: no (nombres de carpeta)

func (s *Service) path(id uuid.UUID) string { return filepath.Join(s.dir(), id.String()+".zip") }

// Allowed es la regla de quién exporta: el dueño del proyecto, o su agente con authz.ProjectExport marcado en un token y esa
// persona pudiendo hoy.
func (s *Service) Allowed(ctx context.Context, p store.Project, u store.User) bool {
	if u.Kind == "agent" {
		return s.Authz.RecheckBacked(ctx, &u.ID, authz.ProjectExport, authz.ProjectRes(p)) == nil
	}
	return s.Authz.Can(ctx, authz.ActorOf(u), authz.ProjectExport, authz.ProjectRes(p))
}

func (s *Service) log(ctx context.Context, p store.Project, a authz.Actor, action, result, ip string, detail map[string]any) {
	s.Audit.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "project", ResourceID: p.ID.String(), Result: result, IP: ip, Detail: detail}.By(a))
}

// FileName es el nombre con el que se descarga.
func FileName(org, project string, x store.ProjectExport) string {
	return "proyecto-" + org + "-" + project + "-" + x.CreatedAt.Time.UTC().Format("20060102-1504") + ".zip"
}

// ShownState es el estado que se enseña: uno listo que ya venció sale como caducado aunque el barrido no haya pasado.
func ShownState(x store.ProjectExport, now time.Time) string {
	if x.State == "ready" && !x.ExpiresAt.Time.After(now) {
		return "expired"
	}
	return x.State
}

// Request anota el pedido y lo encola. history pide además la historia del código, con las firmas de sus confirmaciones.
func (s *Service) Request(ctx context.Context, p store.Project, u store.User, history bool, ip string) (store.ProjectExport, error) {
	var none store.ProjectExport
	// La historia del código (firmas y todo lo que alguna vez entró, claves incluidas) no se la lleva un agente.
	if !s.Allowed(ctx, p, u) || history && u.Kind == "agent" {
		s.log(ctx, p, authz.ActorIn(ctx, u), audit.ProjectExportRequested, audit.Denied, ip, nil)
		return none, ErrNotAllowed
	}
	if authz.DiskFull() {
		return none, authz.ErrDiskFull
	}
	if err := s.Space.CheckDownload(ctx, p.OrgID, 1); err != nil {
		return none, err
	}
	row, err := s.Q.InsertProjectExport(ctx, store.InsertProjectExportParams{ProjectID: p.ID, RequestedBy: u.ID,
		ExpiresAt: pgtype.Timestamptz{Time: s.now().Add(TTL), Valid: true}, WithHistory: history})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return none, ErrBusy
	}
	if err != nil {
		return none, err
	}
	if err := s.Enqueue(ctx, row.ID); err != nil {
		s.Fail(ctx, row.ID, "No se pudo encolar. Pide otra.") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		return none, err
	}
	s.log(ctx, p, authz.ActorIn(ctx, u), audit.ProjectExportRequested, audit.OK, ip, map[string]any{"export": row.ID.String(), "history": history})
	return row, nil
}

// Fail deja la exportación como fallida con why, que se le enseña a quien la pidió.
func (s *Service) Fail(ctx context.Context, id uuid.UUID, why string) {
	if _, err := s.Q.FailProjectExport(ctx, store.FailProjectExportParams{ID: id, Error: why}); err != nil {
		slog.Error("exportar proyecto: no se pudo anotar el fallo", "exportación", id, "error", err) // idioma: no (registro)
	}
}

// Run prepara el archivo del pedido id. Devuelve error solo si merece la pena reintentar; lo demás queda anotado en la fila.
func (s *Service) Run(ctx context.Context, id uuid.UUID) error {
	row, err := s.Q.StartProjectExport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	p, err := s.Q.GetProjectByID(ctx, row.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		s.Fail(ctx, id, "El proyecto ya no existe.") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		return nil
	}
	if err != nil {
		return err
	}
	u, err := s.Q.GetUser(ctx, row.RequestedBy)
	if err != nil {
		return err
	}
	// deny anota el fallo definitivo y lo audita.
	deny := func(why string) error {
		s.Fail(ctx, id, why) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		s.log(ctx, p, authz.ActorOf(u), audit.ProjectExportFailed, audit.Denied, "", map[string]any{"export": id.String(), "reason": why})
		return nil
	}
	recheck := func() (bool, error) {
		if u.Kind == "agent" && row.WithHistory {
			return false, deny(ErrNotAllowed.Error())
		}
		err := s.Authz.RecheckBacked(ctx, &u.ID, authz.ProjectExport, authz.ProjectRes(p))
		if errors.Is(err, authz.ErrRevoked) {
			return false, deny(err.Error())
		}
		return err == nil, err
	}
	if ok, err := recheck(); !ok {
		return err
	}
	if authz.DiskFull() {
		return deny(authz.ErrDiskFull.Error()) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}

	if err := os.MkdirAll(s.dir(), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir(), id.String()+"-*.part")
	if err != nil {
		return err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name()) // ya renombrado: no queda nada que borrar
	}()
	res, err := s.build(ctx, tmp, id, p, u, row.WithHistory)
	if errors.Is(err, errTooBig) {
		return deny(errTooBig.Error()) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	if err != nil {
		return err
	}
	size, err := tmp.Seek(0, 2)
	if err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Preparar un proyecto grande tarda: el permiso se vuelve a mirar antes de dar el archivo por listo.
	if ok, err := recheck(); !ok {
		return err
	}
	if s.Space.Enforced() {
		if err := s.Space.HoldDownload(ctx, p.OrgID, id, size, TTL); err != nil {
			return deny("No cabe en el espacio de la organización: " + err.Error()) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
	}
	if err := os.Rename(tmp.Name(), s.path(id)); err != nil {
		return err
	}
	// Las columnas no admiten NULL, y una lista nil lo es.
	notes, refs := append([]string{}, res.notes...), append([]uuid.UUID{}, res.refs...)
	n, err := s.Q.FinishProjectExport(ctx, store.FinishProjectExportParams{ID: id, Bytes: size, Notes: notes, Refs: refs,
		ExpiresAt: pgtype.Timestamptz{Time: s.now().Add(TTL), Valid: true}})
	if err != nil {
		s.remove(ctx, id)
		return err
	}
	if n == 0 { // caducó mientras se preparaba: se borró o eliminó algo
		s.remove(ctx, id)
		return nil
	}
	older, err := s.Q.ExpireOlderProjectExports(ctx, store.ExpireOlderProjectExportsParams{ProjectID: p.ID, RequestedBy: u.ID, ID: id})
	if err != nil {
		slog.Warn("exportar proyecto: no se caducaron las anteriores", "proyecto", p.Slug, "error", err) // idioma: no (registro)
	}
	for _, o := range older {
		s.remove(ctx, o)
	}
	s.log(ctx, p, authz.ActorOf(u), audit.ProjectExportReady, audit.OK, "", map[string]any{"export": id.String(), "bytes": size})
	return nil
}

// remove borra el archivo de una exportación y suelta su sitio.
func (s *Service) remove(ctx context.Context, id uuid.UUID) {
	if err := os.Remove(s.path(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Error("exportar proyecto: no se pudo borrar el archivo", "exportación", id, "error", err) // idioma: no (registro)
		return
	}
	if s.Space.Enforced() {
		if err := s.Space.Unhold(ctx, id); err != nil {
			slog.Warn("exportar proyecto: no se soltó el espacio apartado", "exportación", id, "error", err) // idioma: no (registro)
		}
	}
}

// Open entrega el archivo de una exportación de u. Quien lo llama cierra el archivo.
func (s *Service) Open(ctx context.Context, p store.Project, u store.User, id uuid.UUID, ip string) (*os.File, store.ProjectExport, error) {
	row, err := s.Q.GetProjectExport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (row.ProjectID != p.ID || row.RequestedBy != u.ID)) {
		return nil, store.ProjectExport{}, ErrNotFound
	}
	if err != nil {
		return nil, row, err
	}
	denied := func(why error) (*os.File, store.ProjectExport, error) {
		s.log(ctx, p, authz.ActorIn(ctx, u), audit.ProjectExportDownloaded, audit.Denied, ip, map[string]any{"export": id.String()})
		return nil, row, why
	}
	if !s.Allowed(ctx, p, u) {
		return denied(ErrNotAllowed)
	}
	if row.State != "ready" || !row.ExpiresAt.Time.After(s.now()) {
		return nil, row, ErrNotReady
	}
	for _, ref := range row.Refs {
		other, err := s.Q.ProjectByID(ctx, ref)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, row, err
		}
		if err != nil || !s.Authz.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(other)) {
			return denied(ErrLostAccess)
		}
	}
	f, err := os.Open(s.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, row, ErrNotReady
	}
	if err != nil {
		return nil, row, err
	}
	s.log(ctx, p, authz.ActorIn(ctx, u), audit.ProjectExportDownloaded, audit.OK, ip, map[string]any{"export": id.String()})
	return f, row, nil
}

// Sweep caduca lo vencido y borra los archivos que ya no tienen fila que los sostenga (también los de proyectos borrados, cuyas
// filas cayeron con ellos).
func (s *Service) Sweep(ctx context.Context) error {
	if _, err := s.Q.ExpireOverdueProjectExports(ctx); err != nil {
		return err
	}
	if _, err := s.Q.FailStuckProjectExports(ctx, "No se terminó de preparar. Pide otra."); err != nil { // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		return err
	}
	if _, err := s.Q.ForgetOldProjectExports(ctx); err != nil {
		return err
	}
	// Primero la carpeta y después las filas: un archivo que aparezca entre las dos lecturas no se toca.
	files, err := os.ReadDir(s.dir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := s.Q.ListLiveProjectExports(ctx)
	if err != nil {
		return err
	}
	live := make(map[string]string, len(rows))
	for _, r := range rows {
		live[r.ID.String()] = r.State
	}
	for _, f := range files {
		name := f.Name()
		base := strings.TrimSuffix(name, filepath.Ext(name))
		if len(base) < 36 {
			continue
		}
		id, err := uuid.Parse(base[:36])
		if err != nil {
			continue
		}
		state, ok := live[id.String()]
		switch filepath.Ext(name) {
		case ".zip":
			if !ok {
				s.remove(ctx, id)
			}
		case ".part":
			if state != "running" {
				if err := os.Remove(filepath.Join(s.dir(), name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return fmt.Errorf("borrar %s: %w", name, err) // idioma: no (error interno)
				}
			}
		}
	}
	return nil
}
