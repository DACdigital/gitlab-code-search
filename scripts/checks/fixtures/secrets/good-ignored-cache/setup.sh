# A key inside a gitignored cache (like .cache/go/mod from the Makefile's Docker fallback) is not
# part of the working tree and must not fail the scan (GIT-11).
. "$(dirname "$0")/../_lib.sh"; new_repo "$1"
printf '.cache/\n' > "$1/.gitignore"
git -C "$1" add .gitignore && git -C "$1" commit -qm "ignore cache"
mkdir -p "$1/.cache/go/mod/example"
printf 'token = "%s"\n' "$(fake_pat)" > "$1/.cache/go/mod/example/fixture_test.go"
