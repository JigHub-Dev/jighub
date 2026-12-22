package notify_test

import (
	"bufio"
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"testing"

	"jighub/internal/notify"
)

// El asunto no pasa de 150 letras, va en una sola línea lógica y cada línea plegada cabe en una cabecera.
func TestAsuntoAcotado(t *testing.T) {
	got := notify.AsuntoForTest("uno\r\nBcc: x " + strings.Repeat("ñ", 400))
	for _, line := range strings.Split(got, "\r\n") {
		if len(line) > 78 || strings.HasPrefix(line, "Bcc:") {
			t.Fatalf("línea %q", line)
		}
	}
	if strings.Contains(got, "\n=") {
		t.Fatalf("sin plegar: %q", got)
	}
	if long := notify.AsuntoForTest(strings.Repeat("a", 400)); len(long) > 260 {
		t.Fatalf("sin tope: %d", len(long))
	}
}

// La parte HTML escapa todo y solo enlaza lo de la instalación.
func TestHTMLSoloEnlazaLoPropio(t *testing.T) {
	got := notify.CuerpoHTMLForTest("<b>hola</b> https://otro.test/x\nhttps://hub.test/a?b=1&c=2", "https://hub.test")
	for _, want := range []string{"&lt;b&gt;hola", `<a href="https://hub.test/a?b=1&amp;c=2">`} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %s", want, got)
		}
	}
	if strings.Contains(got, `href="https://otro.test`) {
		t.Error("enlazó una dirección ajena")
	}
}

// Las dos partes van en quoted-printable: ninguna línea larga llega al servidor.
func TestMensajeConDosPartesYLineasCortas(t *testing.T) {
	addr, recibido := smtpFalso(t, false)
	send := notify.MailConfig{Addr: addr, From: "j@ejemplo.test"}.SMTPSender()
	if err := send("ana@ejemplo.test", "Hola", strings.Repeat("á", 3000), "", "https://hub.test/x"); err != nil {
		t.Fatal(err)
	}
	msg := <-recibido
	for _, want := range []string{"multipart/alternative", "text/plain", "text/html", "quoted-printable", "Auto-Submitted: auto-generated", "References: <hilo."} {
		if !strings.Contains(msg, want) {
			t.Errorf("falta %q", want)
		}
	}
	for _, line := range strings.Split(msg, "\r\n") {
		if len(line) > 998 {
			t.Fatalf("línea de %d octetos", len(line))
		}
	}
}

// servidorQueContesta responde `rcpt` a RCPT TO y acepta lo demás.
func servidorQueContesta(t *testing.T, ln net.Listener, rcpt string) {
	go func() {
		c, err := ln.Accept()
		if err != nil {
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
			case strings.HasPrefix(line, "RCPT"):
				say(rcpt)
			case strings.HasPrefix(line, "DATA"):
				say("354 adelante")
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
				}
				say("250 aceptado")
			default:
				say("250 bien")
			}
		}
	}()
}

func TestSoloElRechazoDeLaDireccionEsDefinitivo(t *testing.T) {
	for reply, final := range map[string]bool{"550 5.1.1 no existe": true, "550 5.7.1 relé no permitido": false, "450 4.2.0 más tarde": false} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		servidorQueContesta(t, ln, reply)
		err = notify.MailConfig{Addr: ln.Addr().String(), From: "j@ejemplo.test"}.SMTPSender()("ana@ejemplo.test", "a", "b", "", "")
		ln.Close()
		if err == nil || errors.Is(err, notify.ErrRechazada) != final {
			t.Errorf("%s: %v", reply, err)
		}
	}
}

// En el puerto de TLS implícito la conexión va cifrada desde el saludo.
func TestTLSDesdeElPrincipio(t *testing.T) {
	cert, raices := certDePrueba(t)
	notify.RaicesTLSForTest(t, raices)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	notify.PuertoTLSForTest(t, port)
	servidorQueContesta(t, ln, "250 bien")
	if err := (notify.MailConfig{Addr: ln.Addr().String(), From: "j@ejemplo.test"}).SMTPSender()("ana@ejemplo.test", "a", "b", "", ""); err != nil {
		t.Fatal(err)
	}
}
