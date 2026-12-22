package jigd

// Runners de P16 (diseño en docs/diseno/P16-JIGHUB.md).

// Untested es por qué hay cambios que nadie está probando (`verify_status.untested`).
type Untested struct {
	SinceMs int64  `json:"since_ms"`
	Reason  string `json:"reason"` // no_runner | no_matching_runner | server_exec_off
}
