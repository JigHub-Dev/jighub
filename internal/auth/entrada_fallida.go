package auth

// Intentos de entrada fallidos que se le pueden atribuir a una cuenta, para su registro de seguridad
// (docs/diseno/registro-de-seguridad.md). La cuenta sale de la base a partir de algo ya comprobado —una credencial suya, o una
// identidad que el proveedor verificó y está vinculada a ella—, nunca de un correo o un nombre que escribió quien intenta
// entrar. La línea es aparte de auth.login.failed y sso.login.failed, que siguen como estaban.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/social"
	"jighub/internal/store"
)

const (
	// Por cuenta y forma de entrar se anotan como mucho failedEntryLines líneas cada failedEntryWindow. Se cuenta en
	// auth_throttle: vale entre réplicas y venga de donde venga el intento.
	failedEntryWindow = time.Hour
	failedEntryLines  = 3

	entryPasskey = "passkey"
	entrySSO     = "inicio de sesión único" // idioma: no

	failedEntryWait = 10 * time.Second
)

// providerLabel es cómo se llama en el registro a un proveedor social.
func providerLabel(provider string) string {
	switch provider {
	case social.GitHub:
		return "GitHub"
	case social.Google:
		return "Google"
	}
	return provider
}

// failedEntryReason es una frase fija: el texto de un error puede llevar datos de quien intentó entrar.
func failedEntryReason(why error) string {
	for _, c := range []struct {
		err  error
		text string
	}{
		{ErrPasskey, "la passkey no pasó la comprobación"},                            // idioma: no
		{ErrAccountDisabled, "la cuenta está desactivada"},                            // idioma: no
		{ErrSSOAsk, "la cuenta no es miembro de la organización"},                     // idioma: no
		{ErrSSODeactivated, "el directorio de la organización dio de baja la cuenta"}, // idioma: no
		{accounts.ErrOrgVetoed, "la organización vetó la cuenta"},                     // idioma: no
		{ErrSSOOwnPasskey, "la cuenta tiene passkey y se entra con ella"},             // idioma: no
		{ErrSSODomain, "el dominio del correo que dio el proveedor no se admite"},     // idioma: no
		{ErrSSONoEmail, "el proveedor no dio un correo verificado"},                   // idioma: no
		{ErrSSOEmailUnverif, "el proveedor no dio un correo verificado"},              // idioma: no
		{ErrSSOInactive, "la conexión no está activa"},                                // idioma: no
		{ErrSAMLReplay, "se volvió a presentar una respuesta del proveedor ya usada"}, // idioma: no
	} {
		if errors.Is(why, c.err) {
			return c.text
		}
	}
	return "la entrada no se completó" // idioma: no
}

// noteFailedPasskey anota que falló una entrada con una passkey de la cuenta user.
func (s *Service) noteFailedPasskey(user uuid.UUID, why error, ip string) {
	reason := failedEntryReason(why)
	s.noteLater(entryPasskey, func(ctx context.Context) error {
		return s.writeFailedEntry(ctx, user, entryPasskey, reason, ip)
	})
}

// noteFailedIdentity anota que falló una entrada con una identidad que el proveedor ya verificó, si está vinculada a una
// cuenta; si no lo está, no anota nada.
func (s *Service) noteFailedIdentity(provider, subject, method string, why error, ip string) {
	reason := failedEntryReason(why)
	s.noteLater(method, func(ctx context.Context) error {
		id, err := s.q.GetIdentity(ctx, store.GetIdentityParams{Provider: provider, Subject: subject})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		return s.writeFailedEntry(ctx, id.UserID, method, reason, ip)
	})
}

// NoteSSOReplay anota que alguien volvió a presentar una respuesta SAML ya usada, ya verificada su firma.
func (s *Service) NoteSSOReplay(conn store.SsoConnection, subject, ip string) {
	if subject != "" {
		s.noteFailedIdentity(SSOProvider(conn.ID), subject, entrySSO, ErrSAMLReplay, ip)
	}
}

// noteLater corre fuera de la petición: quien intenta entrar no espera más ni menos según exista la cuenta.
func (s *Service) noteLater(method string, fn func(context.Context) error) {
	s.notes.Add(1)
	go func() {
		defer s.notes.Done()
		ctx, cancel := context.WithTimeout(context.Background(), failedEntryWait)
		defer cancel()
		if err := fn(ctx); err != nil {
			slog.Error("no se pudo anotar en una cuenta un intento de entrada fallido", "con", method, "error", err)
		}
	}()
}

// WaitNotes espera a que se escriban los intentos fallidos pendientes (al apagar y en las pruebas).
func (s *Service) WaitNotes() { s.notes.Wait() }

func (s *Service) writeFailedEntry(ctx context.Context, user uuid.UUID, method, reason, ip string) error {
	u, err := s.q.GetUser(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	hit, err := s.q.HitThrottle(ctx, store.HitThrottleParams{Key: "entrada-fallida:" + method + ":" + u.ID.String(), WindowSeconds: failedEntryWindow.Seconds()})
	if err != nil || hit.Hits > failedEntryLines {
		return err
	}
	detail := map[string]any{"con": method, "motivo": reason}
	if hit.Hits == failedEntryLines {
		detail["aviso"] = "no se anotan más intentos así durante una hora" // idioma: no
	}
	// Sin actor: no se sabe quién fue. Sin organización: es de la persona.
	return audit.Write(ctx, s.q, audit.Event{ActorKind: "system", Action: audit.AccountLoginFailed, ResourceKind: "user", ResourceID: u.Handle,
		Result: audit.Denied, IP: ip, Detail: detail})
}
