# The gate is every check a change must pass before it is committed.
# Nothing here reaches the network.
export GOPROXY := off
export GOTOOLCHAIN := local

.PHONY: gate build

gate:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt: these files need formatting:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	go vet ./...
	go test -race -count=1 ./...
	go build ./...
	$(MAKE) build

build:
	CGO_ENABLED=0 go build -trimpath -o bin/reliance ./cmd/reliance
