# ACOGB contributor guide

- Run commands from this repository. The Go entry point is in `cmd/acogb`.
- Read `docs/requirements.md` before changing behavior and update it with the code and tests.
- Keep collection, consent, scheduling, voting and promotion in `internal/core`. External integrations implement its interfaces. Keep provider flags and event parsing in the adapter.
- Treat every attachment, game file, model response and chat message as untrusted. Never log payloads or provider errors verbatim. Never run generated code, package scripts or permissive agent commands on the host.
- Keep secrets, room identities, consent records and pending material out of game Git, public state, diagnostics and fixtures. Use synthetic messages. Never send test notices to real users without permission.
- Keep Korean and English copy together. Preserve keyboard navigation, small screens, reduced motion and status text.
- Run `npm ci`, `npm run build` before building the embedded executable. Use `gofmt` and `npm run format` for source. Run focused tests, then `npm run check` and `go test ./...` for affected components. Use `npm run dry-run` to check Worker packaging without deploying.
- Never reconfigure a real account, change hosting plan, publish a game or create a release during tests. Report local, container, remote and real-chat evidence separately.
