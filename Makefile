GO ?= go
.PHONY: fmt test vet build check
fmt:
	$(GO) fmt ./...
test:
	$(GO) test ./...
vet:
	$(GO) vet ./...
build:
	$(GO) build ./cmd/infraops
check: fmt test vet build
