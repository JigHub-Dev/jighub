.PHONY: probar compilar resumen

probar:
	go test ./...

compilar:
	go build -o bin/muestra ./cmd/muestra

resumen:
	python3 scripts/resumen.py datos/ventas.csv
