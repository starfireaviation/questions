VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
TEST_DATABASE_URL ?= postgres://postgres:postgres@localhost:5432/questions_test?sslmode=disable

.PHONY: run test test-db vet lint build image clean

## run: serve on http://localhost:8080 (admin API on 8081) with the starter
## questions in memory; set DATABASE_URL to keep changes
run:
	LOG_FORMAT=text LOG_LEVEL=debug go run -ldflags "-X main.version=$(VERSION)" ./cmd/questions

## test: unit tests; the PostgreSQL ones are skipped
test:
	go test -race ./...

## test-db: every test, using the empty database in TEST_DATABASE_URL
test-db:
	TEST_DATABASE_URL=$(TEST_DATABASE_URL) go test -race -count=1 ./...

vet:
	go vet ./...

## lint: the same checks CI runs
lint: vet
	go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/questions ./cmd/questions

## image: build the container image for this machine's platform
image:
	docker build --build-arg VERSION=$(VERSION) -t questions:$(VERSION) .

clean:
	rm -rf bin
