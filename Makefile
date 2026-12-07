.PHONY: dev build test up down logs setup tidy

# Run explicitly when changing dependencies.
tidy:
	go mod tidy

dev:
	DB_PATH=./checklist.db CGO_ENABLED=1 go run ./cmd

build:
	CGO_ENABLED=1 go build -o checklist ./cmd

test:
	CGO_ENABLED=1 go test ./...

# Docker
up:
	docker compose up --build --detach --wait

down:
	docker compose down

logs:
	docker compose logs -f

setup:
	@test -e .env || cp .env.example .env
	@echo "Edit HOST_PORT in .env to customise the published port, then run: make up"
