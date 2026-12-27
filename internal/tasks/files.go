package tasks

// Los archivos que una ejecución deja al terminar. Son contenido ajeno: se guardan con un nombre propio (nunca con la ruta que
// dio la máquina), solo se descargan y cuentan en el espacio de la organización.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/nombres"
	"jighub/internal/store"
)

// Topes de los archivos de una ejecución.
const (
	MaxFiles           = 20
	MaxFileBytes int64 = 25 << 20
	MaxRunBytes  int64 = 100 << 20
	maxFilePath        = 500
)

var (
	// ErrFile es un archivo que no se guarda; el texto dice por qué y llega a la máquina.
	ErrFile = errors.New("archivo rechazado") // idioma: no (lo recibe la máquina que corre la tarea)
	// ErrBusy: se están recibiendo demasiados a la vez.
	ErrBusy = errors.New("se están recibiendo demasiados archivos a la vez") // idioma: no (lo recibe la máquina que corre la tarea)
)

type fileError string

func (e fileError) Error() string { return string(e) }
func (fileError) Is(target error) bool {
	return target == ErrFile
}

// cleanPath admite una ruta relativa, sin «..», sin barras invertidas y sin caracteres invisibles.
func cleanPath(p string) (string, error) {
	if p == "" || len(p) > maxFilePath || !utf8.ValidString(p) || strings.ContainsRune(p, '\\') || path.IsAbs(p) ||
		path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../") || nombres.Hidden(p) {
		return "", fileError("la ruta del archivo no vale") // idioma: no (lo recibe la máquina que corre la tarea)
	}
	return p, nil
}

func (s *Runs) runDir(project, run uuid.UUID) string {
	return filepath.Join(s.DataDir, "runs", project.String(), run.String())
}

// RemoveRunFiles borra del disco lo que dejó una ejecución que se vuelve a borrar al restaurar (web.ReapplyPurged).
func RemoveRunFiles(dataDir string, project, run uuid.UUID) error {
	if dataDir == "" {
		return nil
	}
	return os.RemoveAll((&Runs{RunsConfig: RunsConfig{DataDir: dataDir}}).runDir(project, run))
}

// Cada archivo se mira entero en memoria: unos pocos a la vez por organización, para que una no deje sin sitio a las demás, y
// un tope para toda la instalación.
const (
	maxOrgUploads = 4
	maxUploads    = 16
)

func (s *Runs) takeUpload(org uuid.UUID) (done func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.uploads[org] >= maxOrgUploads || s.uploading >= maxUploads {
		return nil, false
	}
	s.uploads[org]++
	s.uploading++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.uploads[org]--; s.uploads[org] == 0 {
			delete(s.uploads, org)
		}
		s.uploading--
	}, true
}

// PutFile guarda un archivo de la ejecución. size es lo que la petición dice que trae, o -1: el tope se aplica al leer.
func (s *Runs) PutFile(ctx context.Context, box Box, name string, body io.Reader, size int64) error {
	run, p := box.Run, box.Project
	if s.DataDir == "" {
		return fileError("esta instalación no guarda archivos") // idioma: no (lo recibe la máquina que corre la tarea)
	}
	if authz.DiskFull() {
		return fileError(authz.DiskFullMessage)
	}
	name, err := cleanPath(name)
	if err != nil {
		return err
	}
	if size > MaxFileBytes {
		return fileError("pasa de 25 MiB") // idioma: no (lo recibe la máquina que corre la tarea)
	}
	used, err := s.q.SumOtherTaskFiles(ctx, store.SumOtherTaskFilesParams{RunID: run.ID, Path: name})
	if err != nil {
		return err
	}
	room := min(MaxFileBytes, MaxRunBytes-used.Bytes)
	if used.Files >= MaxFiles || room <= 0 {
		return fileError("la ejecución ya tiene el máximo de archivos (20) o de espacio (100 MiB)") // idioma: no (lo recibe la máquina que corre la tarea)
	}
	done, ok := s.takeUpload(p.OrgID)
	if !ok {
		return ErrBusy
	}
	defer done()
	// El sitio se aparta antes de leer: lo que dice traer o, si no lo dice, lo más que puede.
	if s.Space != nil {
		need := room
		if size >= 0 {
			need = max(size, 1)
		}
		release, err := s.Space.Reserve(ctx, p.OrgID, need)
		if err != nil {
			return fileError("la organización no tiene espacio libre") // idioma: no (lo recibe la máquina que corre la tarea)
		}
		defer release()
	}
	dir := s.runDir(p.ID, run.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "*.part")
	if err != nil {
		return err
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, sum), io.LimitReader(body, room+1))
	if err != nil {
		return err
	}
	if n > room {
		return fileError("pasa del tope (25 MiB por archivo, 100 MiB por ejecución)") // idioma: no (lo recibe la máquina que corre la tarea)
	}
	masker, err := s.Secrets.Masker(ctx, run)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(tmp.Name())
	if err != nil {
		return err
	}
	if masker.Contains(data) {
		return fileError("contiene un secreto y no se guarda") // idioma: no (lo recibe la máquina que corre la tarea)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockTaskRuns(ctx, p.ID); err != nil {
			return err
		}
		used, err := q.SumOtherTaskFiles(ctx, store.SumOtherTaskFilesParams{RunID: run.ID, Path: name})
		if err != nil {
			return err
		}
		if used.Files >= MaxFiles || used.Bytes+n > MaxRunBytes {
			return fileError("la ejecución ya tiene el máximo de archivos (20) o de espacio (100 MiB)") // idioma: no (lo recibe la máquina que corre la tarea)
		}
		row, err := q.PutTaskFile(ctx, store.PutTaskFileParams{RunID: run.ID, Path: name, Size: n, Sha256: hex.EncodeToString(sum.Sum(nil))})
		if err != nil {
			return err
		}
		return os.Rename(tmp.Name(), filepath.Join(dir, row.ID.String()))
	})
}

// Files son los archivos de una ejecución.
func (s *Runs) Files(ctx context.Context, run store.TaskRun) ([]store.TaskRunFile, error) {
	return s.q.ListTaskFiles(ctx, run.ID)
}

// OpenFile abre un archivo de la ejecución para descargarlo.
func (s *Runs) OpenFile(ctx context.Context, p store.Project, run store.TaskRun, id uuid.UUID) (*os.File, store.TaskRunFile, error) {
	row, err := s.q.GetTaskFile(ctx, store.GetTaskFileParams{ID: id, RunID: run.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, row, noRun()
	}
	if err != nil {
		return nil, row, err
	}
	f, err := os.Open(filepath.Join(s.runDir(p.ID, run.ID), row.ID.String()))
	if errors.Is(err, fs.ErrNotExist) {
		slog.WarnContext(ctx, "tareas: falta en disco un archivo de una ejecución", "ejecución", run.ID, "archivo", row.ID) // idioma: no (registro)
		return nil, row, noRun()
	}
	return f, row, err
}
