# Contributing

Thank you for helping. Contributions are welcome as issues and pull
requests.

## Reporting a bug

Open an [issue](https://github.com/dateo/xtools-mcp/issues/new/choose) with
the **Bug report** form. Please include:

- the xtools-mcp version (`xtools-mcp --version`) and how you run it
  (binary or container image tag);
- the xtool version and the iOS version of the phone;
- the tool you called, its input, and what it returned;
- the relevant part of the build log (`build_log`) or the server's stderr.

Remove tokens, Apple IDs, team IDs and device IDs you do not want to
publish. **Do not report vulnerabilities in public issues**; see
[SECURITY.md](SECURITY.md).

## Proposing a change

For anything larger than a small fix, open an issue first to discuss it.

1. Fork the repository and create a branch from `main`.
2. Make the change, with tests. Keep tools narrow: a tool takes a project
   name and fixed options, never a path, a command or free arguments.
3. Run the checks:

       gofmt -l .        # prints nothing
       go vet ./...
       go test -race ./...

4. Update the documentation in `docs/` (Open Knowledge Format: keep the
   frontmatter, set `timestamp` and `generated.at`, list code you describe
   under `sources` and cite it). Add an entry to `docs/log.md` under
   today's `## YYYY-MM-DD` heading, and list a new concept in
   `docs/index.md` with its frontmatter description. `go test` checks
   the bundle (`TestDocs`).
5. Open a pull request against `main`. CI runs the checks and builds the
   container image; `main` only changes through pull requests.

By contributing you agree that your contribution is licensed under the
[Apache License 2.0](LICENSE).

## Discussions

Questions and ideas are welcome in the issues.
