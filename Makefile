# broom: a pure Go terminal program, and broom-gui, a separate one that needs cgo.
#
# "make" builds the binary. "make check" is what has to pass before anything is called done:
# formatting, vet and the whole test suite.

BIN     := broom
GUIBIN  := broom-gui
PKG     := ./cmd/broom
DIST    := dist
PREFIX  ?= $(HOME)/.local
GOFILES := ./cmd ./internal

# CGO_ENABLED=0 is not decoration. With cgo on, Go prefers the system resolver for DNS and the
# binary comes out dynamically linked against libc and libresolv; "make static" checks it did not.
# -s -w throw away the symbol table and the debug information: about 30% of the size, paid for with
# less readable stack traces on a crash.
GO      := CGO_ENABLED=0 go
LDFLAGS := -s -w

# The platforms broom is built for. They all work from one machine because there is not a line of C
# in cmd/broom; broom-gui has some, so it is left out of the release.
PLATFORMS := linux/amd64 linux/arm64 windows/amd64 darwin/amd64 darwin/arm64

BUNDLE := catalog.yaml

.PHONY: all build gui run check test vet fmt fmt-check static catalog bundle bundle-check release install uninstall clean help

all: build

build: ## Build ./broom
	$(GO) build -ldflags="$(LDFLAGS)" -o $(BIN) $(PKG)

# The graphical shelf needs cgo, because the OpenGL and GLFW bindings are C. That is why it is a
# separate binary and a separate target: cmd/broom stays pure Go and keeps cross-compiling, and
# only this one wants a C toolchain and the X11 and GL development packages.
gui: ## Build ./broom-gui (needs cgo, plus the libGL and libX11 headers)
	CGO_ENABLED=1 go build -ldflags="$(LDFLAGS)" -o $(GUIBIN) ./cmd/broom-gui

run: build ## Build and open the TUI
	./$(BIN)

check: fmt-check vet test bundle-check ## Everything that has to pass: formatting, vet, tests, bundle

test: ## Run the test suite
	go test ./...

vet: ## Run go vet
	go vet ./...

fmt: ## Rewrite the badly formatted files
	gofmt -w $(GOFILES)

fmt-check: ## Fail if anything is badly formatted
	@out=$$(gofmt -l $(GOFILES)); \
	if [ -n "$$out" ]; then echo "badly formatted:"; echo "$$out"; exit 1; fi

static: build ## Check the binary carries no dynamic dependency
	@if ldd $(BIN) 2>&1 | grep -q "not a dynamic executable"; then \
		echo "$(BIN): static"; \
	else \
		echo "$(BIN): dynamically linked, CGO_ENABLED=0 did not take effect"; ldd $(BIN); exit 1; \
	fi

catalog: build ## Validate the YAML files shipped in catalog/
	./$(BIN) validate --catalog catalog

# The published catalogue is one file, because one request beats one per game. It is generated and
# committed rather than maintained by hand: catalog/ stays the single place an entry is edited, and
# bundle-check makes the copy impossible to forget.
bundle: ## Rebuild catalog.yaml from catalog/*.yaml
	@{ first=1; for f in $(wildcard catalog/*.yaml); do \
		if [ $$first -eq 0 ]; then echo "---"; fi; first=0; cat "$$f"; \
	done; } > $(BUNDLE)
	@echo "$(BUNDLE): $$(grep -c '^id:' $(BUNDLE)) game(s)"

bundle-check: ## Fail if catalog.yaml is not what catalog/*.yaml would produce
	@$(MAKE) --no-print-directory bundle BUNDLE=$(BUNDLE).check >/dev/null
	@if ! cmp -s $(BUNDLE) $(BUNDLE).check; then \
		rm -f $(BUNDLE).check; \
		echo "$(BUNDLE) is stale: run make bundle"; exit 1; \
	fi
	@rm -f $(BUNDLE).check

release: check ## Build for every platform into dist/
	@rm -rf $(DIST) && mkdir -p $(DIST)
	@for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; out=$(DIST)/$(BIN)-$$os-$$arch; \
		if [ "$$os" = "windows" ]; then out=$$out.exe; fi; \
		echo "$$os/$$arch"; \
		GOOS=$$os GOARCH=$$arch $(GO) build -ldflags="$(LDFLAGS)" -o $$out $(PKG) || exit 1; \
	done
	@ls -l $(DIST)

install: build ## Copy the binary into PREFIX/bin (default ~/.local/bin)
	@mkdir -p $(PREFIX)/bin
	install -m 0755 $(BIN) $(PREFIX)/bin/$(BIN)
	@echo "installed in $(PREFIX)/bin/$(BIN)"

uninstall: ## Remove the installed binary
	rm -f $(PREFIX)/bin/$(BIN)

clean: ## Remove the binaries and dist/
	rm -rf $(BIN) $(GUIBIN) $(DIST)

help: ## This list
	@grep -hE '^[a-z-]+:.*##' $(MAKEFILE_LIST) | sort | awk -F':.*##' '{printf "  \033[1m%-12s\033[0m %s\n", $$1, $$2}'
