.PHONY: build install cross pi pi32 chromebook windows test vet fmt

build:
	go build -o bin/fox .

# Installs to $(go env GOPATH)/bin, i.e. ~/go/bin, which is already on PATH.
install:
	go install .

# Builds for other machines, into bin/. Pure Go with cgo off, so a binary
# needs nothing on the target except gh. -trimpath keeps local paths out of
# the binary.
CROSS := CGO_ENABLED=0 go build -trimpath -ldflags='-s -w'

cross: pi pi32 chromebook windows

# Raspberry Pi running Ubuntu: 64-bit images (arm64); pi32 for 32-bit armhf.
pi:
	GOOS=linux GOARCH=arm64 $(CROSS) -o bin/fox-linux-arm64 .

pi32:
	GOOS=linux GOARCH=arm GOARM=7 $(CROSS) -o bin/fox-linux-armv7 .

# Chromebook: runs in the Linux development environment (Crostini), which is
# Intel/AMD (amd64) or ARM (arm64) depending on the Chromebook.
chromebook:
	GOOS=linux GOARCH=amd64 $(CROSS) -o bin/fox-linux-amd64 .
	GOOS=linux GOARCH=arm64 $(CROSS) -o bin/fox-linux-arm64 .

windows:
	GOOS=windows GOARCH=amd64 $(CROSS) -o bin/fox-windows-amd64.exe .
	GOOS=windows GOARCH=arm64 $(CROSS) -o bin/fox-windows-arm64.exe .

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .
