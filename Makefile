GO ?= go

.PHONY: run test vet fmt check build build-all

# Run the whole package, not just main.go: app.go, view.go, and the
# platform-specific renderer files are part of the program.
run:
	$(GO) tool mygo dev

test:
	CGO_ENABLED=0 $(GO) test ./...

vet:
	$(GO) vet ./...
	$(GO) tool mygo vet .

fmt:
	gofmt -w *.go

# Everything a change must pass before shipping. Builds, rather than only
# parses, every desktop target so a symbol missing behind a build tag fails
# here instead of in the release build.
check:
	$(GO) mod download
	@test -z "$$(gofmt -l *.go)" || \
		(echo "gofmt needed: run 'make fmt'"; exit 1)
	CGO_ENABLED=0 $(GO) test ./...
	CGO_ENABLED=0 $(GO) build -o /dev/null -tags mygo_noinspector ./...
	$(GO) vet ./...
	$(GO) tool mygo vet .
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -o /dev/null ./...
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 $(GO) build -o /dev/null ./...
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 $(GO) build -o /dev/null ./...
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build -o /dev/null ./...
	CGO_ENABLED=0 GOOS=js GOARCH=wasm $(GO) build -o /dev/null ./...

build:
	$(GO) tool mygo build

build-all:
	$(GO) tool mygo build -platform darwin/universal,windows/amd64,linux/amd64 -skip-dmg -skip-installer
