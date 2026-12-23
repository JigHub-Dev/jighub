package vbase

// ChangedCoverage es la cobertura de las líneas que un @N añade.
type ChangedCoverage struct {
	Covered, Total int64
	Gaps           []ChangedGap
	Partial        bool // había más archivos de los que se miran
}

// ChangedGap son las líneas nuevas de un archivo que ningún informe cubrió.
type ChangedGap struct {
	Path  string
	Line  int // la primera
	Lines string
}
