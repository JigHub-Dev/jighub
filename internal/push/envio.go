package push

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"jighub/internal/netguard"
)

const (
	sendTimeout = 10 * time.Second
	// ttl es lo que el servicio de avisos guarda el envío si el teléfono está apagado.
	ttl = 24 * time.Hour
)

// ErrGone es un 404 o un 410: la suscripción ya no existe.
var ErrGone = errors.New("push: el servicio de avisos ya no conoce este dispositivo") // idioma: no

// BusyError es un 429: hay que esperar; no cuenta como fallo del dispositivo.
type BusyError struct{ After time.Duration }

func (e *BusyError) Error() string { return "push: el servicio de avisos pide esperar" } // idioma: no

// Sender entrega una carga a un dispositivo. En producción es *Client; las pruebas ponen uno que no sale a la red.
type Sender interface {
	Send(ctx context.Context, sub Subscription, payload []byte) error
}

// Client envía por Web Push: cifra, firma y hace el POST al servicio de avisos del navegador.
type Client struct {
	HTTP    *http.Client
	key     *Key
	subject string // quién envía, para el servicio de avisos (RFC 8292 §2.1)
}

// newClient usa el cliente común: sin redirecciones y sin direcciones internas.
func newClient(key *Key, subject string) *Client {
	return &Client{HTTP: netguard.NewClient(netguard.Options{Timeout: sendTimeout}), key: key, subject: subject}
}

// Send implementa Sender. Sus errores no llevan la dirección de envío: quien la tiene puede mandar avisos a ese navegador.
func (c *Client) Send(ctx context.Context, sub Subscription, payload []byte) error {
	u, err := checkEndpoint(sub.Endpoint) // otra vez: lo guardado no se da por bueno
	if err != nil {
		return err
	}
	body, err := encrypt(payload, sub.P256dh, sub.Auth)
	if err != nil {
		return err
	}
	authorization, err := c.key.authorization("https://"+u.Hostname(), c.subject, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return ErrDevice
	}
	req.Header.Set("Authorization", authorization)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(ttl/time.Second)))
	res, err := c.HTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("push: no se pudo enviar a %s: %w", u.Hostname(), err) // idioma: no
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4<<10))
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return ErrGone
	case res.StatusCode == http.StatusTooManyRequests:
		after, _ := strconv.Atoi(res.Header.Get("Retry-After"))
		return &BusyError{After: time.Duration(after) * time.Second}
	}
	return fmt.Errorf("push: %s respondió %d", u.Hostname(), res.StatusCode) // idioma: no
}
