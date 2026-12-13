.PHONY: check css browser security sbom demo icons release-binaries

# Release builds embed the tag that points at HEAD; any other build reports "dev".
VERSION ?= $(shell git describe --tags --exact-match 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/mihakralj/vyview/internal/version.Version=$(VERSION)

check: css
	go test ./...

css: icons
	npm run check:css
	npm run build:demo:css
	npm run build:charts

icons:
	npm run build:icons

browser: css
	npm run test:browser

demo: css
	go run ./cmd/vyview

release-binaries: css
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/vyview-linux-arm64 ./cmd/vyview
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/vyview-linux-amd64 ./cmd/vyview
	(cd dist && shasum -a 256 vyview-linux-arm64 vyview-linux-amd64 > SHA256SUMS)

security:
	go tool govulncheck ./...
	go tool govulncheck github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod
	npm audit --audit-level=high

sbom:
	mkdir -p dist
	go tool cyclonedx-gomod mod -json -output dist/go-sbom.json
	npx --no-install cyclonedx-npm --output-file dist/npm-sbom.json
