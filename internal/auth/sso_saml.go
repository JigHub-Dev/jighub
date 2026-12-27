package auth

import (
	"context"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ErrSAMLReplay es una respuesta SAML que ya se usó: una aserción vale una sola vez.
var ErrSAMLReplay = idioma.NuevoError(textos.CuentasEntrarSAMLRepetida)

// ConsumeSAMLAssertion anota el ID de una aserción verificada hasta que venza. Si ya estaba anotado devuelve ErrSAMLReplay. Se llama
// después de verificar la firma (un ID sin verificar no puede llenar la tabla) y antes de dejar entrar a nadie. La entrada de
// prueba también la consume.
func (s *Service) ConsumeSAMLAssertion(ctx context.Context, conn store.SsoConnection, assertionID string, expires time.Time) error {
	_ = s.q.PurgeSAMLAssertions(ctx) // limpieza de las vencidas; si falla, la siguiente entrada lo reintenta
	n, err := s.q.ConsumeSAMLAssertion(ctx, store.ConsumeSAMLAssertionParams{ConnectionID: conn.ID, OrgID: conn.OrgID, AssertionID: assertionID, ExpiresAt: ts(expires)})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrSAMLReplay
	}
	return nil
}
