# Contributing to Transitloom

Thank you for helping. Transitloom exists so that no city's buses are missing from the map: every contribution that helps an agency publish correct, current data makes transit easier to use for someone.

## Your first contribution

English and Turkish are welcome. [Türkçe başlangıç rehberi](README.tr.md). Please read the [code of conduct](CODE_OF_CONDUCT.md).

**Without installing anything**

1. [Search existing issues](https://github.com/austeralabs/transitloom/issues) for the city or phrase. If someone has started a thread, reply there.
2. For a missing timetable, [share the public source](https://github.com/austeralabs/transitloom/issues/new?template=city-source.yml). A useful comment might say “I checked the ferry operator’s official page on 12 May. The weekday PDF lists the last boat at 22:10. I could not find a weekend timetable.” Include a link. If Transitloom actually rejected a file, use the [broken feed form](https://github.com/austeralabs/transitloom/issues/new?template=broken-feed.yml) instead.
3. To improve wording, pick a [no code task](https://github.com/austeralabs/transitloom/issues?q=is%3Aopen+is%3Aissue+label%3A%22no+code%22). Quote the confusing text, say where you saw it and suggest a replacement. A comment is enough.

Use public sources you can share. Remove secrets, personal details and private tracking data from links, examples and screenshots. If you cannot share a feed, describe its format or use invented rows.

**With code**

1. Choose an [open first issue](https://github.com/austeralabs/transitloom/issues?q=is%3Aopen+is%3Aissue+label%3A%22good+first+issue%22+-label%3A%22no+code%22). Read the comments and leave a note about what you plan to try.
2. Fork the repository, clone your fork and create a branch from an up-to-date `main`. For a small Go test, start with `go test ./internal/feeds`. For a web change, start with `npm --prefix web ci` and `npm --prefix web test`. Full-stack setup is below.
3. Run the relevant checks, [sign off your commits](#licensing-your-contribution) and open a pull request against `austeralabs/transitloom:main`. Link the issue, describe the result and list the checks you ran. Mention anything you could not verify.

Want to help again? Try a second city, check a proposed fix against your example, or share the result in [Show and tell](https://github.com/austeralabs/transitloom/discussions/categories/show-and-tell). See the [roadmap](ROADMAP.md) to suggest a priority.

## Where help is most useful

- **Your city's data.** Every agency's GTFS has its own quirks. If Transitloom rejects, mangles or cannot edit a real feed, an issue with the feed (or a small sample of it) is valuable, and a fix is more so.
- **More of GTFS and GTFS-RT.** Live data covers service alerts, vehicle positions and trip updates today. GTFS-Fares v2 and GTFS-Flex are open ground.
- **Languages.** The interface is written in English with a Turkish translation. A new language needs a table like `web/src/i18n.tr.ts` and a place in `web/src/i18n.ts`.
- **Documentation**, in the README and in `web/src/docs/content.tsx`, especially from people installing Transitloom for the first time.

For anything larger than a fix, open an issue first, so that we can agree on the approach before you spend time on it.

## Setting up

You need Go 1.25 or newer, Node.js 22 and Docker. Then one command starts PostgreSQL, the server and the web app, and creates a demo city:

```bash
scripts/dev.sh
```

It prints where the panel is and where the sign-in was saved. The first run also downloads MOTIS 2.11.4 into `.data/motis` (macOS arm64, Linux amd64 or arm64). The GTFS validator runs with Java when `GTFS_VALIDATOR_JAR` points to its jar, and through its Docker image otherwise, so Docker is still needed for PostgreSQL. [ARCHITECTURE.md](ARCHITECTURE.md) is a short map of the code and of how data moves through it.

Before sending a change, run the tests. The server's database tests need a PostgreSQL server (see the README's "Tests" section).

```bash
go test ./...
npm --prefix web test && npm --prefix web run lint && npm --prefix web run build
```

## How the code is written

- **Server code** follows [internal/README.md](internal/README.md): one module per folder under `internal/`, the standard library and `github.com/jackc/pgx/v5` only, and tests next to the code. Run `gofmt -l .`, `go vet ./...` and `go build ./...` before you send a change.
- **Web code** is React with TypeScript under `web/src`. Use the helpers and patterns the surrounding code uses, and keep changes small and focused.
- **English is the source language.** Write interface text in English inside `t()` or `msg()`, and add its Turkish to `web/src/i18n.tr.ts`. Messages the server sends to a screen are English sentences; add their Turkish to the `server` table in the same file. The web tests fail when a translation is missing.
- **Tests come with behaviour.** A change in what the server or the panel does comes with a test that shows it.
- **Commit messages** start with a short sentence in the imperative ("Show the stop count in the history"), followed by why, when it is not obvious.

## Releases

A release is a version tag of the form `vX.Y.Z`. Write a short summary for administrators in the tag, so the tag must be annotated. GitHub adds the pull requests merged since the last release, with their authors. The panel shows both:

```bash
git tag -a v0.2.0 -m "Summary" && git push origin v0.2.0
```

Pushing the tag runs `.github/workflows/release.yml`. It builds the image for amd64 and arm64 with that version, pushes it to GitHub Container Registry, signs it with cosign (keyless, for the workflow's identity) and creates the GitHub release from the tag's message and the merged pull requests. A pull request's title becomes its line in the notes, so write it for the people who read them. Commits pushed without a pull request are not listed. The release is created last, so the panels offer only releases whose image is signed. Servers accept only images signed for their tag by this workflow.

## Core and Enterprise

Two places hold the Enterprise features, under the Transitloom Enterprise License: `ee/` and `web/src/panel/enterprise/`. Everything else is the AGPL core, and it stays that way: core features are not moved into the Enterprise folders.

Pull requests to the Enterprise folders are not accepted from outside contributors. A core change that an Enterprise feature depends on is welcome.

## Licensing your contribution

Contributions to the core are accepted under the AGPL-3.0, the license of the code they change, with no separate agreement to sign. To certify that you have the right to submit your change under that license, sign off each commit with the [Developer Certificate of Origin](https://developercertificate.org/):

```bash
git commit -s
```

This adds a `Signed-off-by:` line with your name and email.

## Security

Do not open a public issue for a security problem. Report it privately through GitHub's "Report a vulnerability" button on the repository's Security tab.

## Conduct

Write so someone reading in their second language can follow you. The [code of conduct](CODE_OF_CONDUCT.md) includes private reporting options.
