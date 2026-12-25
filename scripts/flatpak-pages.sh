#!/bin/sh
# The Flatpak archive published on GitHub Pages, from the release's bundle: with it Broom updates like any other app
# (GNOME Software, flatpak update). Made again at every release, with only the latest version in it.
#   scripts/flatpak-pages.sh BUNDLE OUT KEY
# BUNDLE: the .flatpak the CI builds; OUT: the folder to publish; KEY: the id of the signing key, in gpg's keyring
# (GNUPGHOME if set). In OUT: repo/ (the signed archive), broom.flatpakrepo (adds the archive),
# io.github.corzani.Broom.flatpakref (installs Broom from it), Broom.flatpak (a signed bundle that updates from it)
# and the page in packaging/pages. The public key is packaging/flatpak/broom-repo.gpg.
set -e
cd "$(dirname "$0")/.."
bundle=$1 out=$2 key=$3
[ -f "$bundle" ] && [ -n "$out" ] && [ -n "$key" ] || { echo "usage: $0 BUNDLE OUT KEY" >&2; exit 2; }
url=${BROOM_PAGES:-https://corzani.github.io/broom}
flathub=https://dl.flathub.org/repo/flathub.flatpakrepo
home=${GNUPGHOME:+--gpg-homedir=$GNUPGHOME}
gpgkey=$(base64 -w0 packaging/flatpak/broom-repo.gpg)

rm -rf "$out"; mkdir -p "$out"
ostree init --mode=archive-z2 --repo="$out/repo"
flatpak build-import-bundle --gpg-sign="$key" $home "$out/repo" "$bundle"
flatpak build-update-repo --gpg-sign="$key" $home --title=Broom --default-branch=master --prune "$out/repo"
flatpak build-bundle --repo-url="$url/repo/" --gpg-keys=packaging/flatpak/broom-repo.gpg --runtime-repo="$flathub" \
  "$out/repo" "$out/Broom.flatpak" io.github.corzani.Broom master

cat > "$out/broom.flatpakrepo" <<EOF
[Flatpak Repo]
Title=Broom
Url=$url/repo/
Homepage=https://github.com/corzani/broom
Comment=Broom, a launcher for UZDoom games and mods
GPGKey=$gpgkey
EOF
cat > "$out/io.github.corzani.Broom.flatpakref" <<EOF
[Flatpak Ref]
Name=io.github.corzani.Broom
Branch=master
Title=Broom
Url=$url/repo/
SuggestRemoteName=broom
Homepage=https://github.com/corzani/broom
RuntimeRepo=$flathub
IsRuntime=false
GPGKey=$gpgkey
EOF
sed "s|https://corzani.github.io/broom|$url|g" packaging/pages/index.html > "$out/index.html"
cp packaging/pages/shelf.webp packaging/flatpak/icon.svg internal/gui/fonts/*.ttf "$out"
cp internal/gui/fonts/LICENSE.txt "$out/Inter-LICENSE.txt"
touch "$out/.nojekyll"
