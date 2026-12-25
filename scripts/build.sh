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
# Debian packages, so "apt install ./macwho_<arch>.deb" works. The names have
# no version, so the "latest release" download link never changes.
deb_version=${version#v}
case $deb_version in [0-9]*) ;; *) deb_version=0~$deb_version ;; esac
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
for pair in amd64:amd64 arm64:arm64 armv7:armhf mips:mips mipsle:mipsel; do
    built=${pair%:*}
    arch=${pair#*:}
    root="$work/$arch"
    install -d -m 755 "$root/DEBIAN" "$root/usr/bin" "$root/usr/share/doc/macwho"
    install -m 755 "dist/macwho-linux-$built" "$root/usr/bin/macwho"
    install -m 644 LICENSE "$root/usr/share/doc/macwho/copyright"
    # In KiB; apt shows it as the disk space needed.
    size=$(du -k --apparent-size "$root/usr" | tail -1 | cut -f1)
    cat >"$root/DEBIAN/control" <<CONTROL
Package: macwho
Version: $deb_version
Architecture: $arch
Installed-Size: $size
Maintainer: Parvez <126749+parvez@users.noreply.github.com>
Section: net
Priority: optional
Homepage: https://github.com/parvez/macwho
Description: find which company made a network device from its MAC address
 Keeps a local copy of IEEE's vendor list and checks for a newer one once a day.
CONTROL
    chmod 755 "$root"
    dpkg-deb --root-owner-group --build "$root" "dist/macwho_$arch.deb" >/dev/null
done
(cd dist && sha256sum macwho[-_]* > SHA256SUMS)
