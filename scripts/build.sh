#!/bin/sh
# Builds macwho for every supported system into dist/.
set -eu
version=${1:-dev}
rm -rf dist
mkdir dist
for target in linux/amd64 linux/arm64 linux/arm linux/mips linux/mipsle darwin/amd64 darwin/arm64 windows/amd64; do
    os=${target%/*}
    arch=${target#*/}
    name="macwho-$os-$arch"
    [ "$arch" = arm ] && name="macwho-$os-armv7"
    [ "$os" = windows ] && name="$name.exe"
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOARM=7 GOMIPS=softfloat \
        go build -trimpath -ldflags "-s -w -X main.version=$version" -o "dist/$name" ./cmd/macwho
done
(cd dist && sha256sum macwho-* > SHA256SUMS)
