package accounts_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

func TestVencimientosDeLaConexionSSO(t *testing.T) {
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	ts := func(d int) pgtype.Timestamptz { return pgtype.Timestamptz{Time: now.AddDate(0, 0, d), Valid: true} }

	oidc := accounts.SSOExpiries(store.SsoConnection{Protocol: "oidc", ClientSecretExpires: ts(10)}, now)
	if len(oidc) != 1 || !oidc[0].Soon || oidc[0].Expired || !strings.Contains(oidc[0].Text(), "01/01/2027") {
		t.Fatalf("secreto: %+v", oidc)
	}
	saml := accounts.SSOExpiries(store.SsoConnection{Protocol: "saml", SamlIdpCertExpires: ts(400), SamlSpCertExpires: ts(-1), ClientSecretExpires: ts(1)}, now)
	if len(saml) != 2 || saml[0].Kind != accounts.SSOExpiresSPCert || !saml[0].Expired || saml[1].Soon {
		t.Fatalf("saml: %+v", saml)
	}
	if _, err := accounts.ParseSecretExpiry("31/12/2026", now); err == nil {
		t.Fatal("aceptó un formato que no es")
	}
	if v, err := accounts.ParseSecretExpiry("", now); err != nil || v.Valid {
		t.Fatalf("vacía: %v %v", v, err)
	}
}
