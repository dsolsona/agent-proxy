.PHONY: build test check fmt smoke

build:
	go build -o bin/agent-proxy ./cmd/agent-proxy

fmt:
	gofmt -w cmd internal

test:
	go test -race -timeout 45s ./...

check: build test
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }
	go vet ./...
	bin/agent-proxy check -config examples/local.yaml

# Run against a separate instance serving examples/local.yaml.
smoke:
	@test "$$(curl -qsS --max-time 10 --noproxy '' -x http://127.0.0.1:3128 -o /dev/null -w '%{http_code}' http://denied.invalid)" = 403
	curl -qfsS --max-time 15 --noproxy '' -x http://127.0.0.1:3128 -o /dev/null https://example.com/
