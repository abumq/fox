.PHONY: build install cross pi pi32 chromebook windows test vet fmt release release-patch release-minor release-major

build:
	go build -o bin/fox ./cmd/fox

# Installs to $(go env GOPATH)/bin, i.e. ~/go/bin, which is already on PATH.
install:
	go install ./cmd/fox

# Builds for other machines, into bin/. Pure Go with cgo off, so a binary
# needs nothing on the target except gh. -trimpath keeps local paths out of
# the binary.
CROSS := CGO_ENABLED=0 go build -trimpath -ldflags='-s -w'

cross: pi pi32 chromebook windows

# Raspberry Pi running Ubuntu: 64-bit images (arm64); pi32 for 32-bit armhf.
pi:
	GOOS=linux GOARCH=arm64 $(CROSS) -o bin/fox-linux-arm64 ./cmd/fox

pi32:
	GOOS=linux GOARCH=arm GOARM=7 $(CROSS) -o bin/fox-linux-armv7 ./cmd/fox

# Chromebook: runs in the Linux development environment (Crostini), which is
# Intel/AMD (amd64) or ARM (arm64) depending on the Chromebook.
chromebook:
	GOOS=linux GOARCH=amd64 $(CROSS) -o bin/fox-linux-amd64 ./cmd/fox
	GOOS=linux GOARCH=arm64 $(CROSS) -o bin/fox-linux-arm64 ./cmd/fox

windows:
	GOOS=windows GOARCH=amd64 $(CROSS) -o bin/fox-windows-amd64.exe ./cmd/fox
	GOOS=windows GOARCH=arm64 $(CROSS) -o bin/fox-windows-arm64.exe ./cmd/fox

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

# Tags HEAD and pushes the tag, which starts .github/workflows/release.yml:
#   make release TAG=v0.2.0
# HEAD must be a clean main that is already pushed, so the tag points at a
# commit GitHub has.
release:
	@echo "$(TAG)" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$$' || { echo "usage: make release TAG=vX.Y.Z"; exit 2; }
	@test -z "$$(git status --porcelain)" || { echo "the working tree has changes; commit them first"; exit 1; }
	@test "$$(git branch --show-current)" = main || { echo "not on main"; exit 1; }
	@git fetch -q origin main --tags
	@test "$$(git rev-parse HEAD)" = "$$(git rev-parse origin/main)" || { echo "main and origin/main differ; push or pull first"; exit 1; }
	@! git rev-parse -q --verify "refs/tags/$(TAG)" >/dev/null || { echo "tag $(TAG) already exists"; exit 1; }
	go test ./...
	git tag -a "$(TAG)" -m "fox $(TAG)"
	git push origin "$(TAG)"
	@echo "Pushed $(TAG). The release builds at https://github.com/abumq/fox/actions"

# Release the next version after the highest vX.Y.Z tag (v0.0.0 when there
# is none): make release-patch takes v0.1.1 to v0.1.2, release-minor to
# v0.2.0 and release-major to v1.0.0.
release-patch release-minor release-major:
	@git fetch -q origin --tags
	@last=$$(git tag --list 'v*' --sort=-v:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$$' | head -1); \
	set -- $$(echo "$${last:-v0.0.0}" | tr -d v | tr . ' '); major=$$1 minor=$$2 patch=$$3; \
	case $@ in \
	  release-patch) patch=$$((patch + 1)) ;; \
	  release-minor) minor=$$((minor + 1)); patch=0 ;; \
	  release-major) major=$$((major + 1)); minor=0; patch=0 ;; \
	esac; \
	next=v$$major.$$minor.$$patch; \
	echo "$${last:-no tag} -> $$next"; \
	$(MAKE) --no-print-directory release TAG=$$next
