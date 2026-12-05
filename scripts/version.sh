#!/bin/sh
# Prints the version to build in:
#   on a release tag:  v0.2.0
#   between releases:  v0.2.1-git+b10d984, the next version taken from the
#                      first heading of CHANGELOG.md ("LoungeChat 0.2.1 …")
#   no git:            dev
# "-dirty" is appended when there are uncommitted changes.
cd "$(dirname "$0")/.." || exit 1
git rev-parse --git-dir >/dev/null 2>&1 || { echo dev; exit 0; }
dirty=$(git diff --quiet HEAD 2>/dev/null || echo -dirty)
if tag=$(git describe --tags --exact-match 2>/dev/null); then
	echo "$tag$dirty"
	exit 0
fi
hash=$(git rev-parse --short HEAD)
next=$(sed -n '1s/^LoungeChat \([0-9][0-9.]*\).*/\1/p' CHANGELOG.md 2>/dev/null)
last=$(git describe --tags --abbrev=0 2>/dev/null)
if [ -n "$next" ] && [ "v$next" != "$last" ]; then
	echo "v$next-git+$hash$dirty"
else # no section for the next release yet
	echo "$(git describe --tags --always 2>/dev/null)$dirty"
fi
