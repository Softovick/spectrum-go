GO ?= go
BINARY := spectrum-go
VERSION ?= 0.1.0
GOFLAGS := -trimpath
LDFLAGS := -s -w -buildid= -X main.version=$(VERSION)

.PHONY: build build-all build-linux build-linux-arm64 build-windows test fmt clean

build: build-linux

build-all: build-linux build-linux-arm64 build-windows

build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $(BINARY) .

build-linux-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $(BINARY)-arm64 .

build-windows:
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 $(GO) build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $(BINARY).exe .

test:
	$(GO) test ./...

fmt:
	test -z "$$(gofmt -l .)"

clean:
	rm -f $(BINARY) $(BINARY)-arm64 $(BINARY).exe
