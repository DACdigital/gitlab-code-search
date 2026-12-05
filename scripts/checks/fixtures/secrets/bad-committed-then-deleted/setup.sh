# A token committed, then deleted: the working tree is clean, the history is not.
. "$(dirname "$0")/../_lib.sh"; new_repo "$1"
printf 'token = "%s"\n' "$(fake_pat)" > "$1/config.toml"
git -C "$1" add config.toml && git -C "$1" commit -qm "add config"
git -C "$1" rm -q config.toml && git -C "$1" commit -qm "remove config"
