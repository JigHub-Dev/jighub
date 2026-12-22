package obs_test

import (
	"bytes"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/obs"
)

func TestTheLogNeverCarriesSecretsFromAddresses(t *testing.T) {
	const secret = "Zm9vYmFy-c2VjcmV0_bm8"
	u, err := url.Parse("https://jighub.example/recuperar?t=" + secret)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "text"} {
		var out bytes.Buffer
		log := obs.NewLogger(format, &out)
		log.Info("http", "ruta", "/invitacion/"+secret)
		log.Info("http", "ruta", "/invitacion/"+secret+"/aceptar")
		log.Info("http", "ruta", "//invitacion//"+secret)
		log.Error("fallo en /invitacion/"+secret, "error", errors.New(`Get "https://jighub.example/avisos/baja?t=`+secret+`": corte`))
		log.Info("vuelta", "a", "/entrar?volver=%2Finvitacion%2F"+secret)
		for _, before := range []string{" ", "%20", "%2520", "./", "../", "%2e%2F", " /./"} {
			log.Info("http", "ruta", "/invitacion/"+before+secret)
		}
		log.Info("vuelta", "a", "/legal/aceptar?volver="+url.QueryEscape("/ajustes/avisos/confirmar?t="+secret))
		log.Info("sso", "a", "/sso/x/entrar?clave="+secret+"&invitacion="+secret)
		log.Info("retorno", "a", "/entrar/google/retorno?code=4%2F"+secret+"&state="+secret)
		log.Warn("502", "uri", "/.jighub/entrar?a=%2F&pase="+secret+"."+secret)
		log.With("enlace", u).WithGroup("g").Info("url", slog.Group("h", "u", u), "lista", []string{u.String()})
		if strings.Contains(out.String(), secret) {
			t.Errorf("%s: el registro lleva el secreto:\n%s", format, out.String())
		}
		for _, keep := range []string{"/invitacion/***/aceptar", "/avisos/baja?t=***", "clave=***", "pase=***", "corte"} {
			if !strings.Contains(out.String(), keep) {
				t.Errorf("%s: falta %q:\n%s", format, keep, out.String())
			}
		}
	}
}

func TestRedactLeavesOrdinaryAddressesAlone(t *testing.T) {
	for _, s := range []string{
		"/orgs/equipo/invitaciones/7/revocar", "/registro/invitacion", "/equipo/jig/tronco?agente=ana&tema=oscuro",
		"/entrar?volver=%2Fproyectos", "t=1700000000,v1=abc", "no hay invitación",
	} {
		if got := obs.Redact(s); got != s {
			t.Errorf("%q quedó %q", s, got)
		}
	}
}
