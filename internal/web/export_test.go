package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/billing"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/rls"
	"jighub/internal/runners"
	"jighub/internal/sites"
	"jighub/internal/social"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// TituloListadoForTest es lo que una lista enseña del motivo de un cambio de project: el título y, aparte, de qué propuesta viene.
func (s *Server) TituloListadoForTest(ctx context.Context, project uuid.UUID, motive string) (string, vbase.DeLaPropuesta) {
	var de vbase.DeLaPropuesta
	s.titleMotivesIn(ctx, []motiveIn{{project, &motive, &de}})
	return motive, de
}

// SizeImagesForTest es lo que se le hace con sus imágenes a un README recién pintado.
func (s *Server) SizeImagesForTest(ctx context.Context, p store.Project, tx uint64, rawBase, doc string) (string, bool) {
	return s.sizeImages(ctx, p, tx, rawBase, doc)
}

// ShortenUploadsForTest acorta lo que se espera a quien sube y fija cuántas subidas de adjuntos admiten una dirección y una
// organización; devuelve cómo dejarlo.
func ShortenUploadsForTest(wait time.Duration, shared int) (restore func()) {
	grace, stall, each := uploadGrace, uploadStall, maxAttachShared
	uploadGrace, uploadStall, maxAttachShared = wait, wait, shared
	return func() { uploadGrace, uploadStall, maxAttachShared = grace, stall, each }
}

// UnreachableRoutesForTest son los patrones de pantalla registrados en un mux que dispatch no usa para su dirección, y
// cuántos se miraron.
func (s *Server) UnreachableRoutesForTest() (unreachable []string, total int) {
	wildcard := regexp.MustCompile(`\{[^}]*\}`)
	for name, mux := range map[string]*http.ServeMux{"global": s.global, "proyectos": s.projects} {
		for _, pattern := range muxPatterns(mux) {
			total++
			method, path, ok := strings.Cut(pattern, " ")
			if !ok {
				method, path = http.MethodGet, pattern
			}
			path = wildcard.ReplaceAllString(strings.ReplaceAll(path, "{$}", ""), "x")
			if s.muxFor(httptest.NewRequest(method, path, nil)) != mux {
				unreachable = append(unreachable, name+": "+pattern)
			}
		}
	}
	slices.Sort(unreachable)
	return unreachable, total
}

// muxPatterns lee los patrones del índice de http.ServeMux, que no tiene cómo enumerarlos.
func muxPatterns(m *http.ServeMux) []string {
	index := reflect.ValueOf(m).Elem().FieldByName("index")
	seen := map[string]bool{}
	var out []string
	add := func(list reflect.Value) {
		for i := range list.Len() {
			if p := list.Index(i).Elem().FieldByName("str").String(); !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	add(index.FieldByName("multis"))
	for it := index.FieldByName("segments").MapRange(); it.Next(); {
		add(it.Value())
	}
	return out
}

// HasPageForTest dice si alguna pantalla atiende esa dirección, pidiéndola o enviándole un formulario.
func (s *Server) HasPageForTest(path string) bool {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		r := httptest.NewRequest(method, path, nil)
		if _, pattern := s.muxFor(r).Handler(r); pattern != "" {
			return true
		}
	}
	return false
}

// APIRoutesForTest son los patrones de la API.
func (s *Server) APIRoutesForTest() []string { return s.api.Routes() }

// AttachingForTest dice cuántas subidas de adjuntos tienen sitio ahora.
func (s *Server) AttachingForTest() int {
	s.attaching.mu.Lock()
	defer s.attaching.mu.Unlock()
	return s.attaching.All
}

// SetBillingProviderForTest pone un proveedor de pagos; en el servidor solo existe `sim`, que no cobra.
func (s *Server) SetBillingProviderForTest(p billing.Provider) {
	s.billing = billing.New(s.pool, s.authz, p, s.quota)
}

// ForgetReturnsForTest hace como si ya hubieran pasado los segundos en que un retorno repetido recibe la misma respuesta.
func (s *Server) ForgetReturnsForTest() {
	s.returns.mu.Lock()
	defer s.returns.mu.Unlock()
	clear(s.returns.m)
}

// SetSocialForTest pone un proveedor de identidad falso en lugar de GitHub y Google.
func (s *Server) SetSocialForTest(p ...social.Provider) { s.social = social.NewRegistry(p...) }

// OpenAccountClosingForTest enciende el borrado de cuentas; devuelve cómo dejarlo.
func OpenAccountClosingForTest() (restore func()) {
	old := vbase.ClosingOpen
	vbase.ClosingOpen = true
	return func() { vbase.ClosingOpen = old }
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

// SetInboxBeatForTest acorta el latido del flujo de «Avisos».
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
func (s *Server) VeMaquinaForTest(ctx context.Context, ref vbase.ProjectRef, u *store.User, l issues.LandLink, puedeAqui bool) bool {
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
var BlockSpan = vcodigo.BlockSpanV

// SetVisibilityWithToken cambia la visibilidad como lo haría la API con ese token de aplicación.
func (s *Server) SetVisibilityWithToken(ctx context.Context, raw string, p store.Project, visibility string) error {
	pr, err := s.oauth.Authenticate(ctx, raw, "203.0.113.20")
	if err != nil {
		return err
	}
	_, err = s.accounts.SetVisibility(rls.WithOrg(ctx, p.OrgID), accounts.Caller{Actor: pr.Actor, IP: "203.0.113.20"}, p, visibility)
	return err
}

// TokenCan es la decisión de permisos para ese token de aplicación sobre un proyecto.
func (s *Server) TokenCan(ctx context.Context, raw string, act authz.Action, p store.Project) (bool, error) {
	pr, err := s.oauth.Authenticate(ctx, raw, "203.0.113.20")
	if err != nil {
		return false, err
	}
	return s.authz.Can(rls.WithOrg(ctx, p.OrgID), pr.Actor, act, authz.ProjectRes(p)), nil
}

// RenameWithToken cambia la dirección como lo haría la API con ese token de aplicación.
func (s *Server) RenameWithToken(ctx context.Context, raw string, p store.Project, name string) error {
	pr, err := s.oauth.Authenticate(ctx, raw, "203.0.113.20")
	if err != nil {
		return err
	}
	_, err = s.accounts.RenameProject(rls.WithOrg(ctx, p.OrgID), accounts.Caller{Actor: pr.Actor, IP: "203.0.113.20"}, p, name, p.Slug)
	return err
}

// AnalysisPickFor lee el filtro de la página de Análisis.
var AnalysisPickFor = analysisPick

// AnalysisIssueHref es la dirección de «Abrir un issue» de un resultado.
var AnalysisIssueHref = vcodigo.AnalysisIssueHrefV

// RunnersForTest es el registro de runners del servidor.
func (s *Server) RunnersForTest() *runners.Service { return s.runners }
