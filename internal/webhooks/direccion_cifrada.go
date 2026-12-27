package webhooks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/db"
	"jighub/internal/secretbox"
	"jighub/internal/store"
)

// La dirección de un webhook suele llevar su secreto en la ruta: en la base solo está cifrada (`url_sealed`), con la clave
// maestra y atada a su fila, y la columna `url` queda vacía. Aparte queda la máquina de destino (`url_host`), que ya se enseñaba
// tapada y hace falta en avisos que no tienen la clave. Las que había en claro las cifra PasoDirecciones al arrancar
// (docs/diseno/WEBHOOKS-DIRECCION-CIFRADA.md).

func urlAAD(id uuid.UUID) string { return "webhook-url:" + id.String() }

// opened devuelve la fila con la dirección en `Url`, solo en memoria. Si no se puede descifrar queda vacía.
func (s *Service) opened(w store.Webhook) store.Webhook {
	b, err := secretbox.Open(s.master, urlAAD(w.ID), w.UrlSealed)
	if err != nil {
		slog.Warn("webhooks: no se pudo leer la dirección", "webhook", w.ID, "error", err)
	}
	w.Url = string(b)
	return w
}

// sealURL guarda la dirección de una fila ya escrita.
func (s *Service) sealURL(ctx context.Context, id uuid.UUID, raw string) (store.Webhook, error) {
	sealed, err := secretbox.Seal(s.master, urlAAD(id), []byte(raw))
	if err != nil {
		return store.Webhook{}, err
	}
	return s.q.SetWebhookURL(ctx, store.SetWebhookURLParams{ID: id, UrlSealed: sealed, UrlHost: audit.Destination(raw)})
}

var errClaveAjena = errors.New("la clave de cifrado no es la de esta instalación (no abre ningún secreto de webhook guardado); " + // idioma: no
	"no se cambió nada: arranca con la JIGHUB_SECRET_KEY o el secret.key originales") // idioma: no

// PasoDirecciones cifra las direcciones que queden en claro y vacía la columna. La clave solo se pide si hay alguna.
func PasoDirecciones(clave func() ([]byte, error)) db.Paso {
	return db.Paso{
		Nombre: "cifrar las direcciones de los webhooks", // idioma: no
		Falta: func(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
			var falta bool
			err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM webhooks WHERE url <> '')").Scan(&falta)
			return falta, err
		},
		Aplicar: func(ctx context.Context, pool *pgxpool.Pool) error {
			master, err := clave()
			if err != nil {
				return fmt.Errorf("%w; no se cambió nada: arranca con la clave de esta instalación", err) // idioma: no
			}
			n, err := cifrarDirecciones(ctx, pool, master)
			if err == nil {
				slog.Info("direcciones de webhook cifradas", "cuántas", n)
			}
			return err
		},
	}
}

// cifrarDirecciones lo hace todo en una transacción: cifra cada dirección, la vuelve a leer y descifrar, y solo si todas
// coinciden vacía la columna en claro. Ningún error lleva direcciones.
func cifrarDirecciones(ctx context.Context, pool *pgxpool.Pool, master []byte) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	// Nadie escribe webhooks mientras tanto; leerlos sigue siendo posible.
	for _, sql := range []string{"SET LOCAL lock_timeout = '30s'", "LOCK TABLE webhooks IN EXCLUSIVE MODE"} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			return 0, err
		}
	}
	rows, err := tx.Query(ctx, "SELECT id, url, secret_sealed FROM webhooks WHERE url <> '' ORDER BY id")
	if err != nil {
		return 0, err
	}
	type fila struct {
		ID      uuid.UUID
		URL     string
		Secreto []byte
	}
	filas, err := pgx.CollectRows(rows, pgx.RowToStructByPos[fila])
	if err != nil {
		return 0, err
	}
	// Con una clave equivocada todo cifraría y descifraría bien, y luego no valdría nada: tiene que abrir algo de antes.
	suya := len(filas) == 0
	for _, f := range filas {
		if _, err := open(master, f.Secreto); err == nil {
			suya = true
			break
		}
	}
	if !suya {
		return 0, errClaveAjena
	}
	for _, f := range filas {
		sealed, err := secretbox.Seal(master, urlAAD(f.ID), []byte(f.URL))
		if err != nil {
			return 0, fmt.Errorf("webhook %s: %w", f.ID, err)
		}
		var got []byte
		if err := tx.QueryRow(ctx, "UPDATE webhooks SET url_sealed = $2, url_host = $3 WHERE id = $1 RETURNING url_sealed", f.ID, sealed, audit.Destination(f.URL)).Scan(&got); err != nil {
			return 0, fmt.Errorf("webhook %s: %w", f.ID, err)
		}
		if back, err := secretbox.Open(master, urlAAD(f.ID), got); err != nil || string(back) != f.URL {
			return 0, fmt.Errorf("webhook %s: lo guardado cifrado no se descifra igual que la dirección original; no se cambió nada", f.ID) // idioma: no
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE webhooks SET url = '' WHERE url <> ''"); err != nil {
		return 0, err
	}
	return len(filas), tx.Commit(ctx)
}
