package mcpsrv

// Lo que una herramienta crea lo contesta diciendo cómo quitarlo: quien se equivoca no tiene que adivinar con qué. Donde
// quitarlo es de una persona, se dice también.
func undoHint(how string) string { return "\nPara deshacerlo: " + how + "." }
