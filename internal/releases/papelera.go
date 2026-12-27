package releases

// Lo que un agente quita de las versiones (un adjunto, el que sustituye al subir otro o un borrador entero) va a la papelera
// del proyecto (internal/papelera), porque borrar un archivo no tiene vuelta. Las filas salen de sus tablas y los archivos se
// quedan en el disco; siguen contando en el espacio mientras estén allí. Lo que borra una persona es definitivo, como antes.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/papelera"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// trash manda what a la papelera y lo borra con del, en la misma transacción.
func (s *Service) trash(ctx context.Context, who trunks.Actor, what papelera.What, del func(context.Context, *store.Queries) error) error {
	if s.Pool == nil || who.ID == nil {
		return errors.New("versiones: sin base de datos para la papelera; no se borra nada") // idioma: no, error interno
	}
	by := authz.Actor{ID: *who.ID, Kind: who.Kind, Handle: who.Name}
	return papelera.Delete(ctx, s.Pool, by, what, func(ctx context.Context, tx pgx.Tx) error { return del(ctx, store.New(tx)) })
}

// attachmentKeys son los archivos que guarda una entrada de la papelera.
func (s *Service) attachmentKeys(ctx context.Context, p store.Project, entry uuid.UUID) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT x->>'storage_key' FROM trash_entries t, jsonb_array_elements(t.data->'rows'->'release_attachments') x
		WHERE t.id = $1 AND t.project_id = $2`, entry, p.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// RestoreRemoved devuelve un adjunto o un borrador de la papelera. Con un nombre protegido pide lo mismo que cambiarlo. Un
// borrador que estaba programado vuelve sin programar: no se publica solo.
func (s *Service) RestoreRemoved(ctx context.Context, p store.Project, who trunks.Actor, entry uuid.UUID) error {
	if s.Pool == nil {
		return papelera.ErrNotFound
	}
	scope := papelera.Scope{Org: p.OrgID, Project: p.ID}
	e, err := papelera.Get(ctx, s.Pool, scope, entry)
	if err != nil {
		return err
	}
	tag, _, _ := strings.Cut(e.Name, ":") // «etiqueta» o «etiqueta: archivo»; una etiqueta no lleva dos puntos
	defer s.lockTag(p.ID, tag)()
	switch e.Kind {
	case papelera.ReleaseDraft:
		if err := s.guardName(ctx, p, who, tag); err != nil {
			return err
		}
	case papelera.ReleaseAttachment:
		rel, err := s.Get(ctx, p.ID, tag)
		if errors.Is(err, ErrNotFound) {
			return papelera.ErrGone
		}
		if err != nil {
			return err
		}
		if err := s.guardPublished(ctx, p, who, rel); err != nil {
			return err
		}
	default:
		return papelera.ErrNotFound
	}
	if _, err := papelera.Restore(ctx, s.Pool, scope, entry); err != nil {
		return err
	}
	if e.Kind == papelera.ReleaseDraft {
		_, err = s.Pool.Exec(ctx, `UPDATE releases SET publish_at = NULL, publish_by = NULL, publish_token = NULL, publish_session = NULL, publish_error = ''
			WHERE project_id = $1 AND lower(tag) = lower($2) AND state = 'draft'`, p.ID, tag)
	}
	return err
}

// PurgeRemoved elimina para siempre una entrada y sus archivos; a un agente, papelera.ErrPeople.
func (s *Service) PurgeRemoved(ctx context.Context, p store.Project, by authz.Actor, entry uuid.UUID) error {
	if !by.IsHuman() {
		return papelera.ErrPeople
	}
	if s.Pool == nil {
		return papelera.ErrNotFound
	}
	keys, err := s.attachmentKeys(ctx, p, entry)
	if err != nil {
		return err
	}
	if _, err := papelera.Purge(ctx, s.Pool, papelera.Scope{Org: p.OrgID, Project: p.ID}, entry, by); err != nil {
		return err
	}
	for _, k := range keys {
		var used bool
		if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM release_attachments WHERE storage_key = $1)`, k).Scan(&used); err != nil || used {
			continue
		}
		file := filepath.Join(s.dir, k)
		_ = os.Remove(file)
		_ = os.Remove(file + ".sha256")
	}
	return nil
}
