# GitLab test fixtures (owner: GIT-5)

Deterministic, re-runnable seed data on the local GitLab. The **access matrix** below is the source of truth for permission tests. Do not redefine it elsewhere; change it here via MR, and update `EXPECTED` in `verify_matrix.py` in the same MR.

## Run
```sh
test/fixtures/mint-admin-token.sh mint    # root PAT, 6 days -> ~/.secrets/gitlab-GIT-5.token (0600)
python3 -I test/fixtures/seed.py          # idempotent; prints "unchanged" when already seeded
python3 -I test/fixtures/verify_matrix.py # measures the matrix with each user's own PAT; exit 1 on mismatch
test/fixtures/mint-admin-token.sh revoke  # when done
```
Test-user passwords and PATs (`read_api`, `read_repository`, 6 days) are written to `~/.secrets/gcs-fixture-users.json` (0600). They never go into the repo, comments or logs. Each PAT is stored with its `expires_at`. Re-running `seed.py` re-mints any PAT with less than 2 days left, including the blocked user's (unblock → mint → block). `verify_matrix.py` fails if any stored PAT has expired, so an expired token can never pass for a blocked one. Override paths with `GITLAB_URL` and `GCS_SECRETS_DIR`.

## What gets seeded
| Project | Visibility | Marker | Members |
|---|---|---|---|
| `acme/public-gamma` | public | `MARKER_PUBLIC_GAMMA` | none |
| `acme/internal-beta` | internal | `MARKER_INTERNAL_BETA` | none |
| `acme/private-alpha` ("private repo A") | private (group) | `MARKER_PRIVATE_ALPHA` | dev-alice Developer, guest-bob Guest, blocked-dave Developer |
| `admin-user/private-delta` | private (user namespace) | `MARKER_PRIVATE_DELTA` | owner admin-user |

- **Groups:** `factory` (public, holds this repo) and `acme` (public, because a private group cannot contain internal or public projects).
- **Files in every fixture repo:** `README.md`, `go/*.go`, `python/*.py`, `ts/*.ts`, `java/*.java`, `docs/notes.md`, `assets/logo.bin` (binary with a PNG header), and `data/large.txt` (2 MiB, marker on the last line).
- **History:** 3 commits on `master` plus `feature/extra` (1 extra commit). Fixed author and dates, so the SHAs are stable. `acme/private-alpha` master is `50539cab`, feature is `076b1507`.
- **Marker suffixes** (for per-file-type or per-branch assertions): `<MARKER>_GO`, `_PY`, `_TS`, `_JAVA`, `_DOCS`, `_UTIL` (revision 3 only), `_BINARY` (inside the binary file; it should not match as text), `_LARGE` (end of the 2 MiB file), and `_BRANCH` (only on `feature/extra`).
- **Users:**
  - `admin-user`: instance admin.
  - `dev-alice`, `guest-bob`: members of private repo A, see the table above.
  - `outsider-carol`: no memberships.
  - `blocked-dave`: blocked. Their PAT was minted before the block, and they keep a Developer membership.
- **`factory/gitlab-code-search`:** reused if it already exists (GIT-22 created it). The seed ensures `master` and `develop` exist, and that `master` is protected: push no one, merge Maintainer, no force push.

The in-memory fake (`internal/gitlab/gitlabtest`) has three more users that are not seeded here:
`external-erin` (external, Guest on `acme/internal-beta`: no code there), `admin-nomode` (admin
whose token has no admin access: a regular user) and `admin-readuser` (admin with a `read_user`-only
token: rejected).

## Access matrix: can this user read code? (verified with `verify_matrix.py`)
| user | acme/public-gamma | acme/internal-beta | acme/private-alpha | admin-user/private-delta |
|---|---|---|---|---|
| anonymous | yes | no | no | no |
| admin-user | yes | yes | yes | yes |
| dev-alice | yes | yes | yes | no |
| guest-bob | yes | yes | **no** (Guest) | no |
| outsider-carol | yes | yes | no | no |
| blocked-dave | no | no | no | no |

"Can read" means both probes succeed: `GET /projects/:id/repository/files/README.md/raw` with the user's PAT returns the marker, and `git ls-remote` over HTTP with the user's PAT works.

**For test writers:** the `blocked-dave` row measures the user's **own credentials**. A blocked user cannot sign in to the product, so product and E2E tests (GIT-18) should expect the **anonymous** row for them (public-gamma visible, nothing else).

**Nuance (blocked users):** the REST API rejects a blocked user's PAT with `401`. Git over HTTP instead treats it as anonymous, so `git ls-remote` on a **public** repo still works. The search product must treat a blocked user as unauthenticated: no session and no results beyond what anonymous users get. It must never grant access based on cached memberships.
