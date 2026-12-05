. "$(dirname "$0")/../_lib.sh"; new_repo "$1"
printf 'GITLAB_URL=http://gitlab.local\n# token: read from ~/.secrets, never stored here\n' > "$1/config.env"
git -C "$1" add config.env && git -C "$1" commit -qm "config without secrets"
