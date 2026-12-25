#!/bin/sh
# Adds the apt repository to the web page, built from the latest release.
# Usage: publish-apt.sh <output folder>
# APT_SIGNING_KEY holds the secret key; without it, nothing is published.
# Needs gh, with GH_TOKEN and GH_REPO set.
set -eu
out=$1
if [ -z "${APT_SIGNING_KEY:-}" ]; then
    echo "APT_SIGNING_KEY is not set: not publishing the apt repository"
    exit 0
fi

# GitHub's runners don't come with apt-ftparchive.
if ! command -v apt-ftparchive >/dev/null; then
    sudo=""
    [ "$(id -u)" = 0 ] || sudo=sudo
    $sudo apt-get update >/dev/null
    $sudo apt-get install -y apt-utils >/dev/null
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export GNUPGHOME="$work/gpg"
mkdir -m 700 "$GNUPGHOME" "$work/debs"
printf '%s\n' "$APT_SIGNING_KEY" | gpg --batch --quiet --import

gh release download --pattern '*.deb' --dir "$work/debs"
sh "$(dirname "$0")/apt-repo.sh" "$work/debs" "$out"
