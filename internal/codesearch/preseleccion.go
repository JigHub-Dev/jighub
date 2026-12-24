package codesearch

// Preselección para quien tiene que leer los archivos en jig y no puede perderse ninguno (internal/reemplazo).

import (
	"context"

	"github.com/google/uuid"
)

// MayHold deja de files los que pueden llevar el texto de m: los que el índice no descarta y los que no conoce (los minificados,
// los grandes y los que aún no indexó). binary son los que aparta como binarios, que para el índice incluye el texto que no está en
// UTF-8. Como en Search, un archivo
// solo se descarta si estaba en el índice antes y después de preguntar. m nil no descarta más que los binarios.
func MayHold(ctx context.Context, db DB, project uuid.UUID, files []File, m *Matcher) (keep, binary []File, err error) {
	var need *Need
	if m != nil {
		need = m.Need
	}
	for rest := files; len(rest) > 0; {
		part := rest[:min(filesChunk, len(rest))]
		rest = rest[len(part):]
		var hashes []string
		seen := map[string]bool{}
		for _, f := range part {
			if f.Hash != "" && !seen[f.Hash] {
				seen[f.Hash] = true
				hashes = append(hashes, f.Hash)
			}
		}
		before, err := indexed(ctx, db, project, hashes)
		if err != nil {
			return nil, nil, err
		}
		var cands []string
		if m != nil {
			if cands, err = candidates(ctx, db, project, hashes, need); err != nil {
				return nil, nil, err
			}
		}
		after, err := indexed(ctx, db, project, hashes)
		if err != nil {
			return nil, nil, err
		}
		may := make(map[string]bool, len(cands))
		for _, h := range cands {
			may[h] = true
		}
		for _, f := range part {
			skip, was := before[f.Hash]
			_, is := after[f.Hash]
			switch {
			case f.Hash == "" || !was || !is || may[f.Hash]:
				keep = append(keep, f)
			case skip == SkipBinary:
				binary = append(binary, f)
			case skip != "" || m == nil:
				keep = append(keep, f)
			}
		}
	}
	return keep, binary, nil
}
