package web_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/store"
)

// Con una sola organización y la conexión puesta por quien administra la instalación, la nube sigue recortando la sesión de
// SSO a la organización; solo la instalación de una sola empresa abre con ella la cuenta.
func TestSSOUnaOrganizacionNubeRecortaYEmpresaAbre(t *testing.T) {
	for _, c := range []struct {
		name  string
		mode  config.Mode
		whole bool
	}{{"nube", config.ModeCloud, false}, {"una empresa", config.ModeSingle, true}} {
		t.Run(c.name, func(t *testing.T) {
			e := newSSOEnv(t, func(cfg *config.Config) { cfg.Mode = c.mode })
			ctx := context.Background()
			admin := e.addUser(t, "ana", "owner", true)
			nora := e.addUser(t, "nora", "contributor", false)
			org := mustOrg(t, e.env)
			conn, err := e.q.CreateSSOConnection(ctx, store.CreateSSOConnectionParams{ID: uuid.New(), OrgID: org.ID, Name: "IdP", Issuer: "https://idp.test", ClientID: "c",
				ClientSecretSealed: []byte("x"), AllowedDomains: []string{"empresa.test"}, DefaultRole: "reader", AcceptedAmr: []string{}, SessionHours: 24, CreatedBy: &admin.ID})
			if err != nil {
				t.Fatal(err)
			}
			e.sql(t, `UPDATE sso_connections SET state = 'active' WHERE id = $1`, conn.ID)
			token, err := e.service.NewSSOSession(ctx, nora.ID, auth.Client{UserAgent: "prueba"}, conn.ID)
			if err != nil {
				t.Fatal(err)
			}
			ses := &http.Cookie{Name: auth.CookieName, Value: token}

			expect(t, e.do(t, http.MethodGet, "/orgs/equipo/proyectos", nil, ses), 200)
			w := e.do(t, http.MethodGet, "/ajustes/registro", nil, ses)
			if c.whole && w.Code != http.StatusOK {
				t.Errorf("la cuenta, en la instalación de una sola empresa: %d", w.Code)
			}
			if !c.whole && w.Code != http.StatusSeeOther && w.Code != http.StatusForbidden {
				t.Errorf("lo personal se abre en la nube con el SSO de una organización: %d", w.Code)
			}
		})
	}
}
