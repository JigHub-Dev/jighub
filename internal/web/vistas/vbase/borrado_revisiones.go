package vbase

// PurgeButton es lo que se le ofrece para eliminar un texto de revisión a quien puede.
type PurgeButton struct {
	Second  bool          // el texto es de otra persona
	Pending *PendingPurge // ya pedida
}

func (b PurgeButton) Label(own, asked string) string {
	if b.Second {
		return asked
	}
	return own
}
