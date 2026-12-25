#!/bin/sh
# The version, written in one place only: the release in the Flatpak's metainfo.
#   scripts/version.sh            the current one
#   scripts/version.sh next       the next minor (0.1.0 -> 0.2.0): what the release branch publishes
#   scripts/version.sh set 0.2.0  writes it, dated today
set -eu
file=$(dirname "$0")/../packaging/flatpak/io.github.corzani.Broom.metainfo.xml
current=$(sed -n 's/.*<release version="\([0-9]*\.[0-9]*\.[0-9]*\)".*/\1/p' "$file")
[ -n "$current" ] || { echo "no version in $file" >&2; exit 1; }
case ${1:-} in
"") echo "$current" ;;
next)
	minor=${current#*.}
	echo "${current%%.*}.$((${minor%.*} + 1)).0"
	;;
set)
	echo "${2:-}" | grep -qxE '[0-9]+\.[0-9]+\.[0-9]+' || { echo "not a version: ${2:-}" >&2; exit 2; }
	sed -i "s|<release version=.*/>|<release version=\"$2\" date=\"$(date -u +%F)\"/>|" "$file"
	;;
*) echo "usage: $0 [next | set X.Y.Z]" >&2; exit 2 ;;
esac
