#!/usr/bin/env bash
# Mint a short-lived (<=7d) admin PAT for the seed script, via gitlab-rails runner.
# Output: $GCS_SECRETS_DIR/gitlab-GIT-5.token (mode 0600). The token is never printed.
# Usage: test/fixtures/mint-admin-token.sh [mint|revoke]
set -euo pipefail
DIR="${GCS_SECRETS_DIR:-$HOME/.secrets}"
NAME="GIT-5-fixture-seed"
umask 077; mkdir -p "$DIR"; chmod 700 "$DIR"
case "${1:-mint}" in
  mint)
    docker exec -i gitlab gitlab-rails runner - > "$DIR/gitlab-GIT-5.token" <<RUBY
u = User.find_by_username('root')
t = u.personal_access_tokens.create!(name: '$NAME', scopes: [:api, :read_repository, :write_repository],
                                     expires_at: 6.days.from_now.to_date)
print t.token
RUBY
    chmod 600 "$DIR/gitlab-GIT-5.token"
    [ -s "$DIR/gitlab-GIT-5.token" ] && echo "minted -> $DIR/gitlab-GIT-5.token (expires in 6 days)" ;;
  revoke)
    docker exec -i gitlab gitlab-rails runner - <<RUBY
n = User.find_by_username('root').personal_access_tokens.active.where(name: '$NAME').each(&:revoke!).size
puts "revoked #{n} token(s)"
RUBY
    rm -f "$DIR/gitlab-GIT-5.token" ;;
  *) echo "usage: $0 [mint|revoke]" >&2; exit 2 ;;
esac
