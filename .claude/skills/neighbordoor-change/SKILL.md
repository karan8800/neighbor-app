---
name: neighbordoor-change
description: The required workflow for any code change in NeighborDoor (server, web or Android) — branch, failing test first, fix, full checks, docs, PR, and a Hinglish report to Karan. Use before starting any feature, fix or refactor in this repo.
---

# Making a change in NeighborDoor

NeighborDoor is live with real users and real money. Follow every step; do not skip one to "make it work quickly".

1. **Read first.** `CLAUDE.md` (rules + database principles), `.claude/README.md` (decisions and roadmap), and the
   `docs/spec/` part that covers the area. Check `docs/spec/07-known-issues.md` for related backlog items.
2. **Branch from fresh main.** `git fetch origin && git checkout -b <fix|feat>/<short-name> origin/main`.
   Never commit to `main`.
3. **Failing test first (TDD).** Reproduce the bug or the new rule in `server/internal/app/*_test.go` (helpers in
   `app_test.go`: `setup(t)`, `c.login`, `c.must`/`c.do`, `errCode`, `testApp.db`). Run it and see it fail for the
   right reason. Use the `run-server-tests` skill.
4. **Implement** following the rules: the server decides money/state inside a transaction with row locks; start
   deal/money transactions with `a.begin(ctx, source)`; friendly errors via `errf`/`badRequest`/`conflict`;
   rate-limit abusable actions; audit admin actions with `a.auditTx`; schema changes only through the
   `add-migration` skill.
5. **Web + Android stay in sync.** A user-visible change goes into `web/index.html` and `mobile/lib/...` with the
   same wording and rules.
6. **Try to break it.** Permission bypass (other user, paused user, non-admin), invalid state changes, double
   taps / parallel requests, failure rollback. Add a test for each real path.
7. **Run everything.** Full Go suite with `-race` in Linux (see `run-server-tests`), zero failures and zero skipped
   tests. For web changes `make test-web` and a 360 px + dark-mode check; for Flutter the analyzer and tests
   (see `mobile/AGENTS.md`).
8. **Docs.** `docs/HANDOFF.md` version history (+ data model table for migrations), `docs/api.md` for API changes,
   `.env.example` for new env vars, and remove fixed items from `docs/spec/07-known-issues.md`.
9. **Commit, push, PR.** `gh` may not be installed: push the branch and give Karan the
   `https://github.com/karan8800/neighbor-app/pull/new/<branch>` link.
10. **Tell Karan in simple Hinglish**: what changed, what he must do (if anything), how to merge
    (**Create pull request** → wait for green **Quality checks** → **Merge pull request** → **Confirm merge**),
    and how to test it on the phone or website.
