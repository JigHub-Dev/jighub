package espacio

// Lo que se prepara para descargar (exportar un proyecto o sus issues). Estar pasado del tope nunca impide llevarse lo suyo: el
// tope del dueño no lo frena, aunque cuenta mientras el archivo exista. El de la instalación sí.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"jighub/internal/quota"
	"jighub/internal/store"
)

// downloadRefused es err si de verdad impide preparar la descarga: la falta de sitio del dueño no. Si además no cabe en la
// instalación, lo que la impide es eso y así se dice.
func downloadRefused(st State, add int64, err error) error {
	var full *quota.Exceeded
	if !errors.As(err, &full) || full.Installation {
		return err
	}
	if !st.InstallationFull(add) {
		return nil
	}
	whole := *full
	whole.Installation = true
	return &whole
}

// CheckDownload es CheckRoom para lo que se va a descargar.
func (s *Service) CheckDownload(ctx context.Context, org uuid.UUID, add int64) error {
	if !s.Enforced() {
		return nil
	}
	o, err := s.OwnerOf(ctx, org)
	if err != nil {
		return err
	}
	add = max(add, 1)
	st, err := s.Balance(ctx, o, add, nil)
	return downloadRefused(st, add, err)
}

// HoldDownload es HoldFor para el archivo ya preparado: queda apartado aunque el dueño esté pasado.
func (s *Service) HoldDownload(ctx context.Context, org, id uuid.UUID, bytes int64, ttl time.Duration) error {
	if !s.Enforced() {
		return nil
	}
	o, err := s.OwnerOf(ctx, org)
	if err != nil {
		return err
	}
	if err := s.Unhold(ctx, id); err != nil {
		return err
	}
	put := func(ctx context.Context, q store.Querier) error {
		return q.PutStorageHold(cross(ctx), store.PutStorageHoldParams{ImportID: id, OrgID: org, Bytes: bytes, TtlSeconds: int32(ttl / time.Second)})
	}
	add := max(bytes, 1)
	st, err := s.Balance(ctx, o, add, put)
	if err == nil {
		return nil
	}
	if err = downloadRefused(st, add, err); err != nil {
		return err
	}
	return put(ctx, store.New(s.pool))
}
