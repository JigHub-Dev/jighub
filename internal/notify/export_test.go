package notify

import (
	"context"
	"crypto/x509"
	"testing"
	"time"

	"jighub/internal/store"
)

// DueForTest deja a las pruebas externas preguntar si una notificación toca por correo.
func DueForTest(r store.ListPendingEmailRow, now time.Time) bool { return due(r, now) }

// ComposeForTest escribe el correo de avisos de unas filas sin pasar por la base.
func ComposeForTest(m *Mailer, rows []store.ListPendingEmailRow) (subject, body, unsubscribe string) {
	list := make([]entry, len(rows))
	for i, r := range rows {
		list[i] = entryOfRow(context.Background(), m.Cfg.BaseURL, r)
	}
	return m.compose(context.Background(), &recipient{user: rows[0].UserID, name: rows[0].DisplayName}, list)
}

// RaicesTLSForTest hace que el envío se fíe del certificado del servidor de pruebas.
func RaicesTLSForTest(t *testing.T, pool *x509.CertPool) {
	antes := raicesTLS
	raicesTLS = pool
	t.Cleanup(func() { raicesTLS = antes })
}

// PuertoTLSForTest trata ese puerto como el 465 mientras dura la prueba.
func PuertoTLSForTest(t *testing.T, port string) {
	antes := puertoTLS
	puertoTLS = port
	t.Cleanup(func() { puertoTLS = antes })
}

// AsuntoForTest es el asunto tal como viaja.
func AsuntoForTest(s string) string { return asunto(s) }

// CuerpoHTMLForTest es la parte HTML de un correo.
func CuerpoHTMLForTest(body, base string) string { return cuerpoHTML(body, base) }

// PlazoMensajeForTest acorta el plazo de un envío mientras dura la prueba.
func PlazoMensajeForTest(t *testing.T, d time.Duration) {
	antes := plazoMensaje
	plazoMensaje = d
	t.Cleanup(func() { plazoMensaje = antes })
}
