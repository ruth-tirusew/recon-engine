.PHONY: db-up db-down migrate backend frontend dev dev-up dev-down dev-status test recon-batch

recon-batch:
	@test -n "$(BATCH)" || (echo "usage: make recon-batch BATCH=<uuid>" && exit 1)
	cd backend && go run ./cmd/recon-batch $(BATCH)

db-up:
	docker compose up -d postgres

db-down:
	docker compose down

migrate:
	cd backend && go run ./cmd/migrate

backend:
	cd backend && go run ./cmd/server

frontend:
	cd frontend && npm run dev

dev: db-up
	@echo "Run 'make dev-up' to start postgres + backend + frontend (survives IDE sessions)"
	@echo "Or run 'make migrate' then 'make backend' and 'make frontend' in separate terminals"

dev-up:
	@bash scripts/dev-up.sh

dev-down:
	@bash scripts/dev-down.sh

dev-status:
	@bash scripts/dev-status.sh

test:
	cd backend && go test ./...
