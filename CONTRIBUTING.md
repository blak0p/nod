# Contributing to nod

Thanks for helping. Small, tested, focused changes are the easiest to review.

## Quick path

1. Open an issue first for anything bigger than a small fix, so we agree on the approach.
2. Fork and branch from `main`: `feat/<topic>` or `fix/<topic>` (look at `git branch -a` for examples).
3. Build and run the tests: [docs/development.md](docs/development.md).
4. Open a pull request against `main`.

## Commits

[Conventional Commits](https://www.conventionalcommits.org/), as in `git log`:
`type(scope): summary`, lowercase, imperative.

| Type | Use for |
|------|---------|
| `feat` | new behavior |
| `fix` | a bug fix |
| `docs` | documentation only |
| `ci` | workflows |
| `test`, `refactor`, `chore` | what they say |

Examples: `fix(setup): keep nod installed when the Claude Code re-pin fails`,
`ci(release): publish the GitHub Release only after npm`.

## Tests are required

- A behavior change comes with a test, ideally written first and seen failing.
- Run the suite of every part you touched (core: `cd core && go vet ./... && go test ./...`; adapters: `npm test`; installer: `sh test/install/install_test.sh`). The full table is in [docs/development.md](docs/development.md).
- Never let a test reach the real `sudo`: see the [fake-sudo caveat](docs/development.md#the-fake-sudo-caveat).
- Never let a test open a real approval window by default: use fake cores and fake dialog programs. A test that needs the real window (and a human to answer it) runs only with `NOD_TEST_REAL_WINDOW=1`.
- Update the docs and help text of anything you change.

## Pull requests

- Keep a PR to about **400 changed lines**. Bigger work goes in **stacked PRs**: each one builds on the previous and can be reviewed alone.
- Say in the description what to review first, what is out of scope, and how you verified it.
- Never put secrets, tokens or personal data in code, tests, logs or issues.

## Adding an agent or an OS

[docs/adapters.md](docs/adapters.md#add-a-new-adapter) and
[core/README.md](core/README.md#adding-an-os-adapter).

## Questions and bugs

Open an issue on GitHub. For a bug include your OS, the agent, `nod version`
and the exact error. Security problems: please do not post secrets or exploit
details in a public issue.

By contributing you agree your work is released under the [MIT license](LICENSE).
