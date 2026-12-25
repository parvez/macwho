#!/bin/sh
# Installs and upgrades macwho with real apt from a repository signed by a
# throwaway key. Needs root (or sudo); meant for CI and test containers.
set -eu
sudo=""
[ "$(id -u)" = 0 ] || sudo=sudo
work=$(mktemp -d)
chmod 755 "$work"
list=/etc/apt/sources.list.d/macwho-test.list
cleanup() {
    $sudo apt-get remove -y macwho >/dev/null 2>&1 || true
    $sudo rm -f "$list"
    rm -rf "$work" dist
}
trap cleanup EXIT

export GNUPGHOME="$work/gpg"
mkdir -m 700 "$GNUPGHOME"
gpg --batch --quiet --passphrase '' --quick-generate-key test@example.invalid rsa2048 sign never

key=$(gpg --batch --armor --export-secret-keys)
unset GNUPGHOME

# Stands in for "gh release download": hands over the packages just built.
mkdir "$work/bin"
cat >"$work/bin/gh" <<'STUB'
#!/bin/sh
while [ $# -gt 0 ]; do [ "$1" = --dir ] && dir=$2; shift; done
cp dist/*.deb "$dir/"
STUB
chmod +x "$work/bin/gh"

publish() {
    sh scripts/build.sh "$1" >/dev/null
    rm -rf "$work/repo"
    APT_SIGNING_KEY=$key PATH="$work/bin:$PATH" sh scripts/publish-apt.sh "$work/repo"
    chmod -R a+rX "$work/repo"
}

# Without a key nothing is published, and nothing fails.
APT_SIGNING_KEY='' sh scripts/publish-apt.sh "$work/none" >/dev/null
test ! -e "$work/none"

# Only this source, so the test doesn't depend on the machine's mirrors.
update() {
    $sudo apt-get update -o Dir::Etc::sourcelist="$list" -o Dir::Etc::sourceparts=- -o APT::Get::List-Cleanup=0 "$@" >/dev/null
}

publish v0.0.1
echo "deb [signed-by=$work/repo/macwho.gpg] file:$work/repo stable main" | $sudo tee "$list" >/dev/null
update
$sudo apt-get install -y macwho >/dev/null
test "$(/usr/bin/macwho version)" = v0.0.1
# apt uses this to say how much disk space a package takes.
test "$(dpkg-query -W -f='${Installed-Size}' macwho)" -gt 1000

publish v0.0.2
update
$sudo apt-get install -y --only-upgrade macwho >/dev/null
test "$(/usr/bin/macwho version)" = v0.0.2

# A changed package list must be refused. Error-Mode=any turns apt's
# signature warnings into a failing exit status.
strict() { update -o APT::Update::Error-Mode=any; }
strict
sed -i 's/^Origin: macwho/Origin: changed/' "$work/repo/dists/stable/InRelease"
if strict 2>/dev/null; then
    echo "apt accepted a tampered repository" >&2
    exit 1
fi
echo "apt repository works"
