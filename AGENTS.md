# AGENTS.md

The full agent guide for GPT and Codex based agents is GPT.md in this folder. Read it first, then INVENTORY.md and STRIP-PLAN.md.

Other guides: CLAUDE.md (Claude, short) and GEMINI.md (Gemini, long, function by function).

Short version of the rules: local git only, never write secrets (name them), one change at a time with
`go build ./... && go vet ./... && go test ./...` in `source-copy/launcher-go`, verify names with grep before using them, ask the
owner for the decisions listed in STRIP-PLAN.md section 8.
