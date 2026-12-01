# LCC-Launcher

Highly customisable game launcher (LCC Launcher is a working name).

A game launcher you can customise deeply, built to be wired into your own game with the help of AI coding agents
(Claude, Gemini, GPT). It handles launcher self-updates, game and content pack updates with signed manifests,
friends and invites, a list of online worlds, tester note uploads and more. It runs on Windows and Linux; Mac comes later.

It started as the launcher of **[Hex & Haggle](https://hexhaggledev.itch.io/hex-haggle)**, a co-op cursed pawn shop game,
and is being turned into a stand-alone project. If this launcher helps you, have a look at the game that made it.

## Status

Early stage. `source/` holds the launcher as it ships with Hex & Haggle today (Go 1.27; Windows window in raw Win32/GDI,
Linux window in gioui) plus the reference update, social and world server in Python (`source/tools/server/`).
The plan to strip it into a general launcher is in [STRIP-PLAN.md](STRIP-PLAN.md): separate modules (core, update,
network, social, game bridge with Godot first, app, UI, platform) and one config file for every custom value
(product name, branding, paths, server and update URLs, data passed to and from the game).

## For AI agents and their humans

- [CLAUDE.md](CLAUDE.md): short guide for Claude.
- [GEMINI.md](GEMINI.md) and [GPT.md](GPT.md) ([AGENTS.md](AGENTS.md)): detailed, function by function guides.
- [INVENTORY.md](INVENTORY.md): every package, every game-specific value and every data contract with the game.

Each guide explains how to wire the launcher into a game, how to customise it, the ways to use it for online play and how
updates work, with recommended models and effort levels per AI brand.

## Planned

- A step-by-step guide for hosting updates on a Linux server or on a Windows PC at home (including the workarounds).
- A small tool that creates the signing key pair and wires the public key into the launcher and the game.

## Licence

MIT (copyright SimpleDOMno), see [LICENSE](LICENSE). Bundled fonts and libraries keep their own licences (Noto under OFL, gioui, godbus).
