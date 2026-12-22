package notify_test

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"jighub/internal/notify"
)

// smtpFalso atiende una conexión: acepta el mensaje y, al recibir QUIT, cuelga sin contestar. Si mudo, ni saluda.
func smtpFalso(t *testing.T, mudo bool) (addr string, recibido chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	recibido = make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		t.Cleanup(func() { c.Close() })
		if mudo {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		say("220 falso")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "DATA"):
				say("354 adelante")
				var msg strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					msg.WriteString(l)
				}
				recibido <- msg.String()
				say("250 aceptado")
			case strings.HasPrefix(line, "QUIT"):
				return
			default:
				say("250 bien")
			}
		}
	}()
	return ln.Addr().String(), recibido
}

func TestUnMensajeAceptadoCuentaComoEnviadoAunqueFalleLaDespedida(t *testing.T) {
	addr, recibido := smtpFalso(t, false)
	send := notify.MailConfig{Addr: addr, From: "jighub <j@ejemplo.test>"}.SMTPSender()
	if err := send("ana@ejemplo.test", "Cambió tu correo", "Hola.\nAdiós.", "", ""); err != nil {
		t.Fatalf("el servidor lo aceptó: %v", err)
	}
	if msg := <-recibido; !strings.Contains(msg, "To: ana@ejemplo.test\r\n") || !strings.Contains(msg, "Hola.\r\nAdi") {
		t.Fatalf("mensaje: %q", msg)
	}
}

// Un correo de avisos lleva las cabeceras de baja en un clic; los demás, ninguna.
func TestCabecerasDeBajaEnUnClic(t *testing.T) {
	for url, lleva := range map[string]bool{"https://hub.test/avisos/baja?t=abc.def": true, "": false} {
		addr, recibido := smtpFalso(t, false)
		if err := (notify.MailConfig{Addr: addr, From: "j@ejemplo.test"}).SMTPSender()("ana@ejemplo.test", "Hola", "Cuerpo.", url, ""); err != nil {
			t.Fatal(err)
		}
		msg := <-recibido
		cabeceras, _, _ := strings.Cut(msg, "\r\n\r\n")
		for _, h := range []string{"List-Unsubscribe: <" + url + ">\r\n", "List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n"} {
			if strings.Contains(cabeceras+"\r\n", h) != lleva {
				t.Fatalf("con baja %q: cabeceras %q", url, cabeceras)
			}
		}
		if !lleva && strings.Contains(cabeceras, "List-Unsubscribe") {
			t.Fatalf("sin baja no hay cabecera: %q", cabeceras)
		}
	}
}

func TestUnServidorDeCorreoMudoNoCuelgaLaPasada(t *testing.T) {
	notify.PlazoMensajeForTest(t, 300*time.Millisecond)
	addr, _ := smtpFalso(t, true)
	send := notify.MailConfig{Addr: addr, From: "j@ejemplo.test"}.SMTPSender()
	fin := make(chan error, 1)
	go func() { fin <- send("ana@ejemplo.test", "a", "b", "", "") }()
	select {
	case err := <-fin:
		if err == nil {
			t.Fatal("sin saludo no hay envío")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("el envío sigue esperando")
	}
}

// Con un remitente con nombre visible, el sobre lleva solo la dirección; si el servidor ofrece STARTTLS (587), la contraseña y el
// mensaje van cifrados.
func TestStartTLSYRemitenteConNombre(t *testing.T) {
	cert, raices := certDePrueba(t)
	notify.RaicesTLSForTest(t, raices)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	visto := make(chan []string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { c.Close() }()
		var lineas []string
		cifrado := false
		r := bufio.NewReader(c)
		say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		say("220 falso")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				visto <- lineas
				return
			}
			line = strings.TrimSpace(line)
			if cifrado {
				line = "tls " + line
			}
			lineas = append(lineas, line)
			cmd := strings.TrimPrefix(line, "tls ")
			switch {
			case strings.HasPrefix(cmd, "EHLO") && !cifrado:
				say("250-falso\r\n250 STARTTLS")
			case strings.HasPrefix(cmd, "EHLO"):
				say("250-falso\r\n250 AUTH PLAIN")
			case cmd == "STARTTLS":
				say("220 adelante")
				s := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
				c, r, cifrado = s, bufio.NewReader(s), true
			case strings.HasPrefix(cmd, "AUTH"):
				say("235 dentro")
			case cmd == "DATA":
				say("354 adelante")
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					lineas = append(lineas, strings.TrimSpace(l))
				}
				say("250 aceptado")
			case cmd == "QUIT":
				say("221 adiós")
				visto <- lineas
				return
			default:
				say("250 bien")
			}
		}
	}()
	send := notify.MailConfig{Addr: ln.Addr().String(), User: "resend", Pass: "clave-de-prueba", From: "jighub <hola@jighub.test>"}.SMTPSender()
	if err := send("ana@ejemplo.test", "Hola", "Cuerpo.", "", ""); err != nil {
		t.Fatal(err)
	}
	todo := "\n" + strings.Join(<-visto, "\n") + "\n"
	for _, esperado := range []string{"\nSTARTTLS\n", "\ntls AUTH PLAIN ", "\ntls MAIL FROM:<hola@jighub.test>", "\ntls RCPT TO:<ana@ejemplo.test>", "\nFrom: \"jighub\" <hola@jighub.test>\n"} {
		if !strings.Contains(todo, esperado) {
			t.Errorf("falta %q en:%s", esperado, todo)
		}
	}
}

func certDePrueba(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}
