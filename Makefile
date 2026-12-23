# jighub: tareas de desarrollo. Todo corre en local; no usa Git (el código vive en jig).
SHELL := /bin/bash
export PATH := $(HOME)/go/bin:/opt/homebrew/bin:$(PATH)
export GOFLAGS := -trimpath

PG_URL   ?= postgres://jighub:jighub_dev@127.0.0.1:5432
DEV_DB   ?= $(PG_URL)/jighub_dev?sslmode=disable
TEST_DB  ?= $(PG_URL)/jighub_test?sslmode=disable

.PHONY: help dev build gen check test e2e db enlace up down

help:
	@echo "make dev     corre jighub en local (http://localhost:8080) contra el jigd de ~/.jig"
	@echo "make build   compila el binario en bin/jighub"
	@echo "make gen     genera lo que no está en el tronco (templ, sqlc, CSS y JS)"
	@echo "make check   compila y pasa go vet (lo que corre jig como check)"
	@echo "make test    la batería completa (scripts/jig/bateria.sh; en la copia pública, go test con la base jighub_test)"
	@echo "make db      crea el rol y las bases jighub_dev y jighub_test en el PostgreSQL local"
	@echo "make enlace  emite un enlace de recuperación de un solo uso para el dueño"
	@echo "make up      deploy/instalar.sh: todo en contenedores (ver docs/DESPLIEGUE.md)"

dev: gen
	JIGHUB_DATABASE_URL='$(DEV_DB)' JIGHUB_DEV=1 go run ./cmd/jighub

build: gen
	go build -o bin/jighub ./cmd/jighub

gen:
	bash scripts/generar.sh

check: gen
	go build -p 3 ./... && go vet -p 3 ./...

# La copia pública no lleva scripts/jig: allí solo hay go test.
test:
	@if [ -f scripts/jig/bateria.sh ]; then bash scripts/jig/bateria.sh; else $(MAKE) gen && JIGHUB_TEST_DATABASE_URL='$(TEST_DB)' go test -p 3 -count=1 ./...; fi

# Recorrido completo (docs/PRUEBAS-E2E.md): usa ~/.jig/bin/jigd o JIGHUB_E2E_JIGD (con `jig` junto a él, o JIGHUB_E2E_JIG).
e2e: gen
	JIGHUB_TEST_DATABASE_URL='$(TEST_DB)' go test -p 1 -count=1 -v ./internal/e2e/

db:
	psql -h 127.0.0.1 -d postgres -tc "select 1 from pg_roles where rolname='jighub'" | grep -q 1 || psql -h 127.0.0.1 -d postgres -c "create role jighub login createdb password 'jighub_dev'"
	@# Solo desarrollo y pruebas (la prueba de arranque en nube crea su propia base). Ningún rol de producción lo lleva.
	psql -h 127.0.0.1 -d postgres -c "alter role jighub createdb"
	psql -h 127.0.0.1 -d postgres -tc "select 1 from pg_roles where rolname='jighub_test_app'" | grep -q 1 || psql -h 127.0.0.1 -d postgres -c "create role jighub_test_app nologin"
	psql -h 127.0.0.1 -d postgres -c "grant jighub_test_app to jighub"
	psql -h 127.0.0.1 -d postgres -tc "select 1 from pg_database where datname='jighub_dev'" | grep -q 1 || psql -h 127.0.0.1 -d postgres -c "create database jighub_dev owner jighub"
	psql -h 127.0.0.1 -d postgres -tc "select 1 from pg_database where datname='jighub_test'" | grep -q 1 || psql -h 127.0.0.1 -d postgres -c "create database jighub_test owner jighub"

enlace: gen
	JIGHUB_DATABASE_URL='$(DEV_DB)' go run ./cmd/jighub admin enlace

up:
	bash deploy/instalar.sh

down:
	docker compose down
