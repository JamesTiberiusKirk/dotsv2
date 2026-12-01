# Go tools living in this repo (each its own module dir).
GO_DIRS := dots-link archangel

.PHONY: install install-archangel install-duo build test vet fmt

# Install onto $PATH via the Go toolchain (-> $GOBIN or ~/go/bin).
# dots-link only. archangel, the host daemon, is install-archangel (install.sh
# runs both on every Linux host).
install:
	cd dots-link && go install .

install-archangel:
	cd archangel && go install .

# old name for install-archangel, kept so muscle memory and old instructions still work
install-duo: install-archangel

build:
	for d in $(GO_DIRS); do (cd $$d && go build -o $$d .); done

test:
	for d in $(GO_DIRS); do (cd $$d && go test ./...); done

vet:
	for d in $(GO_DIRS); do (cd $$d && go vet ./...); done

fmt:
	for d in $(GO_DIRS); do (cd $$d && gofmt -w .); done
