# Developing and releasing

This file is for the maintainers and for those who prepare a pull request. The
file LICENSE allows others to change and build the source code only for that
(section 3).

## Develop and test

```sh
cp .env.example .env                  # fill in DB_PASSWORD and ADMIN_API_KEY
docker compose -f docker-compose.dev.yml up              # the server, rebuilt on changes
docker compose -f docker-compose.dev.yml run --rm test   # all tests
scripts/e2e.sh                        # against the running development server
```

## Pull requests

`main` only takes changes through pull requests:

```sh
git switch -c my-change
git push -u origin my-change
gh pr create
gh pr merge           # once the checks are green
```

The workflow `pull request` checks format, `go vet`, the generated code and the
documentation tests, runs all tests and installs the image with
`scripts/try-install.sh`. A change of `docs/**.md` or of the `*.md` files at the
top only gets the first of these.

## Build the image from the sources

```sh
docker compose -f docker-compose.yml -f docker-compose.build.yml up -d --build
```

## Release

Pushing a tag `vX.Y.Z` builds the image, tries it like a new installation,
publishes `ghcr.io/daries-info/tonveil` and creates a GitHub release with
`docker-compose.yml` and the source code of the software of others. Operators download the compose file from the newest
release, so changes on `main` do not reach them before.

```sh
git tag v0.9.0
git push origin v0.9.0
```

Starting the workflow `release` by hand (`workflow_dispatch`) is a trial run:
everything but publishing.

### License texts and source code

The `Dockerfile` ends with four stages: `runtime` (the programs, for local
builds), `collect` (`scripts/collect-licenses.sh` downloads the license texts and
the source code of every Alpine package of `runtime`), `sources` (only that
archive) and `release` (the published image). A build without `--target` makes
`release` and downloads about half a gigabyte.

The collect script stops the build when it cannot get the sources or a license
text of a package, or when a recipe downloads more while it is built. A new
Alpine package may need an entry in one of its exception lists, or, for Rust or
Go programs, the collection of their dependencies.

While an image can be downloaded, do not delete its release and do not replace
the source archive: the license of ffmpeg and others requires the source code of
exactly that build. The workflow keeps to this when it runs again.

After the first release set the package `tonveil` to public in its settings on
GitHub.
