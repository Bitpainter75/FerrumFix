# FerrumFix: Download-Manager als Plugin für FerrumNix.
VERSION ?= $(shell cat VERSION 2>/dev/null || echo 0.1.0)

.PHONY: build test vet image backup

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/ferrumfix .

test:
	go test -race ./...

vet:
	go vet ./...

# Abbild lokal bauen (docker oder podman).
image:
	$(shell command -v docker || command -v podman) build --build-arg VERSION=$(VERSION) -t ghcr.io/bitpainter75/ferrumfix:$(VERSION) .

# Sichern über das Skript im privaten Repository FerrumBuild.
backup:
	../FerrumBuild/FerrumTix/ci/backup-repos.sh
