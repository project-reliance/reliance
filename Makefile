# The gate is every check a change must pass before it is committed.
# Nothing here reaches the network.
export GOPROXY := off
export GOTOOLCHAIN := local

.PHONY: gate build paper

gate:
	$(MAKE) paper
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

# The numbers of the paper come from its prototype. The check fails when the
# prototype no longer prints docs/paper/results.txt exactly.
paper:
	@python3 -I docs/paper/prototype.py | cmp -s - docs/paper/results.txt || { \
		echo "paper: docs/paper/prototype.py no longer prints docs/paper/results.txt"; \
		exit 1; \
	}

# The revision stamp comes from the source of this module (scripts/revision.sh),
# not from what the toolchain would record, and it is taken before the build
# writes its output.
build:
	CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags "-X main.revision=$$(sh scripts/revision.sh)" -o bin/reliance ./cmd/reliance
	CGO_ENABLED=0 go build -buildvcs=false -trimpath -o bin/reliance-mcp ./cmd/reliance-mcp
	CGO_ENABLED=0 go build -buildvcs=false -trimpath -o bin/reliance-demo ./cmd/reliance-demo
