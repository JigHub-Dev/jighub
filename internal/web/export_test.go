package web

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/billing"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/social"
	"jighub/internal/store"
)

// ShortenUploadsForTest acorta lo que se espera a quien sube y fija cuántas subidas de adjuntos admiten una dirección y una
// organización; devuelve cómo dejarlo.
func ShortenUploadsForTest(wait time.Duration, shared int) (restore func()) {
	grace, stall, each := uploadGrace, uploadStall, maxAttachShared
	uploadGrace, uploadStall, maxAttachShared = wait, wait, shared
	return func() { uploadGrace, uploadStall, maxAttachShared = grace, stall, each }
}

// AttachingForTest dice cuántas subidas de adjuntos tienen sitio ahora.
func (s *Server) AttachingForTest() int {
	s.attaching.mu.Lock()
	defer s.attaching.mu.Unlock()
	return s.attaching.all
}

// SetBillingProviderForTest pone un proveedor de pagos; en el servidor solo existe `sim`, que no cobra.
func (s *Server) SetBillingProviderForTest(p billing.Provider) {
	s.billing = billing.New(s.pool, s.authz, p, s.quota)
}

// SetSocialForTest pone un proveedor de identidad falso en lugar de GitHub y Google.
func (s *Server) SetSocialForTest(p ...social.Provider) { s.social = social.NewRegistry(p...) }

// OpenAccountClosingForTest enciende el borrado de cuentas; devuelve cómo dejarlo.
func OpenAccountClosingForTest() (restore func()) {
	old := closingOpen
	closingOpen = true
	return func() { closingOpen = old }
}

// SetSitemapMax baja el tope de direcciones por archivo del mapa del sitio para probar la paginación; devuelve cómo dejarlo.
func SetSitemapMax(n int) (restore func()) {
	old := sitemapMax
	sitemapMax = n
	return func() { sitemapMax = old }
}

// ClearCacheForTest vacía la caché en memoria para ver datos que la prueba acaba de cambiar en la base.
func (s *Server) ClearCacheForTest() { s.cache = newCache(512) }

// SetInboxBeatForTest acorta el latido del flujo de «Para mirar».
func (s *Server) SetInboxBeatForTest(d time.Duration) { s.vivo.inboxBeat = d }

// SetLiveRecheck deja a las pruebas no esperar a que caduque el permiso guardado de los flujos en vivo.
func SetLiveRecheck(s *Server, d time.Duration) { s.streams.recheck = d }

// ImportManager deja que una prueba arranque importaciones sin pasar por el formulario.
func (s *Server) ImportManager() *issueimport.Manager { return s.importManager() }

// TakeCopySlot deja a una persona con una copia «en marcha».
func (s *Server) TakeCopySlot(by uuid.UUID) func() {
	release, ok := s.com.CopySlot(by)
	if !ok {
		panic("ya tenía el turno")
	}
	return release
}

// VeMaquinaForTest es la regla de quién ve desde cuándo no se conecta la máquina que prueba un land.
func (s *Server) VeMaquinaForTest(ctx context.Context, ref ProjectRef, u *store.User, l issues.LandLink, puedeAqui bool) bool {
	return s.veMaquina(ctx, ref, u, l, puedeAqui)
}
