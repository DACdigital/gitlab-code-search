# A GitLab token staged for commit (what the pre-commit hook must stop).
. "$(dirname "$0")/../_lib.sh"; new_repo "$1"
printf 'GITLAB_URL=http://gitlab.local\nGITLAB_TOKEN=%s\n' "$(fake_pat)" > "$1/.env"
git -C "$1" add .env
