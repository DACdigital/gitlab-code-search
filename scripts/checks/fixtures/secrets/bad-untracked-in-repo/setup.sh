# An untracked, not ignored token file inside a git repo is still part of the working tree.
. "$(dirname "$0")/../_lib.sh"; new_repo "$1"
printf '.cache/\n' > "$1/.gitignore"
git -C "$1" add .gitignore && git -C "$1" commit -qm "ignore cache"
printf 'token = "%s"\n' "$(fake_pat)" > "$1/notes.toml"
