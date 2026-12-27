package salud

// Fuentes que salen de la máquina o de la red: memoria, certificado y webhook.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/config"
	"jighub/internal/netguard"
)

// MemoriaLibre es el porcentaje de memoria disponible del servidor. Solo Linux; dentro de un contenedor es la del anfitrión.
func MemoriaLibre() (int, error) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return memoria(f)
}

func memoria(r io.Reader) (int, error) {
	var total, free int64
	s := bufio.NewScanner(r)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 2 {
			continue
		}
		n, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total = n
		case "MemAvailable:":
			free = n
		}
	}
	if err := s.Err(); err != nil {
		return 0, err
	}
	if total <= 0 {
		return 0, errors.New("salud: sin datos de memoria") // idioma: no, registro
	}
	return int(free * 100 / total), nil
}

// ErrCertificado es un certificado que no es de la dirección pública.
var ErrCertificado = errors.New("salud: el certificado no es de esta dirección") // idioma: no, registro

// CertificadoDe da cuándo vence el certificado que sirve base, o nil si base no es https o es esta misma máquina. Recuerda la
// respuesta una hora (un fallo, cinco minutos).
func CertificadoDe(base string) func(context.Context) (time.Time, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil
	}
	// Los nombres de red interna (.internal, .local) sí se miran: su certificado también vence.
	host, port := u.Hostname(), u.Port()
	if config.HostLocal(host) {
		return nil
	}
	if port == "" {
		port = "443"
	}
	var mu sync.Mutex
	var until, expires time.Time
	var last error
	return func(ctx context.Context) (time.Time, error) {
		mu.Lock()
		defer mu.Unlock()
		if time.Now().Before(expires) {
			return until, last
		}
		until, last = leerCertificado(ctx, host, port)
		if last != nil && ctx.Err() != nil {
			return until, last // se acabó el plazo de quien preguntaba: no dice nada del certificado
		}
		keep := time.Hour
		if last != nil {
			keep = 5 * time.Minute
		}
		expires = time.Now().Add(keep)
		return until, last
	}
}

func leerCertificado(ctx context.Context, host, port string) (time.Time, error) {
	// Solo se leen la fecha y el nombre, y no se envía nada: no se exige la cadena, que con una autoridad propia de la empresa
	// este proceso puede no conocer.
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: probeDeadline}, Config: &tls.Config{ServerName: host, InsecureSkipVerify: true}}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return time.Time{}, err
	}
	defer conn.Close()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return time.Time{}, errors.New("salud: el servidor no mandó certificado") // idioma: no, registro
	}
	if err := certs[0].VerifyHostname(host); err != nil {
		return time.Time{}, ErrCertificado
	}
	return certs[0].NotAfter, nil
}

// Latido pide una dirección de un vigilante externo (healthchecks.io y parecidos). La dirección suele llevar un token: no
// sale en ningún error.
func Latido(target string) func(ctx context.Context) error {
	client := netguard.NewClient(netguard.Options{AllowPrivate: true, Timeout: 10 * time.Second})
	return func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return errors.New("la dirección no vale") // idioma: no, registro
		}
		return pedir(client, req)
	}
}

// Webhook manda cada aviso como JSON a una dirección que puso quien administra. Lleva «text» (Slack, Mattermost), «title» y
// «key». La dirección suele llevar un token: no sale en ningún error.
func Webhook(target string) func(ctx context.Context, key, title, body string) error {
	client := netguard.NewClient(netguard.Options{AllowPrivate: true, Timeout: 10 * time.Second})
	return func(ctx context.Context, key, title, body string) error {
		payload, err := json.Marshal(map[string]string{"key": key, "title": title, "text": title + "\n\n" + body})
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
		if err != nil {
			return errors.New("la dirección no vale") // idioma: no, registro
		}
		req.Header.Set("Content-Type", "application/json")
		return pedir(client, req)
	}
}

// pedir hace una petición a una dirección secreta: el error no la repite.
func pedir(client *http.Client, req *http.Request) error {
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		var op *net.OpError
		if errors.As(err, &op) {
			err = op.Err
		}
		return fmt.Errorf("no se pudo conectar: %w", err) // idioma: no, registro
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("respondió %d", resp.StatusCode) // idioma: no, registro
	}
	return nil
}
