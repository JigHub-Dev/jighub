package notify

import (
	"context"

	"github.com/google/uuid"
)

// Resummarize arma, con lo que la persona lee ahora, el correo del resumen que describe detail. send falso: no queda nada que
// mandar.
type Resummarize func(ctx context.Context, user uuid.UUID, detail []byte) (title, body string, send bool, err error)
