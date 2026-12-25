#!/bin/sh
# Builds a signed apt repository from a folder of .deb files.
# Usage: apt-repo.sh <deb folder> <output folder>
# Signs with the secret key in gpg's keyring and publishes its public half.
set -eu
debs=$1
out=$2
architectures="amd64 arm64 armhf mips mipsel"

mkdir -p "$out/pool"
cp "$debs"/*.deb "$out/pool/"
cd "$out"
for arch in $architectures; do
    dir="dists/stable/main/binary-$arch"
    mkdir -p "$dir"
    apt-ftparchive --arch "$arch" packages pool >"$dir/Packages"
    gzip -9 -n -c "$dir/Packages" >"$dir/Packages.gz"
done

release=$(mktemp)
apt-ftparchive \
    -o APT::FTPArchive::Release::Origin=macwho \
    -o APT::FTPArchive::Release::Suite=stable \
    -o APT::FTPArchive::Release::Codename=stable \
    -o APT::FTPArchive::Release::Components=main \
    -o "APT::FTPArchive::Release::Architectures=$architectures" \
    release dists/stable >"$release"
mv "$release" dists/stable/Release
chmod 644 dists/stable/Release

gpg --batch --yes --clearsign -o dists/stable/InRelease dists/stable/Release
gpg --batch --yes --armor --detach-sign -o dists/stable/Release.gpg dists/stable/Release
gpg --batch --yes -o macwho.gpg --export
