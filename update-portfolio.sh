#!/bin/bash
#
# update-portfolio.sh
#
# Lives in the root of the project. Extracts the newest portfolio-geo*.zip
# found in the downloads folder and installs its content into the project,
# replacing the previous version of the code that came from the zip.
#
# What it does:
#   1. picks the most recent portfolio-geo*.zip (browsers rename repeated
#      downloads to "portfolio-geo (1).zip", "portfolio-geo-2.zip", ...);
#   2. saves the files it is about to replace in a .tar.gz backup;
#   3. replaces every cmd/<name> and internal/<name> directory found in the
#      zip as a whole, so files that no longer exist in the new version go
#      away; the same for the deploy directory and for every docs/<name>
#      directory, and the files that build and run the image (Dockerfile,
#      compose.yaml, .dockerignore) are replaced;
#   4. adjusts the import paths when the project's go.mod uses a module path
#      other than "portfolio";
#   5. replaces itself with the version that came in the zip;
#   6. builds and tests the installed packages.
#
# It installs code and the documents that come with it. The data is another
# matter, and another command:
# "go run ./cmd/geosetup -data data/geo" downloads and builds what is missing.
#
# Everything else in the project (data/, .git, directories the zip does not
# contain) is left untouched.
#
# Usage, from anywhere:
#   bash /path/to/project/update-portfolio.sh
#
# Optional environment variables:
#   PROJECT_DIR    project folder          (default: the folder of this script)
#   DOWNLOADS_DIR  where the zip is        (default: ~/Downloads)
#   MODULE         module path to use when the project has no go.mod yet
#                  (default: portfolio)
#   SKIP_TESTS=1   do not build and test after installing

set -euo pipefail

SCRIPT_NAME="update-portfolio.sh"
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"

PROJECT_DIR="${PROJECT_DIR:-$script_dir}"
DOWNLOADS_DIR="${DOWNLOADS_DIR:-$HOME/Downloads}"
SKIP_TESTS="${SKIP_TESTS:-0}"

# Module path used inside the zip.
ZIP_MODULE="portfolio"

fail() {
	echo "error: $*" >&2
	exit 1
}

[ -d "$DOWNLOADS_DIR" ] || fail "downloads folder not found: $DOWNLOADS_DIR"
mkdir -p "$PROJECT_DIR"
PROJECT_DIR="$(cd "$PROJECT_DIR" && pwd)"
DOWNLOADS_DIR="$(cd "$DOWNLOADS_DIR" && pwd)"
if [ "$PROJECT_DIR" = "$DOWNLOADS_DIR" ]; then
	fail "this script installs into the folder it is in; move it to the root of the project (or set PROJECT_DIR) instead of running it from $DOWNLOADS_DIR"
fi

# --- 1. find the newest zip ---------------------------------------------------

newest_zip=""
for candidate in "$DOWNLOADS_DIR"/portfolio-geo*.zip; do
	[ -e "$candidate" ] || continue # the pattern matched nothing
	if [ -z "$newest_zip" ] || [ "$candidate" -nt "$newest_zip" ]; then
		newest_zip="$candidate"
	fi
done
[ -n "$newest_zip" ] || fail "no portfolio-geo*.zip found in $DOWNLOADS_DIR (if the browser unpacked the download by itself, download it again with that option turned off)"
echo "zip:      $newest_zip"

# --- 2. extract into a temporary folder ----------------------------------------

work_dir="$(mktemp -d "${TMPDIR:-/tmp}/portfolio-geo.XXXXXX")"
trap 'rm -rf "$work_dir"' EXIT

unzip -q "$newest_zip" -d "$work_dir"
source_dir="$work_dir/portfolio"
[ -f "$source_dir/go.mod" ] || fail "unexpected zip layout: portfolio/go.mod not found"

# The directories the zip owns: every cmd/<name> and internal/<name> in it.
managed_dirs=""
for parent in cmd internal; do
	for dir in "$source_dir/$parent"/*/; do
		[ -d "$dir" ] || continue # the pattern matched nothing
		managed_dirs="$managed_dirs $parent/$(basename "$dir")"
	done
done
[ -n "$managed_dirs" ] || fail "unexpected zip layout: no cmd/<name> or internal/<name> directory found"

# What the zip owns besides the Go code: the deploy directory and every
# docs/<name> directory in it, each replaced as a whole, and a few files at
# the root. Other folders under docs/ belong to the project and are kept.
other_dirs=""
if [ -d "$source_dir/deploy" ]; then
	other_dirs=" deploy"
fi
for dir in "$source_dir/docs"/*/; do
	[ -d "$dir" ] || continue # the pattern matched nothing
	other_dirs="$other_dirs docs/$(basename "$dir")"
done
root_files=""
for file in Dockerfile compose.yaml .dockerignore; do
	if [ -f "$source_dir/$file" ]; then
		root_files="$root_files $file"
	fi
done

# --- 3. decide the module path ---------------------------------------------------

if [ -f "$PROJECT_DIR/go.mod" ]; then
	module_path="$(awk '$1 == "module" { print $2; exit }' "$PROJECT_DIR/go.mod")"
	[ -n "$module_path" ] || fail "no module line in $PROJECT_DIR/go.mod"
else
	module_path="${MODULE:-$ZIP_MODULE}"
fi
echo "project:  $PROJECT_DIR"
echo "module:   $module_path"

# The sources import "portfolio/internal/...". With another module path every
# import has to change, and so does the module line of the zip's go.mod.
if [ "$module_path" != "$ZIP_MODULE" ]; then
	find "$source_dir" -name '*.go' -type f | while IFS= read -r go_file; do
		sed "s|\"$ZIP_MODULE/|\"$module_path/|g" "$go_file" >"$go_file.tmp"
		mv "$go_file.tmp" "$go_file"
	done
	sed "s|^module $ZIP_MODULE\$|module $module_path|" "$source_dir/go.mod" >"$source_dir/go.mod.tmp"
	mv "$source_dir/go.mod.tmp" "$source_dir/go.mod"
fi

# --- 4. back up what is about to be replaced ------------------------------------

backup_items=""
for item in $managed_dirs $other_dirs $root_files README.md go.mod .gitignore "$SCRIPT_NAME"; do
	if [ -e "$PROJECT_DIR/$item" ]; then
		backup_items="$backup_items $item"
	fi
done
if [ -n "$backup_items" ]; then
	backup_file="$DOWNLOADS_DIR/portfolio-backup-$(date +%Y%m%d-%H%M%S).tar.gz"
	# shellcheck disable=SC2086 # the items are names without spaces
	tar -czf "$backup_file" -C "$PROJECT_DIR" $backup_items
	echo "backup:   $backup_file"
fi

# --- 5. install -------------------------------------------------------------------

# Managed directories are replaced as a whole.
for dir in $managed_dirs $other_dirs; do
	rm -rf "${PROJECT_DIR:?}/$dir"
	mkdir -p "$PROJECT_DIR/$(dirname "$dir")"
	cp -R "$source_dir/$dir" "$PROJECT_DIR/$dir"
done
for file in $root_files; do
	cp "$source_dir/$file" "$PROJECT_DIR/$file"
done

# go.mod: an existing one belongs to the project and is kept.
if [ ! -f "$PROJECT_DIR/go.mod" ]; then
	cp "$source_dir/go.mod" "$PROJECT_DIR/go.mod"
	echo "go.mod:   created"
else
	echo "go.mod:   kept"
fi

# README.md: installed at the root when there is none or when the one there
# came from an earlier version of this zip; a README of the project itself is
# kept, and the geo documentation goes next to the geo code instead.
first_line=""
if [ -f "$PROJECT_DIR/README.md" ]; then
	IFS= read -r first_line <"$PROJECT_DIR/README.md" || true
fi
case "$first_line" in
"" | "# Geo module"*)
	cp "$source_dir/README.md" "$PROJECT_DIR/README.md"
	echo "README:   README.md"
	;;
*)
	cp "$source_dir/README.md" "$PROJECT_DIR/internal/geo/README.md"
	echo "README:   internal/geo/README.md (the project's own README.md was kept)"
	;;
esac

# .gitignore: created when missing, otherwise only missing lines are added.
touch "$PROJECT_DIR/.gitignore"
if [ -s "$PROJECT_DIR/.gitignore" ] && [ -n "$(tail -c 1 "$PROJECT_DIR/.gitignore")" ]; then
	echo >>"$PROJECT_DIR/.gitignore" # the file did not end with a newline
fi
while IFS= read -r line; do
	[ -n "$line" ] || continue
	if ! grep -qxF -- "$line" "$PROJECT_DIR/.gitignore"; then
		echo "$line" >>"$PROJECT_DIR/.gitignore"
	fi
done <"$source_dir/.gitignore"

# This script: replaced by the version in the zip. The new file is moved into
# place instead of being written over the old one, because the shell is still
# reading the old one; a rename leaves the running copy intact.
if [ -f "$source_dir/$SCRIPT_NAME" ] && ! cmp -s "$source_dir/$SCRIPT_NAME" "$PROJECT_DIR/$SCRIPT_NAME"; then
	cp "$source_dir/$SCRIPT_NAME" "$PROJECT_DIR/$SCRIPT_NAME.new"
	chmod +x "$PROJECT_DIR/$SCRIPT_NAME.new"
	mv "$PROJECT_DIR/$SCRIPT_NAME.new" "$PROJECT_DIR/$SCRIPT_NAME"
	echo "script:   $SCRIPT_NAME updated from the zip"
fi

echo "installed:$managed_dirs$other_dirs$root_files"

# --- 6. build and test ---------------------------------------------------------------

if [ "$SKIP_TESTS" = "1" ]; then
	echo "build and tests skipped (SKIP_TESTS=1)"
	exit 0
fi
if ! command -v go >/dev/null 2>&1; then
	echo "warning: the go command was not found; build and tests skipped" >&2
	exit 0
fi

packages=""
for dir in $managed_dirs; do
	packages="$packages ./$dir/..."
done

cd "$PROJECT_DIR"
echo "building..."
# -buildvcs=false: this is only a compile check, and it must not depend on
# the state of the git repository.
# shellcheck disable=SC2086 # the patterns are meant to be split
go build -buildvcs=false $packages
# shellcheck disable=SC2086
go vet $packages
echo "testing..."
# shellcheck disable=SC2086
go test $packages

cat <<EOF

done. Next:
  cd "$PROJECT_DIR"
  go run ./cmd/geoserver -data data/geo        # then open http://localhost:8080 (the demonstrations are listed there; the first nine endpoints, on one page, are at /painel/)

The server fetches and builds by itself whatever is missing in data/geo, and
its address shows the steps while it does. After an update that changes what
the index holds, that is the index, built again from the stores that are
there, in seconds.

On a machine with no data yet, it is everything: the extract of the South of
Brazil is downloaded (about 0.4 GB), the stores and the index are built, and
the map of Porto Alegre is fetched. The server can be stopped and started
again: it goes on from where it stopped. An extract that is already on the
machine (in data/geo, in this folder or in Downloads) is used as it is,
however old, and nothing is downloaded. Once the stores are built, the
extract in data/geo is removed (one in another folder is never touched;
-keep-extract keeps it).

A data/geo built before, from the whole of Brazil, is served as it is. To
have the South instead, move it away first:   mv data/geo data/brasil

The same work can be done without a server:
  go run ./cmd/geosetup -data data/geo         # with "-addr localhost:8080" added, it shows its steps at that address meanwhile

Other tools:
  go run ./cmd/geoscan -data data/geo -lat <latitude> -lon <longitude> -check
  go run ./cmd/georoute -data data/geo -lat <latitude> -lon <longitude> -to-lat <latitude> -to-lon <longitude>
  go run ./cmd/geotiles -data data/geo         # a newer map, or the map of another region
  go run ./cmd/geobuild -out data/geo -index-only

In containers, on this machine:   docker compose up --build
On AWS, from the public repository (it costs money while it is up; the README says how much):
  bash deploy/aws/up.sh       bash deploy/aws/status.sh       bash deploy/aws/down.sh
or all of it from one menu, which also removes everything from AWS when the site is not needed any more:
  bash deploy/aws/menu.sh
EOF
