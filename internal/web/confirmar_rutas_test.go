package web

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// confirmarEn es la lista cerrada de dónde se pide «Confirma que eres tú» (docs/CUENTAS-Y-PERMISOS.md). Por defecto no se
// pide: una línea nueva tiene que decir cuál de los motivos cumple.
var confirmarEn = func() map[string]string {
	out := map[string]string{}
	for why, handlers := range map[string]string{
		"cambia cómo entras a la cuenta": "passkeyBegin passkeyFinish passkeyRemove secureAccount identityRemove socialLink ssoComplete " +
			"sessionsRevokeOthers dosPasosBegin dosPasosConfirm dosPasosRegenerate dosPasosDisable avisosSave closeAccountPost",
		"crea o renueva una credencial": "tokenCreate tokenRotate agentTokenCreate agentTokenRotate orgScimTokenCreate " +
			"oauthAppCreate orgAppCreate oauthAppRotate oauthAuthorize oauthDecide deviceApprove ciCreate ciState ciConfirm " +
			// El alta de agentes en lote crea sus tokens y «configurar varios» los renueva.
			"agentBatchRun agentsBulkRun",
		"no tiene vuelta atrás": "versionDelete oldTitleDelete propTitleDelete trashPurge reviewTextDelete batchSummaryDelete " +
			"adminQuarantinePurge adminRestoredDelete orgDeletePost transferPost transferAsk transferIncomingPost orgMemberAdd orgMemberRole orgMemberRemove " +
			"agentTransferAsk agentTransferAccept orgTokenAccessCut orgTokenAccessCutAll",
		"SSO": "ssoSave ssoActivate ssoDeactivate ssoDelete ssoRequire ssoRotateEntry ssoDomainAdd ssoDomainVerify ssoDomainRemove " +
			"samlSave samlKeyPrepare samlKeyActivate samlKeyDiscard ssoGroupAdd ssoGroupsAttr ssoGroupRemove",
		"hace administrador o cambia su correo": "adminSetAdmin adminSetEmail",
		// Aprobar, dejar de exigir la aprobación o subir el tope abren lo que una credencial alcanza; un cargo abre pantallas.
		"da acceso o amplía lo que alguien puede en una organización": "orgTokenAccessApprove orgTokenApprovalSet orgAgentCeilingSet orgDutiesSave " +
			// Las redes: quitar o ampliar la lista deja usar lo de la organización desde donde antes no, y cambiarla puede dejar fuera al resto.
			"orgNetworksSave adminNetworksRemove " +
			// Devolver a quien se quitó, copiar roles y equipos de otra organización y abrir la lectura pública dan acceso.
			"orgMemberRestore orgConfigApply adminPublicReads",
		// Más de lo que pide la regla de docs/DECISIONES.md (2026-12-23): se conservan hasta que lo decida el dueño.
		"cambia la seguridad de una organización o de la instalación": "sessionLimitSave mailDomainSave adminSetSignupRules",
		"saca de golpe los datos de una organización":                 "orgExportDownload",
		"quita a muchos miembros de una vez":                          "orgMembersBulk",
	} {
		for _, h := range strings.Fields(handlers) {
			out[h] = why
		}
	}
	return out
}()

// Recorre las rutas y los manejadores del paquete: cada s.fresh(…) cuenta por lo que envuelve y cada llamada a la puerta,
// por la función que la hace.
func TestSoloSePideConfirmarDondeDiceLaLista(t *testing.T) {
	gates := map[string]bool{"requireConfirmed": true, "confirmedFor": true, "askConfirm": true, "askConfirmThen": true, "ciConfirmed": true}
	// La puerta misma y el atajo de CI: quien cuenta es quien las llama.
	plumbing := map[string]bool{"ciConfirmed": true}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("sin código que mirar: %v", err)
	}
	seen := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_templ.go") || name == "confirmar.go" {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || plumbing[fn.Name.Name] {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				at := ""
				switch {
				case sel.Sel.Name == "fresh" && len(call.Args) == 1:
					at = "?"
					if wrapped, ok := call.Args[0].(*ast.SelectorExpr); ok {
						at = wrapped.Sel.Name
					}
				case gates[sel.Sel.Name]:
					at = fn.Name.Name
				case sel.Sel.Name == "Confirmed": // preguntarlo a mano es otra forma de pedirlo
					if auth, ok := sel.X.(*ast.SelectorExpr); ok && auth.Sel.Name == "auth" {
						at = fn.Name.Name
					}
				}
				if at == "" {
					return true
				}
				if confirmarEn[at] == "" {
					t.Errorf("%s: pide confirmar en %s, que no está en la lista. Por defecto no se pide.", fset.Position(call.Pos()), at)
				}
				seen[at] = true
				return true
			})
		}
	}
	for h, why := range confirmarEn {
		if !seen[h] {
			t.Errorf("%s (%s) está en la lista y ya no pide confirmar", h, why)
		}
	}
}
