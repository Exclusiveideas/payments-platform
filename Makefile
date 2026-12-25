TEST_DATABASE_URL ?= postgres://postgres:postgres@127.0.0.1:5432/postgres

.PHONY: build test crash lint

build:
	go build -o bin/ ./cmd/...

test:
	TEST_DATABASE_URL=$(TEST_DATABASE_URL) go test -race ./...

crash: build
	./bin/crashtest -orders 5000

lint:
	golangci-lint run
