#!/bin/sh
# Run from this directory. Ordinary builds use the checked-in tables.
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
module=github.com/odvcencio/gotreesitter
GOBIN="$tmp" go install "$module/cmd/ts2go@$(go list -m -f '{{.Version}}' "$module")"
generate() {
    "$tmp/ts2go" -name "$1" -input "$2/parser.c" -output "$tmp/$1.go"
    mkdir -p "../testdata/$1"
    for file in grammar.json node-types.json; do
        gzip -9nc "$2/$file" >"../testdata/$1/$file.gz"
    done
}
while read -r module version sum; do
    go mod download -json "$module@$version" >"$tmp/module"
    grep -Fq "\"Sum\": \"$sum\"" "$tmp/module"
    dir=$(go env GOMODCACHE)/$module@$version
    grep -q 'MIT License' "$dir/LICENSE"
    name=${module##*tree-sitter-}
    cat "$dir/LICENSE" >"$tmp/$name.LICENSE"
    if [ "$name" = typescript ]; then
        for part in typescript tsx; do
            generate "$part" "$dir/$part/src"
        done
    else
        generate "$name" "$dir/src"
    fi
done <sources
cp -f "$tmp"/grammar_blobs/*.bin "$tmp"/*.LICENSE .
