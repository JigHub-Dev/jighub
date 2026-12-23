// Package issueexport prepara en segundo plano el archivo con los issues de un proyecto (formato en internal/issuefile) y lo
// entrega a quien lo pidió (docs/ISSUES.md, «Exportar los issues a otra instalación»).
//
// Reglas: solo una persona que mantiene el proyecto; en el archivo va lo que esa persona ve; el permiso se mira al pedirlo, al
// prepararlo, antes de darlo por listo y en cada descarga; el archivo caduca a las 24 horas, o antes si se borra, oculta o
// elimina texto de algún issue (disparadores de la migración 20261231471000).
package issueexport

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
	"jighub/internal/conv"
	"jighub/internal/espacio"
	"jighub/internal/issuefile"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// TTL es cuánto se conserva un archivo listo.
const TTL = 24 * time.Hour

// dirName cuelga de JIGHUB_DATA_DIR; el respaldo no la lleva (deploy/backup/backup.sh).
const dirName = "exportaciones"

// Los rechazos que se le enseñan a quien pide o descarga.
var (
	ErrNotAllowed = errors.New("Exportar los issues pide una persona que mantenga el proyecto.")
	ErrBusy       = errors.New("Ya hay una exportación de este proyecto en preparación. Espera a que termine.")
	ErrNotFound   = errors.New("No hay ninguna exportación tuya con ese identificador.")
	ErrNotReady   = errors.New("Ese archivo no está disponible: no terminó, falló o caducó. Pide otra exportación.")
	ErrLostAccess = errors.New("El archivo nombra un proyecto que ya no puedes leer. Pide otra exportación.")
)

// Service pide, prepara, entrega y barre las exportaciones. Q, Authz, Conv e Issues tienen que consultar por db.Joined: la
// lectura va entera en una transacción.
type Service struct {
	Pool    *pgxpool.Pool
	Q       store.Querier
	Authz   *authz.Authorizer
	Conv    *conv.Service
	Issues  *issues.Service
	Space   *espacio.Service // nil: sin cuota de espacio
	Audit   *audit.Recorder
	Dir     string // JIGHUB_DATA_DIR
	BaseURL string
	// Enqueue encola la preparación.
	Enqueue func(ctx context.Context, id uuid.UUID) error
	// Images es JIGHUB_ISSUE_IMAGES: apagado, el archivo no lleva imágenes.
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

// Allowed es la regla de quién exporta: una persona que mantiene el proyecto, o su agente. La API la pregunta además del permiso
// del token.
func (s *Service) Allowed(ctx context.Context, p store.Project, u store.User) bool {
	if u.Kind == "agent" { // con authz.IssuesExport marcado en un token y quien responde por él pudiendo hoy
		return s.Authz.RecheckBacked(ctx, &u.ID, authz.IssuesExport, authz.ProjectRes(p)) == nil
	}
	return s.Authz.Can(ctx, authz.ActorOf(u), authz.ProjectSettings, authz.ProjectRes(p))
}

func (s *Service) log(ctx context.Context, p store.Project, a authz.Actor, action, result, ip string, detail map[string]any) {
	s.Audit.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "project", ResourceID: p.ID.String(), Result: result, IP: ip, Detail: detail}.By(a))
}

// FileName es el nombre con el que se descarga, igual en la web y en la API.
func FileName(org, project string, x store.IssueExport) string {
	return "issues-" + org + "-" + project + "-" + x.CreatedAt.Time.UTC().Format("20060102-1504") + ".zip"
}

// ShownState es el estado que se enseña: uno listo que ya venció sale como caducado aunque el barrido no haya pasado.
func ShownState(x store.IssueExport, now time.Time) string {
	if x.State == "ready" && !x.ExpiresAt.Time.After(now) {
		return "expired"
	}
	return x.State
}

// Request anota el pedido y lo encola. Con noImages el archivo no lleva ninguna imagen: es el de una instalación sin ellas,
// que lee también una anterior a que viajaran.
func (s *Service) Request(ctx context.Context, p store.Project, u store.User, noImages bool, ip string) (store.IssueExport, error) {
	var none store.IssueExport
	if !s.Allowed(ctx, p, u) {
		return none, ErrNotAllowed
	}
	if authz.DiskFull() {
		return none, authz.ErrDiskFull
	}
	if err := s.Space.CheckRoom(ctx, p.OrgID, 1); err != nil {
		return none, err
	}
	row, err := s.Q.InsertIssueExport(ctx, store.InsertIssueExportParams{ProjectID: p.ID, RequestedBy: u.ID,
		ExpiresAt: pgtype.Timestamptz{Time: s.now().Add(TTL), Valid: true}, WithoutImages: noImages})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return none, ErrBusy
	}
	if err != nil {
		return none, err
	}
	if err := s.Enqueue(ctx, row.ID); err != nil {
		s.Fail(ctx, row.ID, "No se pudo encolar. Pide otra.")
		return none, err
	}
	s.log(ctx, p, authz.ActorIn(ctx, u), audit.IssueExportRequested, audit.OK, ip, map[string]any{"export": row.ID.String()})
	return row, nil
}

// Fail deja la exportación como fallida con why, que se le enseña a quien la pidió.
func (s *Service) Fail(ctx context.Context, id uuid.UUID, why string) {
	if _, err := s.Q.FailIssueExport(ctx, store.FailIssueExportParams{ID: id, Error: why}); err != nil {
		slog.Error("exportar issues: no se pudo anotar el fallo", "exportación", id, "error", err)
	}
}

// Run prepara el archivo del pedido id. Devuelve error solo si merece la pena reintentar; lo demás queda anotado en la fila.
func (s *Service) Run(ctx context.Context, id uuid.UUID) error {
	row, err := s.Q.StartIssueExport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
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
	// deny anota el fallo definitivo y lo audita.
	deny := func(why string) error {
		s.Fail(ctx, id, why)
		s.log(ctx, p, authz.ActorOf(u), audit.IssueExportFailed, audit.Denied, "", map[string]any{"export": id.String(), "reason": why})
		return nil
	}
	recheck := func() (bool, error) {
		act := authz.ProjectSettings
		if u.Kind == "agent" {
			act = authz.IssuesExport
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

	if err := os.MkdirAll(filepath.Join(s.Dir, dirName), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Join(s.Dir, dirName), id.String()+"-*.part")
	if err != nil {
		return err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name()) // ya renombrado: no queda nada que borrar
	}()
	res, err := s.build(ctx, tmp, p, u, row.WithoutImages)
	if errors.Is(err, issuefile.ErrTooBig) {
		return deny(err.Error())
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
		if err := s.Space.HoldFor(ctx, p.OrgID, id, size, TTL); err != nil {
			return deny("No cabe en el espacio de la organización: " + err.Error())
		}
	}
	if err := os.Rename(tmp.Name(), s.path(id)); err != nil {
		return err
	}
	n, err := s.Q.FinishIssueExport(ctx, store.FinishIssueExportParams{ID: id, Bytes: size, Issues: int32(res.counts.Issues),
		Comments: int32(res.counts.Comments), Refs: res.refs, Images: int32(res.counts.Images), ImagesLeft: int32(res.left), ExpiresAt: pgtype.Timestamptz{Time: s.now().Add(TTL), Valid: true}})
	if err != nil {
		s.remove(ctx, id)
		return err
	}
	if n == 0 { // caducó mientras se preparaba: se borró o eliminó texto
		s.remove(ctx, id)
		return nil
	}
	older, err := s.Q.ExpireOlderIssueExports(ctx, store.ExpireOlderIssueExportsParams{ProjectID: p.ID, RequestedBy: u.ID, ID: id})
	if err != nil {
		slog.Warn("exportar issues: no se caducaron las anteriores", "proyecto", p.Slug, "error", err)
	}
	for _, o := range older {
		s.remove(ctx, o)
	}
	s.log(ctx, p, authz.ActorOf(u), audit.IssueExportReady, audit.OK, "", map[string]any{"export": id.String(), "issues": res.counts.Issues, "comments": res.counts.Comments, "bytes": size})
	return nil
}

// remove borra el archivo de una exportación y suelta su sitio.
func (s *Service) remove(ctx context.Context, id uuid.UUID) {
	if err := os.Remove(s.path(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Error("exportar issues: no se pudo borrar el archivo", "exportación", id, "error", err)
		return
	}
	if s.Space.Enforced() {
		if err := s.Space.Unhold(ctx, id); err != nil {
			slog.Warn("exportar issues: no se soltó el espacio apartado", "exportación", id, "error", err)
		}
	}
}

// Open entrega el archivo de una exportación de u. Quien lo llama cierra el archivo.
func (s *Service) Open(ctx context.Context, p store.Project, u store.User, id uuid.UUID, ip string) (*os.File, store.IssueExport, error) {
	row, err := s.Q.GetIssueExport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (row.ProjectID != p.ID || row.RequestedBy != u.ID)) {
		return nil, store.IssueExport{}, ErrNotFound
	}
	if err != nil {
		return nil, row, err
	}
	denied := func(why error) (*os.File, store.IssueExport, error) {
		s.log(ctx, p, authz.ActorIn(ctx, u), audit.IssueExportDownloaded, audit.Denied, ip, map[string]any{"export": id.String()})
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
	s.log(ctx, p, authz.ActorIn(ctx, u), audit.IssueExportDownloaded, audit.OK, ip, map[string]any{"export": id.String()})
	return f, row, nil
}

// Sweep caduca lo vencido y borra los archivos que ya no tienen fila que los sostenga.
func (s *Service) Sweep(ctx context.Context) error {
	if _, err := s.Q.ExpireOverdueIssueExports(ctx); err != nil {
		return err
	}
	if _, err := s.Q.FailStuckIssueExports(ctx, "No se terminó de preparar. Pide otra."); err != nil {
		return err
	}
	if _, err := s.Q.ForgetOldIssueExports(ctx); err != nil {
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
	rows, err := s.Q.ListLiveIssueExports(ctx)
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
				if err := os.Remove(filepath.Join(s.Dir, dirName, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return fmt.Errorf("borrar %s: %w", name, err)
				}
			}
		}
	}
	return nil
}
