package notify

import (
	"crypto/tls"
	"errors"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// host es el nombre del servidor de correo: la dirección sin el puerto.
func (c MailConfig) host() string {
	if i := strings.LastIndex(c.Addr, ":"); i >= 0 {
		return c.Addr[:i]
	}
	return c.Addr
}

// auth es la autenticación PLAIN de la cuenta, o nil sin usuario.
func (c MailConfig) auth() smtp.Auth {
	if c.User == "" {
		return nil
	}
	return smtp.PlainAuth("", c.User, c.Pass, c.host())
}

// conectar deja una sesión SMTP lista para enviar: conectada, cifrada si el servidor sabe y, con auth, autenticada. plazo
// acota toda la sesión. Quien la pide la cierra.
func conectar(addr, host string, auth smtp.Auth, plazo time.Duration) (*smtp.Client, error) {
	conn, err := net.DialTimeout("tcp", addr, plazoConexion)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(plazo)); err != nil {
		conn.Close()
		return nil, err
	}
	cifrado := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: raicesTLS}
	if _, port, err := net.SplitHostPort(addr); err == nil && port == puertoTLS {
		conn = tls.Client(conn, cifrado) // net/smtp reconoce la conexión cifrada y deja autenticar
	}
	cl, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return nil, err
	}
	falla := func(err error) (*smtp.Client, error) {
		cl.Close()
		return nil, err
	}
	if ok, _ := cl.Extension("STARTTLS"); ok {
		if err := cl.StartTLS(cifrado); err != nil {
			return falla(err)
		}
	}
	if auth != nil {
		if ok, _ := cl.Extension("AUTH"); !ok {
			return falla(errors.New("smtp: el servidor no admite autenticación")) // idioma: no (diagnóstico de quien opera)
		}
		if err := cl.Auth(auth); err != nil {
			return falla(err)
		}
	}
	return cl, nil
}

// Probar comprueba que el servidor de correo contesta y acepta la cuenta, sin mandar nada. cifrado dice si la sesión iba
// por TLS.
func (c MailConfig) Probar() (cifrado bool, err error) {
	cl, err := conectar(c.Addr, c.host(), c.auth(), plazoConexion)
	if err != nil {
		return false, err
	}
	defer cl.Close()
	_, cifrado = cl.TLSConnectionState()
	_ = cl.Quit() // ya se sabe lo que se quería saber
	return cifrado, nil
}
