"""T-1346 stage 5 (owner 2026-11-29, M7/M12/M13): one server-side wallet and personal-asset list per player account.

"saved SERVER-SIDE as the user's money, so joining another world brings your money AND the things you bought ('a save of assets
you own')". Solo careers keep their own wallet (M12 a). The session server owns the folder <worlds root>/accounts/; every world
process on this server reads <key>.json when a player joins and writes it on every change (src/core/net/account_store.gd, the
same format). The world is the authority: no client ever sends a balance. This module checks, reads and cleans the files for the
session server (listing, retention, migration of worlds saved before the store) and is the reference for the file format:

    {"version": 1, "player_key": key, "wallet": dollars, "log": [{"a": int, "k": kind, "n": note}],
     "assets": [{"kind": "car" | "item", ...}], "saved_unix": int, "world": world id}

Shop stock, furniture and shop property are never assets (M13).
"""
from __future__ import annotations

import json
import os
import re
from pathlib import Path
from typing import Any

VERSION = 1
DIR = "accounts"
START = 350  # M14 (owner): a new player starts with $350 (the game's PersonalWallets.START)
MAX_MONEY = 1_000_000_000
MAX_LOG = 40
MAX_NOTE = 60
MAX_ASSETS = 64
ASSET_KINDS = ("car", "item")
_SAFE_KEY = re.compile(r"^[A-Za-z0-9_]{1,64}$")  # the game's ServerWorld.is_safe_key


def safe_key(key: str) -> bool:
    return isinstance(key, str) and bool(_SAFE_KEY.match(key))


def _int(value: Any, low: int, high: int) -> int:
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        return 0
    return max(low, min(high, int(value)))


def sanitize(value: Any, key: str) -> dict[str, Any]:
    """A clean account for `key` ({} for anything that is not an account)."""
    if not isinstance(value, dict):
        return {}
    out: dict[str, Any] = {"version": VERSION, "player_key": key, "wallet": _int(value.get("wallet", 0), 0, MAX_MONEY),
                           "log": [], "assets": []}
    for row in value.get("log", []) if isinstance(value.get("log", []), list) else []:
        if isinstance(row, dict) and len(out["log"]) < MAX_LOG and isinstance(row.get("a", 0), (int, float)) and not isinstance(row.get("a"), bool):
            out["log"].append({"a": _int(row["a"], -MAX_MONEY, MAX_MONEY), "k": str(row.get("k", ""))[:24], "n": str(row.get("n", ""))[:MAX_NOTE]})
    for asset in value.get("assets", []) if isinstance(value.get("assets", []), list) else []:
        if isinstance(asset, dict) and len(out["assets"]) < MAX_ASSETS and asset.get("kind") in ASSET_KINDS:
            out["assets"].append(dict(asset))
    for field in ("saved_unix",):
        if field in value:
            out[field] = _int(value[field], 0, 2**62)
    if isinstance(value.get("world"), str):
        out["world"] = value["world"][:64]
    return out


class AccountStore:
    def __init__(self, worlds_root: str | os.PathLike[str]) -> None:
        self.root = Path(worlds_root) / DIR

    def path_of(self, key: str) -> Path:
        if not safe_key(key):
            raise ValueError("unsafe player key")
        return self.root / f"{key}.json"

    def load(self, key: str) -> dict[str, Any]:
        """The player's account, {} when there is none (or the file is broken: never trusted)."""
        if not safe_key(key):
            return {}
        try:
            data = json.loads(self.path_of(key).read_text(encoding="utf-8"))
        except (OSError, json.JSONDecodeError):
            return {}
        return sanitize(data, key)

    def save(self, key: str, account: dict[str, Any]) -> bool:
        if not safe_key(key):
            return False
        self.root.mkdir(parents=True, exist_ok=True)
        body = sanitize(account, key)
        path = self.path_of(key)
        tmp = path.with_name(path.name + ".tmp")
        tmp.write_text(json.dumps(body, sort_keys=True), encoding="utf-8")
        os.replace(tmp, path)
        return True

    def keys(self) -> list[str]:
        if not self.root.is_dir():
            return []
        return sorted(p.stem for p in self.root.glob("*.json") if safe_key(p.stem))

    def wallet_of(self, key: str) -> int:
        """What a player has (START for a player the server never saw: his first world opens his wallet)."""
        account = self.load(key)
        return int(account["wallet"]) if account else START

    def migrate_world(self, world_wallets: dict[str, Any], world_id: str = "") -> list[str]:
        """Worlds saved before the store kept the wallets in their own save (career personal_wallets.balances). A player with no
        account yet gets that money as his account (once); a player who already has one keeps it (no doubling). Returns the keys
        written."""
        written: list[str] = []
        balances = world_wallets.get("balances", {}) if isinstance(world_wallets, dict) else {}
        for key, amount in (balances.items() if isinstance(balances, dict) else []):
            if not safe_key(str(key)) or self.load(str(key)):
                continue
            self.save(str(key), {"wallet": amount, "log": [{"a": _int(amount, 0, MAX_MONEY), "k": "migrated", "n": f"From world {world_id}"[:MAX_NOTE]}],
                                 "assets": [], "world": world_id})
            written.append(str(key))
        return written
