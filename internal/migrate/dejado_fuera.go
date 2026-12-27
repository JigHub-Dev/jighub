package migrate

// Lo que la subida del código dejó fuera. El código no pasa por el servidor: lo sube `jig git upload` desde la máquina de
// quien migra, y `jh` manda después la lista (ruta y motivo) para que se vea en la pantalla de la migración. Es texto de un
// cliente: se recorta y se limpia, y solo lo manda y lo ve quien puede pedir una migración de ese proyecto.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Topes de la lista guardada. jig nombra hasta 1000 archivos; la cuenta puede ser mayor.
const (
	maxLeftOutFiles = 1000
	maxLeftOutPath  = 500
	maxLeftOutWhy   = 200
	maxLeftOutTotal = 100_000_000
)

// LeftOutFile es un archivo que no subió, con el motivo que dio jig.
type LeftOutFile struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// LeftOut son los archivos que no subieron: cuántos y los primeros.
type LeftOut struct {
	Total int
	Files []LeftOutFile
}

// SaveLeftOut suma a lo que ya se sabía de este proyecto lo que dejó fuera una subida: repetirla no duplica, y una subida
// posterior que deje algo más no borra lo anterior. Quien llama ya comprobó que la cuenta puede.
func SaveLeftOut(ctx context.Context, q store.Querier, project uuid.UUID, total int, files []LeftOutFile) error {
	had, err := readLeftOut(ctx, q, project)
	if err != nil {
		return err
	}
	seen := map[string]int{}
	var all []LeftOutFile
	add := func(f LeftOutFile) {
		if f.Path = clientText(f.Path, maxLeftOutPath); f.Path == "" {
			return
		}
		f.Why = clientText(f.Why, maxLeftOutWhy)
		if i, ok := seen[f.Path]; ok {
			all[i] = f
		} else if len(all) < maxLeftOutFiles {
			seen[f.Path] = len(all)
			all = append(all, f)
		}
	}
	for _, f := range had.Files {
		add(f)
	}
	for _, f := range files {
		add(f)
	}
	total = min(max(total, had.Total, len(all)), maxLeftOutTotal)
	if total == 0 {
		return nil
	}
	raw, err := json.Marshal(append([]LeftOutFile{}, all...))
	if err != nil {
		return err
	}
	return q.UpsertUploadExcluded(ctx, store.UpsertUploadExcludedParams{ProjectID: project, Total: int32(total), Files: raw})
}

// clientText es una línea de texto que mandó un cliente: sin caracteres de control ni de dirección, y con tope.
func clientText(s string, limit int) string {
	n := 0
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "\uFFFD") {
		if n == limit {
			break
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			r = '\uFFFD'
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

func readLeftOut(ctx context.Context, q store.Querier, project uuid.UUID) (LeftOut, error) {
	row, err := q.GetUploadExcluded(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return LeftOut{}, nil
	} else if err != nil {
		return LeftOut{}, err
	}
	out := LeftOut{Total: int(row.Total)}
	return out, json.Unmarshal(row.Files, &out.Files)
}

// LeftOut es lo que no subió al proyecto de una migración, para quien puede cambiar sus ajustes. Para los demás, o si no
// quedó nada fuera, ok es false.
func (s *Service) LeftOut(ctx context.Context, actor authz.Actor, m store.Migration) (out LeftOut, ok bool, err error) {
	if m.ProjectID == nil {
		return out, false, nil
	}
	p, err := s.Q.GetProjectByID(ctx, *m.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, false, nil
	} else if err != nil {
		return out, false, err
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	if !s.Authz.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p)) {
		return out, false, nil
	}
	out, err = readLeftOut(ctx, s.Q, p.ID)
	return out, err == nil && out.Total > 0, err
}
