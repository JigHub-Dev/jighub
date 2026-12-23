package web

import (
	"context"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
	"strings"
	"testing"
)

// Sin pasar por la red: lo que dicen las piezas de primer uso.
func TestTextosDePrimerUso(t *testing.T) {
	if got := vcuentas.SignupWith(nil); got != "passkey" {
		t.Errorf("sin proveedores: %q", got)
	}
	if got := vcuentas.SignupWith([]vbase.ProviderLink{{Label: "GitHub"}, {Label: "Google"}}); got != "passkey, GitHub o Google" {
		t.Errorf("con dos: %q", got)
	}
	for in, want := range map[string]string{"a@b.dev": "mailto:a@b.dev", "https://b.dev/ayuda": "https://b.dev/ayuda", "javascript:x@y": "", "": ""} {
		if got := vbase.ContactHref(in); got != want {
			t.Errorf("contactHref(%q) = %q", in, got)
		}
	}
	var b strings.Builder
	ctx := withSelfService(context.Background(), vbase.SelfServiceHelp{Cloud: true, Mail: true, Contact: "soporte@b.dev"})
	if err := vbase.ConfirmWithPasskey(vbase.ConfirmVM{}).Render(ctx, &b); err != nil {
		t.Fatal(err)
	}
	if out := b.String(); strings.Contains(out, "jighub admin") || !strings.Contains(out, `href="/recuperar"`) || !strings.Contains(out, "soporte@b.dev") {
		t.Errorf("en la nube: %s", out)
	}
}
