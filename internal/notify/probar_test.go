package notify_test

import (
	"testing"

	"jighub/internal/notify"
)

func TestProbarNoMandaNada(t *testing.T) {
	addr, recibido := smtpFalso(t, false)
	cifrado, err := notify.MailConfig{Addr: addr, From: "jighub <j@ejemplo.test>"}.Probar()
	if err != nil || cifrado {
		t.Fatalf("el falso contesta y no cifra: %v, cifrado %v", err, cifrado)
	}
	select {
	case msg := <-recibido:
		t.Fatalf("no debía mandar nada:\n%s", msg)
	default:
	}
}

func TestProbarConCuentaQueElServidorNoAdmite(t *testing.T) {
	addr, _ := smtpFalso(t, false)
	if _, err := (notify.MailConfig{Addr: addr, From: "j@ejemplo.test", User: "ana", Pass: "secreta"}).Probar(); err == nil {
		t.Fatal("sin AUTH anunciado, la cuenta no vale")
	}
}
