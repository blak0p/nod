# Releasing

For maintainers. A release is made by pushing a tag `core-vX.Y.Z` (plain
semver; anything else is rejected). Core and the five adapters share that one
version. `.github/workflows/release.yml` does the rest.

## What the workflow does

| Job | What happens |
|-----|--------------|
| `version guard` | Checks the tag is `core-vX.Y.Z` with plain semver (no prerelease, no leading zeros), that the tagged commit is an ancestor of `origin/main`, and that every hard-coded version equals `X.Y.Z` (`scripts/check-versions.sh`); passes `X.Y.Z` on |
| `core tests` | Runs `go test ./...` in `core`; the build waits for it |
| `core binaries` | Builds `nod` for linux, darwin and windows on amd64 and arm64 (`-ldflags "-X main.nodVersion=X.Y.Z"`), writes `checksums.txt` (sha256), creates the GitHub Release as a **draft** (invisible to `install.sh` and `nod update`) |
| `publish adapters (npm)` | Waits for approval in the `npm` environment, then sets each adapter's `version` to `X.Y.Z`, drops `private: true` (CI checkout only) and runs `npm publish --provenance --access public` for `@blak0p/nod-pi`, `nod-opencode`, `nod-codex`, `nod-claude-code`, `nod-antigravity`. Versions already on npm are skipped, so a re-run converges |
| `publish the GitHub Release` | Once every adapter is on npm, makes the draft public and latest. A core is never served before the adapters its `nod setup` pins exist |

Assets are raw binaries named `nod-<goos>-<goarch>` (`.exe` on Windows) plus
`checksums.txt`. "Latest" means GitHub's latest release whose tag starts with `core-v`.

npm uses [trusted publishing](https://docs.npmjs.com/trusted-publishers)
(GitHub Actions OIDC): there is no `NPM_TOKEN`.

## Maintainer checklist (before the first tag)

- [ ] On GitHub, create the environment `npm`: add yourself as required
      reviewer and limit deployments to tags matching `core-v*`. Without this
      GitHub auto-creates it unprotected.
- [ ] On npmjs.com, for **each of the five packages** (Settings > Trusted
      Publisher > GitHub Actions): owner `blak0p`, repository `nod`, workflow
      `release.yml`, environment `npm`. The packages already exist (reserved
      at `0.0.0-reserved.0`).
- [ ] Protect `core-v*` tags on GitHub. Claude Code is pinned to the git tag
      `core-v<version>`, which must not be movable.
- [ ] Choose the version `X.Y.Z` and bump every hard-coded version first:
      `sh scripts/bump-version.sh X.Y.Z`, then `sh scripts/check-versions.sh X.Y.Z`.
      Commit it and merge to `main`.
- [ ] Tag **from `main`**, after that merge: the version guard rejects a tag
      whose commit is not on `main`.
- [ ] CI is green on `main` (see [development.md](development.md)).
- [ ] Get the go-ahead, then push the tag: `git tag core-vX.Y.Z && git push origin core-vX.Y.Z`.

## After the tag

1. Before approving, put the release notes on the draft. Write them in
   `docs/release-notes/X.Y.Z.md` (merged to `main` before tagging), then:
   `gh release edit core-vX.Y.Z --notes-file docs/release-notes/X.Y.Z.md`.
   The workflow creates the release with a title only; the final job publishes
   whatever notes the draft has.
2. Approve the `npm` deployment in the workflow run.
3. If a package is not configured, its publish fails with 404/401 and the job
   stops: fix the setting and re-run the failed job.
4. Check the release is public, `checksums.txt` is attached, and
   `curl -fsSL https://raw.githubusercontent.com/blak0p/nod/main/install.sh | sh`
   then `nod version` report `X.Y.Z`.

## If a run is rejected or fails midway

A rejected `npm` approval, or any failure after `core binaries`, leaves a
**draft** GitHub Release and the tag behind. Nothing has been served to users
yet: `install.sh` and `nod update` only see published releases.

- **The cause is external** (the approval was rejected, a trusted-publisher
  setting was missing): fix it, keep the draft and the tag, and re-run **only
  the failed jobs** from the Actions UI. Adapters already on npm are skipped
  and the final job publishes the existing draft. Do not re-run all jobs:
  `core binaries` would fail with "release already exists".
- **The cause is in the code:** `core-v*` tags are protected (they cannot be
  deleted or moved, so nobody can repoint a released version), and npm versions
  are immutable. Never reuse the version: delete the draft
  (`gh release delete core-vX.Y.Z --yes`), fix the code on `main`, run
  `scripts/bump-version.sh` to the next patch version (X.Y.Z+1) and release
  that one.
