.PHONY: build test check fmt smoke

build:
	go build -o bin/agent-proxy ./cmd/agent-proxy
	go build -o bin/ap ./cmd/ap

fmt:
	gofmt -w cmd internal

test:
	go test -race -timeout 45s ./...

# Prepare the Go toolchain and module cache separately. Ambient integration
# switches must never turn the offline gate into a provider or Docker test.
check: export GOPROXY := off
check: export GOTOOLCHAIN := local
check: export AP_GCLOUD_TEST :=
check: export AP_TEST_IMAGE :=
check: build test
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }
	go vet ./...
	for f in examples/*.yaml; do bin/agent-proxy check -config $$f || exit 1; done

# Run against a separate instance serving examples/local.yaml.
smoke:
	@test "$$(curl -qsS --max-time 10 --noproxy '' -x http://127.0.0.1:3128 -o /dev/null -w '%{http_code}' http://denied.invalid)" = 403
	curl -qfsS --max-time 15 --noproxy '' -x http://127.0.0.1:3128 -o /dev/null https://example.com/

.PHONY: test-cloud
test-cloud: build
	AP_GCLOUD_TEST=1 go test -count=1 -race -timeout 45s ./internal/cloud

.PHONY: test-kube
test-kube: build
	bash integration/kube.sh

.PHONY: test-postgres
test-postgres: build
	bash integration/postgres.sh

.PHONY: test-mcp
test-mcp: build
	bash integration/mcp.sh

.PHONY: test-github
test-github: build
	bash integration/github/run.sh

.PHONY: test-keyring
test-keyring:
	bash integration/keyring.sh
