XCADDY := v0.4.7
ACTIONLINT := v1.7.9
PUSH_REPO := dottedmag-deb/packages
PUSH_FILES := Makefile go.mod go.sum ':(glob)*.go' keygen/main.go 'tests/*.go' \
              .github/workflows/check.yml .github/workflows/publish.yml
export GOBIN := $(CURDIR)/build/bin
export PATH := $(GOBIN):$(PATH)
.PHONY: build help plan builder tool keygen lint-tools lint fmt test check push clean

build builder: export GOTOOLCHAIN := local

build: tool
	@build/bin/publisher build

help:
	@echo 'plan     Compare upstream versions with GitHub Releases (GH_TOKEN, GITHUB_REPOSITORY)'
	@echo 'builder  Install xcaddy for Caddy builds only'
	@echo 'build    Build the packages selected by make plan for their supported architectures'
	@echo 'tool     Compile the publishing helper'
	@echo 'keygen   Generate an RSA-4096 APT_SIGNING_KEY on stdout'
	@echo 'lint-tools  Install actionlint with Go'
	@echo 'lint     Check Go code and workflows'
	@echo 'fmt      Format Go code'
	@echo 'test     Exercise planning, build, signing and APT with local fixtures'
	@echo 'check    Run lint and tests'
	@echo 'push     Push committed workflow files and Go code to $(PUSH_REPO)'
	@echo 'clean    Remove disposable build files'

tool: build/bin/publisher

build/bin/publisher: $(wildcard *.go) go.mod go.sum
	@go build -o $@ .

plan: tool
	@build/bin/publisher plan

builder:
	go install github.com/caddyserver/xcaddy/cmd/xcaddy@$(XCADDY)

keygen:
	@go run ./keygen

lint-tools:
	go install github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT)

lint:
	go vet ./...
	@files=$$(gofmt -l .) && { test -z "$$files" || { echo "$$files"; exit 1; }; }
	actionlint .github/workflows/*.yml

fmt:
	go fmt ./...

test:
	go test -count=1 ./...

check: lint test

push:
	@set -eu; \
	tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	git archive -o "$$tmp/source.tar" HEAD -- $(PUSH_FILES); \
	git clone --depth=1 --no-tags "git@github.com:$(PUSH_REPO).git" "$$tmp/repo"; \
	git -C "$$tmp/repo" rm -q --ignore-unmatch -- $(PUSH_FILES); \
	tar -xf "$$tmp/source.tar" -C "$$tmp/repo"; \
	git -C "$$tmp/repo" add -- $(PUSH_FILES); \
	git -C "$$tmp/repo" diff --cached --quiet && exit 0; \
	git -C "$$tmp/repo" commit -m 'Update Debian packaging workflows'; \
	git -C "$$tmp/repo" push origin HEAD

clean:
	rm -rf build
