VERSION ?= 0.1.0
BINARY := visnet
PKG := ./cmd/visnet
LDFLAGS := -s -w -X main.version=$(VERSION)
DIST_ARCH := $(shell uname -m)
DIST_TARBALL := dist/$(BINARY)-$(VERSION)-darwin-$(DIST_ARCH).tar.gz

.PHONY: build test vet fmt run-demo clean dist

build:
	go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY) $(PKG)

test:
	go test ./...

vet:
	go vet ./...

fmt:
	@out="$$(gofmt -l .)"; \
	if [ -n "$$out" ]; then \
		echo "gofmt needs to be run on:"; \
		echo "$$out"; \
		exit 1; \
	fi

run-demo: build
	bin/$(BINARY) -demo

clean:
	rm -rf bin dist

dist: build
	mkdir -p dist
	tar -C bin -czf $(DIST_TARBALL) $(BINARY)
