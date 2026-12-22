package audit

// Máquinas conectadas (flujo de dispositivo, RFC 8628) y runners. Nunca llevan códigos ni tokens: la sesión, el runner, la
// máquina como ella se presentó y la huella de su clave.
const (
	DeviceApproved = "device.approved"
	DeviceDenied   = "device.denied"
	DeviceRevoked  = "device.revoked"
	DeviceReuse    = "device.reuse_detected" // un token de refresco usado otra vez: se revoca la sesión de la máquina
	DeviceRejected = "device.rejected"       // una petición con la clave equivocada o con un código que no es suyo

	RunnerRegistered     = "runner.registered"
	RunnerProjectAdded   = "runner.project_added"
	RunnerProjectRemoved = "runner.project_removed"
	RunnerRevoked        = "runner.revoked"
)
