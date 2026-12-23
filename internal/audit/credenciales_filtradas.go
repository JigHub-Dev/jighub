package audit

// Secretos de jighub a la vista (internal/tokens/filtrado.go).

// CredentialRevokedByHolder: alguien presentó un secreto de jighub y quedó anulado. Una línea por persona que responde por él.
const CredentialRevokedByHolder = "credential.revoked_by_holder"

// Secretos vistos escritos en jighub (internal/tokens/hallados.go).
const (
	// CredentialExposed: el secreto de una credencial que vale se vio escrito. Una línea por persona que responde por él.
	CredentialExposed = "credential.found_exposed"
	// CredentialRevokedExposed: quien responde por ella la anuló desde el hallazgo.
	CredentialRevokedExposed = "credential.revoked_after_exposure"
)
