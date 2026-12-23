package web

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/billing"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/sites"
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

// BoardRoutesForTest son los patrones registrados bajo /{org}/tableros.
func (s *Server) BoardRoutesForTest() []string { return append([]string{}, s.boards.routes...) }

// APIRoutesForTest son los patrones de la API, tableros incluidos.
func (s *Server) APIRoutesForTest() []string { return s.api.Routes() }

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

// AdvanceCacheForTest hace que la memoria corta vea pasar d sin esperarlo.
func (s *Server) AdvanceCacheForTest(d time.Duration) { s.cache.ahead.Add(int64(d)) }

// SetPlanWaitForTest acorta lo que «Plan y facturación» espera a jig.
func (s *Server) SetPlanWaitForTest(d time.Duration) { s.space.PlanWait = d }

// SetInboxBeatForTest acorta el latido del flujo de «Para mirar».
func (s *Server) SetInboxBeatForTest(d time.Duration) { s.vivo.inboxBeat = d }

// LiveRecheckForTest es cada cuánto vuelve a mirar el permiso un flujo abierto.
func LiveRecheckForTest(s *Server) time.Duration { return s.streams.ttl() }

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

// SiteLimitForTest baja el tope de peticiones por sitio, para llegar a él.
func (s *Server) SiteLimitForTest(n int) { s.sites.perSite = newWindowLimiter(n, time.Minute) }

// ForgetJigForTest olvida lo leído de jig, para probar qué pasa cuando deja de contestar.
func (s *Server) ForgetJigForTest() { s.forgetJig() }

// SiteSealForTest firma un pase o una cookie de sitios con la clave de este servidor, para probar los que no valen.
func (s *Server) SiteSealForTest(kind string, c sites.Claims) string {
	return s.sites.signer.Seal(kind, c)
}

// ImportCheck es lo que una importación vuelve a mirar mientras corre.
func (s *Server) ImportCheck(user, project uuid.UUID) func(context.Context) error {
	return s.importCheck(user, project)
}

// BlockSpan es el tramo de un bloque de la autoría.
var BlockSpan = blockSpan
