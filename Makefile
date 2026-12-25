TEST_DATABASE_URL ?= postgres://postgres:postgres@127.0.0.1:5432/postgres

.PHONY: web build test crash lint

# The pages. Run this before build, because build packs them into the app.
web:
	cd web && npm ci && npm run build

build:
	go build -o bin/ ./cmd/...

test:
	TEST_DATABASE_URL=$(TEST_DATABASE_URL) go test -race ./...

crash: build
	./bin/crashtest -orders 5000

lint:
	golangci-lint run
