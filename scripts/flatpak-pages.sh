#!/bin/sh
# The Flatpak archive published on GitHub Pages, from the release's bundle: with it Broom updates like any other app
# (GNOME Software, flatpak update). Made again at every release, with only the latest version in it.
#   scripts/flatpak-pages.sh BUNDLE OUT KEY
# BUNDLE: the .flatpak the CI builds; OUT: the folder to publish; KEY: the id of the signing key, in gpg's keyring
# (GNUPGHOME if set). In OUT: repo/ (the signed archive), broom.flatpakrepo (adds the archive),
# io.github.corzani.Broom.flatpakref (installs Broom from it), Broom.flatpak (a signed bundle that updates from it)
# and index.html. The public key is packaging/flatpak/broom-repo.gpg.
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
cat > "$out/index.html" <<EOF
<!DOCTYPE html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Broom for Linux (Flatpak)</title>
<style>body{font:16px/1.5 system-ui,sans-serif;max-width:40em;margin:3em auto;padding:0 1em}code{background:#eee;padding:2px 4px;border-radius:3px}</style>
<h1>Broom for Linux (Flatpak)</h1>
<p>Install it with <a href="io.github.corzani.Broom.flatpakref">io.github.corzani.Broom.flatpakref</a> (opens in GNOME Software or KDE Discover), or:</p>
<p><code>flatpak install --user $url/io.github.corzani.Broom.flatpakref</code></p>
<p>It then updates with the other apps. The archive is signed: <a href="broom.flatpakrepo">broom.flatpakrepo</a>.
Other systems and the source: <a href="https://github.com/corzani/broom">github.com/corzani/broom</a>.</p>
<p>It includes <a href="https://flathub.org/apps/org.zdoom.UZDoom">UZDoom</a> as built by Flathub, under the GPL 3; its source is at
<a href="https://github.com/UZDoom/UZDoom">github.com/UZDoom/UZDoom</a>.</p>
</html>
EOF
touch "$out/.nojekyll"
