BIN := bin/mockllm
PKGS := ./...
GO ?= go

.PHONY: help build run test test-race vet fmt tidy smoke docker up down clean

help:
	@echo "build      - build the mockllm binary into bin/"
	@echo "run        - build and start the server with the default config"
	@echo "test       - run unit and integration tests"
	@echo "test-race  - run tests with the race detector"
	@echo "vet        - run go vet"
	@echo "fmt        - format all sources"
	@echo "tidy       - go mod tidy"
	@echo "smoke      - build and run scripts/dev-smoke.sh (end-to-end)"
	@echo "docker     - build the Docker image"
	@echo "up / down  - docker compose up/down (postgres deployment)"
	@echo "clean      - remove build artifacts and local data"

build:
	$(GO) build -o $(BIN) ./cmd/mockllm

run: build
	$(BIN) serve

test:
	$(GO) test $(PKGS)

test-race:
	$(GO) test -race $(PKGS)

vet:
	$(GO) vet $(PKGS)

fmt:
	gofmt -w .

tidy:
	$(GO) mod tidy

smoke: build
	./scripts/dev-smoke.sh

docker:
	docker build --build-arg VERSION=$$(git describe --tags --always --dirty 2>/dev/null || echo docker) -t mockllm:latest .

up:
	docker compose up --build -d

down:
	docker compose down

clean:
	rm -rf bin data *.db
