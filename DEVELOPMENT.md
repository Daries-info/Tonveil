# Developing and releasing

This file is for people with access to the source code. It is not published.

## Develop and test

```sh
cp .env.example .env                  # fill in DB_PASSWORD and ADMIN_API_KEY
docker compose -f docker-compose.dev.yml up              # the server, rebuilt on changes
docker compose -f docker-compose.dev.yml run --rm test   # all tests
scripts/e2e.sh                        # against the running development server
```

## Build the image from the sources

```sh
docker compose -f docker-compose.yml -f docker-compose.build.yml up -d --build
```

## Release

Pushing a tag `vX.Y.Z` builds the image, tries it like a new installation,
publishes `ghcr.io/daries-info/tonveil` and copies the files listed in
`scripts/publish-files.sh` to the public repository
`Daries-info/tonveil-server`.

```sh
git tag v0.9.0
git push origin v0.9.0
```

Starting the workflow `release` by hand (`workflow_dispatch`) is a trial run:
everything but publishing.

The workflow needs the secret `PUBLIC_REPO_KEY`: the private half of a deploy
key with write access to `Daries-info/tonveil-server`.
