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

# The revision stamp comes from the source of this module (scripts/revision.sh),
# not from what the toolchain would record, and it is taken before the build
# writes its output.
build:
	CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags "-X main.revision=$$(sh scripts/revision.sh)" -o bin/reliance ./cmd/reliance
	CGO_ENABLED=0 go build -buildvcs=false -trimpath -o bin/reliance-mcp ./cmd/reliance-mcp
	CGO_ENABLED=0 go build -buildvcs=false -trimpath -o bin/reliance-demo ./cmd/reliance-demo
