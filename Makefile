-include .env

APP_NAME ?= app
DATABASE_PATH ?= app.db

# The local test network, in Docker. Docker Desktop's command isn't always on the PATH. The project name and ports are
# different in each checkout, so that networks don't collide. The ports are the same as from hashPort in
# atprototest/network.go.
testnet_project = app-testnet-$$(printf '%s' "$$PWD/testnet" | cksum | awk '{ print $$1 }')
testnet_port = $$(printf '%s' "$$PWD/$(1)" | cksum | awk '{ print 20000 + $$1 % 10000 }')
TESTNET_COMPOSE = PATH="$$PATH:$$HOME/.docker/bin" \
	COMPOSE_PROJECT_NAME="$(testnet_project)" \
	TESTNET_HTTP_PORT="$(call testnet_port,testnet-http)" \
	TESTNET_HTTPS_PORT="$(call testnet_port,testnet-https)" \
	docker compose

.PHONY: benchmark
benchmark: testnet-up
	go test -tags sqlite_fts5,sqlite_math_functions -bench . ./...

.PHONY: build-docker
build-docker:
	docker build --platform linux/arm64 -t $(APP_NAME) .

.PHONY: clean-all
clean-all:
	rm -f $(DATABASE_PATH) $(DATABASE_PATH)-wal $(DATABASE_PATH)-shm

.PHONY: cover
cover:
	go tool cover -html cover.out

.PHONY: deps
deps:
	curl -Lf -o public/scripts/datastar.js https://cdn.jsdelivr.net/gh/starfederation/datastar@1.0.3/bundles/datastar.js

.PHONY: fmt
fmt:
	goimports -w -local `head -n 1 go.mod | sed 's/^module //'` .

.PHONY: lint
lint:
	golangci-lint run

tailwindcss:
	curl -sfL -o tailwindcss https://github.com/tailwindlabs/tailwindcss/releases/latest/download/tailwindcss-macos-arm64
	chmod a+x tailwindcss

.PHONY: test
test: testnet-up
	go test -tags sqlite_fts5,sqlite_math_functions -coverprofile cover.out -shuffle on ./...

# Print where the test network listens, whether or not it's running.
.PHONY: testnet-addresses
testnet-addresses:
	@echo "Project:        $(testnet_project)"
	@echo "PDS:            https://pds.localhost, at 127.0.0.1:$(call testnet_port,testnet-https)"
	@echo "PLC:            http://127.0.0.1:$(call testnet_port,testnet-http)"
	@echo "CA certificate: http://127.0.0.1:$(call testnet_port,testnet-http)/root.crt"

# Stop the test network. All its data goes with it.
.PHONY: testnet-down
testnet-down:
	$(TESTNET_COMPOSE) down --volumes

# Start the test network if it isn't running, and return when it takes requests.
.PHONY: testnet-up
testnet-up:
	$(TESTNET_COMPOSE) up --build --detach --wait --wait-timeout 300

.PHONY: watch
watch: tailwindcss
	go tool redo
