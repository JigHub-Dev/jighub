package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// textHash es la huella de un texto sin lo que el navegador cambia al enviarlo (saltos de línea y blancos de los extremos).
func textHash(s string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(toLF(s))))
	return hex.EncodeToString(sum[:12])
}

// fieldChange dice qué hacer con un campo de un formulario de edición. seen es la huella de lo que el formulario enseñó (campo
// oculto «…_antes»; sin él, manda quien guarda). write: hay que escribirlo, porque la persona lo cambió. clash: además, lo
// guardado (cur) cambió entretanto y dice otra cosa.
func fieldChange(typed, seen, cur string) (write, clash bool) {
	if seen == "" {
		return true, false
	}
	if seen == textHash(typed) {
		return false, false
	}
	return true, seen != textHash(cur) && textHash(typed) != textHash(cur)
}

// descriptionNow es el texto de la descripción guardada ("" si no hay).
func (s *Server) descriptionNow(ctx context.Context, sub conv.Subject) (string, error) {
	body, err := s.q.GetDescriptionBody(ctx, store.GetDescriptionBodyParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return body, err
}
