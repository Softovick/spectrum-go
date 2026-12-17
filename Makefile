GO ?= go
BINARY := spectrum-go
GOFLAGS := -trimpath
LDFLAGS := -s -w -buildid=

.PHONY: build build-linux build-windows test fmt clean

build: build-linux

build-linux:
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $(BINARY) .

build-windows:
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 $(GO) build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $(BINARY).exe .

test:
	$(GO) test ./...

fmt:
	test -z "$$(gofmt -l .)"

clean:
	rm -f $(BINARY) $(BINARY).exe
