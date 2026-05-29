.PHONY: build test test-integration lint tidy generate collector

build:
	go build ./...

test:
	go test ./... -race -count=1

test-integration:
	go test ./... -tags integration -race -count=1

lint:
	golangci-lint run ./...

generate:
	go generate ./...

tidy:
	go mod tidy

collector:
	ocb --config cmd/otelcol-exec/builder-config.yaml
