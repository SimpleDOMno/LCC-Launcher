#!/usr/bin/env python3
"""Small standard-library receiver for friends demo-run archives.

The request body is streamed to a temporary file, checked as a ZIP container,
and stored unchanged. Archive contents are never extracted or executed.
"""

from __future__ import annotations

import json
import logging
import hashlib
import ipaddress
import os
import re
import secrets
import string
import tempfile
import threading
import time
import uuid
from collections import deque
import zipfile
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, Callable

try:
    from tools.server.checklist_store import ChecklistError, ChecklistStore
    from tools.server.relay_hub import RelayError, RelayHub, WsConn, accept_key
    from tools.server.world_manager import WORLD_ID_RE, WorldManager
except ModuleNotFoundError:  # run as a script from tools/server
    from checklist_store import ChecklistError, ChecklistStore
    from relay_hub import RelayError, RelayHub, WsConn, accept_key
    from world_manager import WORLD_ID_RE, WorldManager
from urllib.parse import parse_qs, urlsplit

MAX_UPLOAD_BYTES = 200 * 1024 * 1024
DAILY_UPLOAD_LIMIT = 20
DAILY_REGISTRATION_LIMIT = 10
FRIEND_NAME_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$")
RUN_NAME_RE = re.compile(r"^run[0-9]{1,8}$")
MACHINE_HASH_RE = re.compile(r"^[a-f0-9]{64}$")
PC_NAME_MAX_LENGTH = 100
TESTER_ID_ALPHABET = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

# Launcher social features (docs/tech/launcher-social.md)
SOCIAL_MAX_BODY = 8 * 1024
PRESENCE_ONLINE_SECONDS = 60
PRESENCE_STATUSES = ("idle", "in_game", "hosting")
PLATFORMS = ("windows", "linux")  # optional "platform" of a client; absent or unknown = ""; never used to filter
INVITE_TTL_SECONDS = 300
CHAT_RING_SIZE = 200
CHAT_MAX_CHARS = 300
CHAT_PER_SECOND_GAP = 1.0
CHAT_PER_MINUTE = 20
NICKNAME_RE = re.compile(r"^[A-Za-z0-9 _.\-]{3,20}$")
NICKNAME_BLOCKLIST = ("admin", "moderator", "fuck", "shit", "nigg", "cunt", "bitch", "rape", "nazi", "hitler")
VERSION_RE = re.compile(r"^[A-Za-z0-9._+\-]{0,40}$")
# per tester id, per route group: (max events, window seconds)
SOCIAL_RATE_LIMITS = {
    "presence": (20, 60.0),
    "profile": (10, 60.0),
    "invite": (10, 60.0),
    "invite_read": (30, 60.0),
    "answer": (20, 60.0),
    "chat_read": (60, 60.0),
    "session": (60, 60.0),
    "friends": (60, 60.0),
    "punch": (240, 60.0),  # T-1298: rendezvous register/pending/status (a dedicated PunchServer polls twice a second)
    "relay": (30, 60.0),  # T-1298: relay WebSocket connects
}
RELAY_ROUTES = ("/friends/relay/host", "/friends/relay/join")  # T-1298: WebSocket upgrades (relay_hub.py)
FRIEND_REQUEST_TTL_SECONDS = 14 * 86400.0
DEFAULT_MAX_SESSIONS = 4
QUEUE_DROP_SECONDS = 15.0
READY_CLAIM_SECONDS = 60.0
PLAYER_SLOTS = 4
ASSIGN_SECONDS = 60.0
MAX_CHECKLIST_BODY = 64 * 1024
SOCIAL_GET_ROUTES = ("/friends/presence", "/friends/invites", "/friends/chat", "/friends/session/queue",
                    "/friends/sessions", "/friends/queue", "/friends/friends", "/friends/punch/pending",
                    "/friends/relay/status", "/friends/world")
SOCIAL_POST_ROUTES = (
    "/friends/progress", "/friends/presence", "/friends/profile", "/friends/invite", "/friends/invite/answer", "/friends/chat",
    "/friends/session/request", "/friends/session/claim", "/friends/session/end", "/friends/session/cancel",
    "/friends/session/host", "/friends/session/join", "/friends/session/leave", "/friends/queue/join", "/friends/queue/leave",
    "/friends/friend/request", "/friends/friend/answer", "/friends/friend/remove", "/friends/mute", "/friends/unmute",
    "/friends/block", "/friends/unblock", "/friends/settings", "/friends/chat/report", "/friends/punch/register",
    "/friends/world/request",  # T-1305: server worlds (world_manager.py)
)


# T-1063: tutorial progress and badges (docs/tech/launcher-progress.md)
PROGRESS_ROUTE = "/friends/progress"
PROGRESS_MAX_BADGES = 64
PROGRESS_MAX_CHAPTERS = 8
PROGRESS_MAX_LEVEL = 99  # T-1085
PROGRESS_MAX_XP = 100_000_000
PROGRESS_RATE = (30, 60.0)
PROGRESS_ID_RE = re.compile(r"^[a-z0-9_]{1,40}$")
PROGRESS_TIME_RE = re.compile(r"^[0-9TZ:+. -]{0,32}$")
TESTER_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,32}$")


class ProgressStore:
    """Per tester tutorial progress and badges, merged and never lowered: an unlock sent once stays forever.

    The allowlist (badge ids, chapter ids) comes from badges.json next to this script (override: HH_BADGES_JSON).
    Unknown ids are ignored and reported; malformed ids or timestamps are an error.
    """

    def __init__(self, data_dir: Path, clock: Callable[[], float] = time.time, badges_path: Path | None = None) -> None:
        self.path = Path(data_dir) / "progress.json"
        self.clock = clock
        self._lock = threading.Lock()
        self._rate: dict[str, deque] = {}
        path = Path(badges_path) if badges_path else Path(os.environ.get("HH_BADGES_JSON") or Path(__file__).with_name("badges.json"))
        try:
            catalog = json.loads(path.read_text(encoding="utf-8"))
            self.badges = {b["id"]: b for b in catalog["badges"]}
            self.chapters = list(catalog["chapters"])
        except (OSError, ValueError, KeyError, TypeError):
            self.badges, self.chapters = {}, []
        self._data: dict[str, Any] = {}
        try:
            loaded = json.loads(self.path.read_text(encoding="utf-8"))
            if isinstance(loaded, dict):
                self._data = loaded
        except (OSError, ValueError):
            pass

    @property
    def ready(self) -> bool:
        return bool(self.badges and self.chapters)

    def _check_rate(self, tester_id: str) -> None:
        limit, window = PROGRESS_RATE
        now = self.clock()
        events = self._rate.setdefault(tester_id, deque())
        while events and now - events[0] >= window:
            events.popleft()
        if len(events) >= limit:
            raise SocialError(429, "rate limit exceeded")
        events.append(now)

    def _view(self, tester_id: str) -> dict[str, Any]:
        record = self._data.get(tester_id) or {}
        chapters = dict(record.get("chapters", {}))
        return {
            "tester_id": tester_id,
            "tutorial": {"chapters": chapters, "complete": all(c in chapters for c in self.chapters),
                         "chapter_ids": list(self.chapters)},
            "achievements": dict(record.get("achievements", {})),
            "xp": dict(record.get("xp") or {"level": 0, "xp": 0}),  # T-1085
        }

    @staticmethod
    def _clean_xp(raw: Any) -> dict[str, int] | None:
        """T-1085: {"level": 1..99, "xp": >= 0}; None when absent (old launcher), an error when malformed."""
        if raw is None:
            return None
        if not isinstance(raw, dict):
            raise SocialError(400, "invalid xp")
        level, xp = raw.get("level"), raw.get("xp")
        if (isinstance(level, bool) or not isinstance(level, int) or not 1 <= level <= PROGRESS_MAX_LEVEL
                or isinstance(xp, bool) or not isinstance(xp, int) or not 0 <= xp <= PROGRESS_MAX_XP):
            raise SocialError(400, "invalid xp")
        return {"level": level, "xp": xp}

    def _clean(self, raw: Any, allowed: Any, limit: int, what: str) -> tuple[dict[str, str], list[str]]:
        if raw is None:
            return {}, []
        if not isinstance(raw, dict) or len(raw) > limit:
            raise SocialError(400, f"invalid {what}")
        clean: dict[str, str] = {}
        ignored: list[str] = []
        for key, value in raw.items():
            if not isinstance(key, str) or not PROGRESS_ID_RE.match(key):
                raise SocialError(400, f"invalid {what} id")
            if value is True:
                value = ""
            if not isinstance(value, str) or not PROGRESS_TIME_RE.match(value):
                raise SocialError(400, f"invalid {what} time")
            if key in allowed:
                clean[key] = value
            else:
                ignored.append(key)
        return clean, ignored

    @staticmethod
    def _merge(old: dict[str, str], new: dict[str, str]) -> dict[str, str]:
        merged = dict(old)
        for key, value in new.items():
            have = merged.get(key)
            if have is None or (value and (not have or value < have)):
                merged[key] = value
        return merged

    def update(self, tester_id: str, payload: dict[str, Any]) -> dict[str, Any]:
        if not self.ready:
            raise SocialError(503, "progress list is not installed on this server")
        tutorial = payload.get("tutorial")
        if tutorial is not None and not isinstance(tutorial, dict):
            raise SocialError(400, "invalid tutorial")
        chapters, ignored_c = self._clean((tutorial or {}).get("chapters"), self.chapters, PROGRESS_MAX_CHAPTERS, "chapter")
        achievements, ignored_a = self._clean(payload.get("achievements"), self.badges, PROGRESS_MAX_BADGES, "achievement")
        xp = self._clean_xp(payload.get("xp"))
        with self._lock:
            self._check_rate(tester_id)
            record = self._data.setdefault(tester_id, {})
            if xp is not None and xp["xp"] >= int((record.get("xp") or {}).get("xp", 0)):  # never lowered
                record["xp"] = xp
            record["chapters"] = self._merge(record.get("chapters", {}), chapters)
            record["achievements"] = self._merge(record.get("achievements", {}), achievements)
            self._save()
            body = self._view(tester_id)
        body["ignored"] = ignored_c + ignored_a
        return body

    def read(self, requester: str, tester_id: str) -> dict[str, Any]:
        with self._lock:
            self._check_rate(requester)
            return self._view(tester_id)

    def _save(self) -> None:
        self.path.parent.mkdir(parents=True, exist_ok=True)
        temp = self.path.with_name(self.path.name + ".tmp")
        temp.write_text(json.dumps(self._data), encoding="utf-8")
        os.replace(temp, self.path)


class UploadApplication:
    def __init__(
        self,
        keys_path: Path,
        upload_root: Path,
        max_bytes: int = MAX_UPLOAD_BYTES,
        daily_limit: int = DAILY_UPLOAD_LIMIT,
        registration_daily_limit: int = DAILY_REGISTRATION_LIMIT,
        social: "SocialState | None" = None,
    ) -> None:
        self.social = social or SocialState(Path(keys_path).expanduser().parent)
        self.keys_path = Path(keys_path).expanduser()
        self.upload_root = Path(upload_root).expanduser()
        self.max_bytes = max_bytes
        self.daily_limit = daily_limit
        self.registration_daily_limit = registration_daily_limit
        self.rate_ledger_path = self.upload_root / ".upload-limits.json"
        self.registration_ledger_path = self.upload_root / ".registration-limits.json"
        self._lock = threading.Lock()
        self._reserved: dict[tuple[str, str, str], int] = {}
        self.worlds: "WorldManager | None" = None  # T-1305 (make_world_manager)

    def world_call(self, tester_id: str, payload: dict[str, Any] | None) -> dict[str, Any]:
        """T-1305: POST /friends/world/request {"players": 2|4, "fresh": bool, "world": "<id>"} (Co-op Play, or join a
        friend's world by id) and GET /friends/world (poll). Answers {"status": "starting" | "ready" | "full" | "stopped" |
        "none" | "unknown_world", "world", "session" (join spec when ready), ...}. 404 when this server runs no worlds,
        so an older launcher flow (listen server on the player's PC) stays the fallback."""
        if self.worlds is None:
            raise SocialError(404, "this server runs no worlds")
        # owner 2026-11-25: at most server_max_players on the server at one time (any mix of worlds); a player who already
        # holds a seat in a running world (a re-request, a poll) never counts twice.
        if payload is not None and not self.social.world_seated(tester_id):
            in_use = self.worlds.players_in_use(self.social.world_seats())
            limit = int(self.worlds.cfg["server_max_players"])
            if in_use >= limit:
                self.worlds.log(f"refused tester={tester_id} reason=server_full players={in_use} limit={limit}")
                return {"status": "full", "players": in_use, "server_max_players": limit}
        if payload is None:
            reply = self.worlds.status(tester_id)
        else:
            players = payload.get("players")
            players = players if isinstance(players, int) and not isinstance(players, bool) else None
            world = payload.get("world")
            # T-1321: the game names its version (and protocol): a world of another version answers version_mismatch at once
            # (nothing started); the launcher and older games send none and are never refused here
            version = payload.get("version") if isinstance(payload.get("version"), str) else ""
            protocol = payload.get("protocol") if isinstance(payload.get("protocol"), int) else 0
            if isinstance(world, str) and world:
                reply = self.worlds.join(tester_id, world, version, protocol)
            else:
                reply = self.worlds.request(tester_id, players, payload.get("fresh") is True, version, protocol)
        if reply.get("status") == "ready":
            view = self.social.world_take_slot(tester_id, reply["world"])
            if view is None:
                return {**reply, "status": "world_full"}
            reply["session_view"] = view
        return reply

    def world_wan(self, code: Any) -> dict[str, Any]:
        """T-1312: {"running", "ready", "port", "endpoint"} when `code` is a server world running on this machine (its
        punch / relay code is the world id), else {} (the code belongs to a PC-hosted game or nothing)."""
        if self.worlds is None or not isinstance(code, str) or not WORLD_ID_RE.match(code):
            return {}
        info = self.worlds.wan_info(code)
        return info if info.get("running") else {}

    def lookup_friend_key(self, key: str) -> tuple[str | None, bool]:
        with self._lock:
            try:
                records = self._read_friend_records()
                entry = records.get(key)
                if isinstance(entry, str):
                    return entry, False  # T-851 manual keys remain valid.
                if not isinstance(entry, dict):
                    return None, False
                if entry.get("blocked") is True:
                    return None, True
                tester_id = entry.get("id")
                if not isinstance(tester_id, str) or not FRIEND_NAME_RE.fullmatch(tester_id):
                    return None, False
                entry["last_seen"] = self._utc_now()
                self._write_friend_records(records)
                return tester_id, False
            except (OSError, json.JSONDecodeError):
                return None, False

    def known_tester_ids(self) -> set[str]:
        with self._lock:
            try:
                records = self._read_friend_records()
            except (OSError, json.JSONDecodeError):
                return set()
        ids: set[str] = set()
        for entry in records.values():
            if isinstance(entry, str):
                ids.add(entry)
            elif isinstance(entry, dict) and entry.get("blocked") is not True and isinstance(entry.get("id"), str):
                ids.add(entry["id"])
        return ids

    def friend_for_key(self, key: str) -> str | None:
        return self.lookup_friend_key(key)[0]

    def register(self, machine_hash: str, pc_name: str, client_ip: str) -> tuple[int, dict[str, str]]:
        if not MACHINE_HASH_RE.fullmatch(machine_hash):
            return 400, {"error": "invalid machine hash"}
        if not pc_name or len(pc_name) > PC_NAME_MAX_LENGTH or any(ord(char) < 32 for char in pc_name):
            return 400, {"error": "invalid PC name"}
        try:
            normalized_ip = ipaddress.ip_address(client_ip).compressed
        except ValueError:
            return 400, {"error": "invalid client address"}

        with self._lock:
            try:
                records = self._read_friend_records()
                for key, entry in records.items():
                    if not isinstance(entry, dict) or entry.get("machine_hash") != machine_hash:
                        continue
                    if entry.get("blocked") is True:
                        return 403, {"error": "registration blocked"}
                    tester_id = entry.get("id")
                    if not isinstance(tester_id, str) or not FRIEND_NAME_RE.fullmatch(tester_id):
                        return 503, {"error": "registration record is invalid"}
                    entry["pc_name"] = pc_name
                    entry["last_seen"] = self._utc_now()
                    self._write_friend_records(records)
                    return 200, {"key": key, "tester_id": tester_id}

                ip_hash = hashlib.sha256(f"friends-registration-ip-v1:{normalized_ip}".encode("utf-8")).hexdigest()
                today = datetime.now(timezone.utc).strftime("%Y-%m-%d")
                ledger = self._read_registration_ledger()
                daily = ledger.setdefault(today, {})
                if int(daily.get(ip_hash, 0)) >= self.registration_daily_limit:
                    return 429, {"error": "daily registration limit reached"}

                key = secrets.token_hex(32)
                while key in records:
                    key = secrets.token_hex(32)
                used_ids = {entry.get("id") for entry in records.values() if isinstance(entry, dict)}
                tester_id = self._new_tester_id(used_ids)
                now = self._utc_now()
                records[key] = {
                    "id": tester_id,
                    "machine_hash": machine_hash,
                    "pc_name": pc_name,
                    "first_seen": now,
                    "last_seen": now,
                    "blocked": False,
                }
                daily[ip_hash] = int(daily.get(ip_hash, 0)) + 1
                self._write_registration_ledger(ledger)
                self._write_friend_records(records)
            except (OSError, json.JSONDecodeError, TypeError, ValueError):
                return 503, {"error": "registration storage unavailable"}
        return 201, {"key": key, "tester_id": tester_id}

    @staticmethod
    def _utc_now() -> str:
        return datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")

    @staticmethod
    def _new_tester_id(used_ids: set[Any]) -> str:
        for _ in range(1000):
            suffix = "".join(secrets.choice(TESTER_ID_ALPHABET) for _ in range(4))
            candidate = f"HH-{suffix}"
            if candidate not in used_ids:
                return candidate
        raise OSError("tester ID space is temporarily exhausted")

    def _read_friend_records(self) -> dict[str, Any]:
        try:
            data: Any = json.loads(self.keys_path.read_text(encoding="utf-8"))
        except FileNotFoundError:
            return {}
        if not isinstance(data, dict):
            raise OSError("friend key store is malformed")
        return data

    def _write_friend_records(self, records: dict[str, Any]) -> None:
        self._write_json_atomically(self.keys_path, records, ".friend-keys-")

    def _read_registration_ledger(self) -> dict[str, dict[str, int]]:
        try:
            data: Any = json.loads(self.registration_ledger_path.read_text(encoding="utf-8"))
        except FileNotFoundError:
            return {}
        if not isinstance(data, dict):
            raise OSError("registration rate ledger is malformed")
        return data

    def _write_registration_ledger(self, ledger: dict[str, dict[str, int]]) -> None:
        self._write_json_atomically(self.registration_ledger_path, ledger, ".registration-limits-")

    @staticmethod
    def _write_json_atomically(path: Path, data: dict[str, Any], prefix: str) -> None:
        path.parent.mkdir(parents=True, exist_ok=True)
        fd, temp_name = tempfile.mkstemp(prefix=prefix, dir=str(path.parent))
        try:
            with os.fdopen(fd, "w", encoding="utf-8") as output:
                json.dump(data, output, separators=(",", ":"))
                output.write("\n")
                output.flush()
                os.fsync(output.fileno())
            os.replace(temp_name, path)
        finally:
            try:
                os.unlink(temp_name)
            except FileNotFoundError:
                pass

    def safe_friend_directory(self, friend: str) -> Path | None:
        root = self.upload_root.resolve()
        directory = self.upload_root / friend
        try:
            directory.mkdir(parents=True, exist_ok=True)
            resolved = directory.resolve(strict=True)
            if os.path.commonpath((str(root), str(resolved))) != str(root):
                return None
            if resolved == root:
                return None
            return resolved
        except (OSError, ValueError):
            return None

    def reserve(self, key: str, today: str, run_name: str) -> bool:
        key_id = hashlib.sha256(key.encode("utf-8")).hexdigest()
        reservation = (key_id, today, run_name)
        with self._lock:
            ledger = self._read_rate_ledger()
            saved_runs = set(ledger.get(key_id, {}).get(today, []))
            active_runs = {
                reserved_run
                for (reserved_key, reserved_day, reserved_run), count in self._reserved.items()
                if reserved_key == key_id and reserved_day == today and count > 0
            }
            is_retry = run_name in saved_runs or run_name in active_runs
            active = len(active_runs - saved_runs)
            if not is_retry and len(saved_runs) + active >= self.daily_limit:
                return False
            self._reserved[reservation] = self._reserved.get(reservation, 0) + 1
            return True

    def release(self, key: str, today: str, run_name: str) -> None:
        reservation = (hashlib.sha256(key.encode("utf-8")).hexdigest(), today, run_name)
        with self._lock:
            active = self._reserved.get(reservation, 0)
            if active <= 1:
                self._reserved.pop(reservation, None)
            else:
                self._reserved[reservation] = active - 1

    def store_reserved(self, key: str, today: str, run_name: str, temp: Path, target: Path) -> None:
        # Keep reservation accounting and visible final names in one critical section.
        key_id = hashlib.sha256(key.encode("utf-8")).hexdigest()
        with self._lock:
            ledger = self._read_rate_ledger()
            key_days = ledger.setdefault(key_id, {})
            saved_runs = set(key_days.get(today, []))
            saved_runs.add(run_name)
            key_days[today] = sorted(saved_runs)
            self._write_rate_ledger(ledger)
            os.replace(temp, target)
            active = self._reserved.get((key_id, today, run_name), 0)
            if active <= 1:
                self._reserved.pop((key_id, today, run_name), None)
            else:
                self._reserved[(key_id, today, run_name)] = active - 1

    def _read_rate_ledger(self) -> dict[str, dict[str, list[str]]]:
        if not self.rate_ledger_path.exists():
            return {}
        data = json.loads(self.rate_ledger_path.read_text(encoding="utf-8"))
        if not isinstance(data, dict):
            raise OSError("upload quota ledger is malformed")
        return data

    def _write_rate_ledger(self, ledger: dict[str, dict[str, list[str]]]) -> None:
        self.rate_ledger_path.parent.mkdir(parents=True, exist_ok=True)
        fd, temp_name = tempfile.mkstemp(prefix=".upload-limits-", dir=str(self.rate_ledger_path.parent))
        try:
            with os.fdopen(fd, "w", encoding="utf-8") as output:
                json.dump(ledger, output, separators=(",", ":"))
                output.flush()
                os.fsync(output.fileno())
            os.replace(temp_name, self.rate_ledger_path)
        finally:
            try:
                os.unlink(temp_name)
            except FileNotFoundError:
                pass


class SocialError(Exception):
    def __init__(self, status: int, message: str) -> None:
        super().__init__(message)
        self.status = status
        self.message = message


class SocialState:
    """Presence, profiles, invites and tester chat. All methods are thread safe.

    `clock` returns epoch seconds and can be injected by tests. Chat text is only
    written to disk when channel == "testing"; production keeps it in memory.
    """

    def __init__(self, data_dir: Path, channel: str = "testing", clock: Callable[[], float] = time.time) -> None:
        self.data_dir = Path(data_dir)
        self.channel = "production" if channel == "production" else "testing"
        self.clock = clock
        self.profiles_path = self.data_dir / "profiles.json"
        self.friends_path = self.data_dir / "friends.json"
        self.chat_ring_path = self.data_dir / "chat-ring.json"
        self.chat_log_dir = self.data_dir / "chat-logs"
        self._lock = threading.Lock()
        self._presence: dict[str, dict[str, Any]] = {}
        self._invites: dict[str, dict[str, Any]] = {}
        self._answers: dict[str, list[dict[str, Any]]] = {}
        self._rate: dict[tuple[str, str], deque] = {}
        self._chat_times: dict[str, deque] = {}
        self._chat: deque = deque(maxlen=CHAT_RING_SIZE)
        self.config_path = self.data_dir / "server-config.json"
        self._sessions: dict[str, dict[str, Any]] = {}
        self._queue: list[dict[str, Any]] = []
        self._wait: list[dict[str, Any]] = []
        self._closed: dict[str, list[dict[str, Any]]] = {}
        self._seq = 0
        self._punch: dict[str, dict[str, float]] = {}  # T-1291: punch code -> {"ip:port": registered-at}
        self.world_member_hook: Callable[[str, str], None] | None = None  # T-1305: WorldManager.add_member
        self._profiles: dict[str, dict[str, Any]] = self._load_profiles()
        self._fr = self._load_friends()
        if self.chat_logged:
            self._load_ring()

    @property
    def chat_logged(self) -> bool:
        return self.channel == "testing"

    def _load_profiles(self) -> dict[str, dict[str, Any]]:
        try:
            data = json.loads(self.profiles_path.read_text(encoding="utf-8"))
        except (OSError, json.JSONDecodeError):
            return {}
        return data if isinstance(data, dict) else {}

    def _load_ring(self) -> None:
        try:
            data = json.loads(self.chat_ring_path.read_text(encoding="utf-8"))
            for item in data.get("messages", [])[-CHAT_RING_SIZE:]:
                self._chat.append(item)
            self._seq = int(data.get("seq", 0))
        except (OSError, json.JSONDecodeError, AttributeError, TypeError, ValueError):
            self._chat.clear()
            self._seq = 0

    @staticmethod
    def _iso_of(seconds: float) -> str:
        return datetime.fromtimestamp(seconds, timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")

    def _iso(self) -> str:
        return self._iso_of(self.clock())

    def _check_rate(self, tester_id: str, group: str) -> None:
        limit, window = SOCIAL_RATE_LIMITS[group]
        now = self.clock()
        events = self._rate.setdefault((tester_id, group), deque())
        while events and now - events[0] >= window:
            events.popleft()
        if len(events) >= limit:
            raise SocialError(429, "rate limit exceeded")
        events.append(now)

    def _nickname_of(self, tester_id: str) -> str:
        profile = self._profiles.get(tester_id)
        if isinstance(profile, dict) and isinstance(profile.get("nickname"), str):
            return profile["nickname"]
        return tester_id

    def _expire(self) -> None:
        now = self.clock()
        for invite_id in [i for i, v in self._invites.items() if v["expires"] <= now]:
            del self._invites[invite_id]
        for tester_id in [t for t, v in self._presence.items() if now - v["seen"] > PRESENCE_ONLINE_SECONDS * 5]:
            del self._presence[tester_id]
        for session in [s for s in self._sessions.values() if s.get("kind") == "hosted"]:
            seen = max(self._presence.get(session["owner"], {}).get("seen", 0), session["created"])
            if now - seen > PRESENCE_ONLINE_SECONDS:
                self._close(session)

    # presence
    def heartbeat(self, tester_id: str, payload: dict[str, Any]) -> dict[str, Any]:
        status = payload.get("status", "idle")
        if status not in PRESENCE_STATUSES:
            raise SocialError(400, "invalid status")
        versions = {}
        for field in ("game_version", "launcher_version"):
            value = payload.get(field, "")
            if not isinstance(value, str) or not VERSION_RE.fullmatch(value):
                raise SocialError(400, f"invalid {field}")
            versions[field] = value
        platform = payload.get("platform", "")
        if platform not in PLATFORMS:
            platform = ""  # older clients send none; never reject or filter by platform
        session = payload.get("session")
        if session is not None and not isinstance(session, dict):
            raise SocialError(400, "invalid session")
        with self._lock:
            self._check_rate(tester_id, "presence")
            self._expire()
            self._presence[tester_id] = {
                "status": status, "seen": self.clock(), "session": session, "platform": platform, **versions,
            }
        return {"ok": True, "online_window_seconds": PRESENCE_ONLINE_SECONDS}

    def online(self, tester_id: str) -> list[dict[str, Any]]:
        with self._lock:
            self._check_rate(tester_id, "chat_read")
            now = self.clock()
            self._expire()
            result = []
            for other, record in sorted(self._presence.items()):
                if now - record["seen"] > PRESENCE_ONLINE_SECONDS:
                    continue
                if self._is_blocked(other, tester_id) or self._is_blocked(tester_id, other):
                    continue
                result.append({
                    "tester_id": other,
                    "nickname": self._nickname_of(other),
                    "status": record["status"],
                    "game_version": record["game_version"],
                    "platform": record.get("platform", ""),
                    "last_seen": self._iso_of(record["seen"]),
                })
            return result

    # profile
    @staticmethod
    def validate_nickname(raw: Any) -> str:
        if not isinstance(raw, str):
            raise SocialError(400, "nickname must be text")
        nickname = raw.strip()
        if not 3 <= len(nickname) <= 20:
            raise SocialError(400, "nickname must be 3-20 characters")
        if not NICKNAME_RE.fullmatch(nickname):
            raise SocialError(400, "nickname may only use letters, digits, space and _ - .")
        folded = nickname.lower().replace(" ", "")
        if any(word in folded for word in NICKNAME_BLOCKLIST):
            raise SocialError(400, "nickname is not allowed")
        return nickname

    def set_nickname(self, tester_id: str, raw: Any) -> dict[str, Any]:
        nickname = self.validate_nickname(raw)
        with self._lock:
            self._check_rate(tester_id, "profile")
            for other, profile in self._profiles.items():
                if other != tester_id and isinstance(profile, dict) \
                        and str(profile.get("nickname", "")).lower() == nickname.lower():
                    raise SocialError(409, "nickname is already taken")
            updated = dict(self._profiles)
            updated[tester_id] = {"nickname": nickname, "updated": self._iso()}
            try:
                UploadApplication._write_json_atomically(self.profiles_path, updated, ".profiles-")
            except OSError:
                raise SocialError(503, "profile storage unavailable")
            self._profiles = updated
        return {"ok": True, "tester_id": tester_id, "nickname": nickname}

    # invites
    def create_invite(self, tester_id: str, payload: dict[str, Any], known_ids: set[str]) -> dict[str, Any]:
        target = payload.get("to")
        join = payload.get("join")
        if payload.get("from") != tester_id:
            raise SocialError(403, "from must be your own tester id")
        if not isinstance(target, str) or target not in known_ids:
            raise SocialError(404, "unknown tester")
        if target == tester_id:
            raise SocialError(400, "cannot invite yourself")
        if not isinstance(join, dict):
            raise SocialError(400, "join must be an object")
        with self._lock:
            self._check_rate(tester_id, "invite")
            self._expire()
            self._tick()
            self._check_contact(tester_id, target)
            pending = sum(1 for v in self._invites.values() if v["to"] == target and v["from"] == tester_id)
            if pending >= 3:
                raise SocialError(429, "too many pending invites for that tester")
            ttl = self.invite_ttl()
            invite_id = uuid.uuid4().hex
            extra: dict[str, Any] = {}
            session = self._session_of(tester_id)
            if session is not None:
                if self._slot_of(session, target) is not None:
                    raise SocialError(409, "that tester already has a slot in your session")
                slot = next((x for x in session["slots"] if x["state"] == "free"), None)
                if slot is None:
                    raise SocialError(409, "your session has no free slot")
                slot.update({"state": "reserved", "tester_id": target, "invite_id": invite_id,
                             "reserved_until": self.clock() + ttl})
                join = self._spec(session)
                extra = {"session": session["id"], "slot": session["slots"].index(slot) + 1}
            self._invites[invite_id] = {
                "id": invite_id, "from": tester_id, "to": target, "join": join,
                "created": self._iso(), "expires": self.clock() + ttl, "fetched": False,
                "session": extra.get("session"),
            }
        return {"ok": True, "id": invite_id, "expires_in": ttl, **extra}

    def take_invites(self, tester_id: str) -> dict[str, Any]:
        with self._lock:
            self._check_rate(tester_id, "invite_read")
            self._expire()
            invites = []
            for invite in self._invites.values():
                if invite["to"] == tester_id and not invite["fetched"]:
                    invite["fetched"] = True
                    invites.append({
                        "id": invite["id"], "from": invite["from"],
                        "nickname": self._nickname_of(invite["from"]),
                        "game_version": self._presence.get(invite["from"], {}).get("game_version", ""),
                        "platform": self._presence.get(invite["from"], {}).get("platform", ""),
                        "join": invite["join"], "created": invite["created"],
                    })
            answers = self._answers.pop(tester_id, [])
            closed = self._closed.pop(tester_id, [])
            requests = self.new_friend_requests(tester_id)
            if requests:
                self._save_friends()
        return {"invites": invites, "answers": answers, "closed": closed, "friend_requests": requests}

    def answer_invite(self, tester_id: str, payload: dict[str, Any]) -> dict[str, Any]:
        invite_id = payload.get("id")
        accept = payload.get("accept")
        if not isinstance(invite_id, str) or not isinstance(accept, bool):
            raise SocialError(400, "id and accept are required")
        with self._lock:
            self._check_rate(tester_id, "answer")
            self._tick()
            invite = self._invites.get(invite_id)
            if invite is None or invite["to"] != tester_id:
                raise SocialError(404, "invite not found or expired")
            del self._invites[invite_id]
            session = self._sessions.get(invite.get("session") or "")
            slot = next((x for x in session["slots"] if x.get("invite_id") == invite_id), None) if session else None
            if slot is not None:
                if accept:
                    self._take(session, slot, tester_id)
                    if session.get("kind") == "world":
                        self._world_member(tester_id, session["id"])
                else:
                    self._free(slot)
                self._tick()
            queue = self._answers.setdefault(invite["from"], [])
            queue.append({"id": invite_id, "from": tester_id, "nickname": self._nickname_of(tester_id), "accept": accept})
            del queue[:-20]
        return {"ok": True}


    # capacity and queue (sessions are registered via these endpoints until D-45)
    def invite_ttl(self) -> float:
        try:
            value = json.loads(self.config_path.read_text(encoding="utf-8")).get("invite_ttl_seconds")
            if isinstance(value, (int, float)) and not isinstance(value, bool) and value > 0:
                return value
        except (OSError, json.JSONDecodeError, AttributeError):
            pass
        return INVITE_TTL_SECONDS

    def max_sessions(self) -> int:
        try:
            value = json.loads(self.config_path.read_text(encoding="utf-8")).get("max_sessions")
            if isinstance(value, int) and not isinstance(value, bool) and value >= 0:
                return value
        except (OSError, json.JSONDecodeError, AttributeError):
            pass
        return DEFAULT_MAX_SESSIONS

    def _server_count(self) -> int:
        return sum(1 for s in self._sessions.values() if s.get("kind", "server") == "server")

    def _close(self, session: dict[str, Any]) -> None:
        """Remove a session; guests with a slot or reservation get a 'closed' notice."""
        self._sessions.pop(session["id"], None)
        for slot in session["slots"]:
            guest = slot.get("tester_id")
            if slot["state"] != "free" and guest and guest != session["owner"]:
                self._closed.setdefault(guest, []).append({
                    "session": session["id"], "host_tester_id": session["owner"],
                    "nickname": self._nickname_of(session["owner"])})
                del self._closed[guest][:-20]
        for invite_id in [i for i, v in self._invites.items() if v.get("session") == session["id"]]:
            del self._invites[invite_id]

    def host_session(self, tester_id: str, payload: dict[str, Any]) -> dict[str, Any]:
        """Register (or refresh) a listen-server session hosted by the tester."""
        join = payload.get("join")
        if not isinstance(join, dict) or not join or len(json.dumps(join)) > 1024:
            raise SocialError(400, "join must be a non-empty object")
        with self._lock:
            self._check_rate(tester_id, "session")
            self._tick()
            bots = self._bots_of(payload)
            for session in list(self._sessions.values()):
                if session["owner"] == tester_id and session.get("kind") == "hosted":
                    session["join"] = join
                    session["bots"] = bots
                    if payload.get("platform") in PLATFORMS:
                        session["platform"] = payload["platform"]
                    return {"ok": True, "session": self._session_view(session)}
            for other in list(self._sessions.values()):
                slot = self._slot_of(other, tester_id)
                if slot is not None and slot["state"] == "taken":
                    self._free(slot)
                    self._drop_if_empty(other)
            entry = self._wait_entry(tester_id)
            if entry is not None:
                self._wait.remove(entry)
            session = self._new_session(tester_id, "active")
            session["kind"] = "hosted"
            session["join"] = join
            session["bots"] = bots
            session["platform"] = payload.get("platform") if payload.get("platform") in PLATFORMS else ""
            self._tick()
            return {"ok": True, "session": self._session_view(session)}

    @staticmethod
    def _bots_of(payload: dict[str, Any]) -> int:
        """T-1324: the hired bots a PC host reports with session/host (old launchers send none: 0)."""
        value = payload.get("bots", 0)
        if isinstance(value, bool) or not isinstance(value, int):
            return 0
        return max(0, min(value, PLAYER_SLOTS // 2))

    def _new_session(self, owner: str, state: str) -> dict[str, Any]:
        while True:
            code = "".join(secrets.choice(TESTER_ID_ALPHABET) for _ in range(6))
            if code not in self._sessions:
                break
        slots = [{"state": "taken", "tester_id": owner}] + [{"state": "free"} for _ in range(PLAYER_SLOTS - 1)]
        session = {"id": code, "owner": owner, "state": state, "created": self.clock(), "slots": slots,
                   "kind": "server"}
        self._sessions[code] = session
        return session

    @staticmethod
    def _spec(session: dict[str, Any]) -> dict[str, Any]:
        if session.get("kind") in ("hosted", "world"):  # T-1305: a server world's spec carries its endpoints
            return dict(session["join"])
        return {"type": "server", "session": session["id"]}

    def _advance(self) -> None:
        now = self.clock()
        for entry in [e for e in self._queue if e.get("session")]:
            if entry["deadline"] <= now:
                self._sessions.pop(entry["session"], None)
                self._queue.remove(entry)
        for entry in [e for e in self._queue if not e.get("session") and now - e["last_poll"] > QUEUE_DROP_SECONDS]:
            self._queue.remove(entry)
        limit = self.max_sessions()
        for entry in self._queue:
            if entry.get("session"):
                continue
            if self._server_count() >= limit:
                break
            entry["session"] = self._new_session(entry["tester_id"], "reserved")["id"]
            entry["deadline"] = now + READY_CLAIM_SECONDS

    def _queue_status(self, entry: dict[str, Any] | None) -> dict[str, Any]:
        if entry is None:
            return {"status": "none"}
        if entry.get("session"):
            return {"status": "ready", "session": self._spec(self._sessions[entry["session"]]),
                    "claim_seconds": max(0, int(entry["deadline"] - self.clock()))}
        waiting = [e for e in self._queue if not e.get("session")]
        return {"status": "queued", "position": waiting.index(entry) + 1}

    def _entry_of(self, tester_id: str) -> dict[str, Any] | None:
        return next((e for e in self._queue if e["tester_id"] == tester_id), None)

    def request_session(self, tester_id: str, payload: dict[str, Any]) -> dict[str, Any]:
        kind = payload.get("kind")
        join = payload.get("join")
        if kind not in ("new", "join"):
            raise SocialError(400, "kind must be new or join")
        if join is not None and not isinstance(join, dict):
            raise SocialError(400, "join must be an object")
        with self._lock:
            self._check_rate(tester_id, "session")
            self._advance()
            if kind == "join":
                code = (join or {}).get("session")
                session = self._sessions.get(code) if isinstance(code, str) else None
                if session is None or session["state"] != "active":
                    raise SocialError(404, "session not found")
                if session.get("kind") == "world":  # T-1305: the joiner becomes a member (rejoin -> same world)
                    self._world_member(tester_id, session["id"])
                return {"status": "started", "session": self._spec(session)}
            entry = self._entry_of(tester_id)
            if entry is not None:
                entry["last_poll"] = self.clock()
                return self._queue_status(entry)
            if self._server_count() < self.max_sessions() and not self._queue:
                return {"status": "started", "session": self._spec(self._new_session(tester_id, "active"))}
            entry = {"tester_id": tester_id, "last_poll": self.clock()}
            self._queue.append(entry)
            return self._queue_status(entry)

    def queue_status(self, tester_id: str) -> dict[str, Any]:
        with self._lock:
            self._check_rate(tester_id, "session")
            self._advance()
            entry = self._entry_of(tester_id)
            if entry is not None:
                entry["last_poll"] = self.clock()
            return self._queue_status(entry)

    def claim_session(self, tester_id: str) -> dict[str, Any]:
        with self._lock:
            self._check_rate(tester_id, "session")
            self._advance()
            entry = self._entry_of(tester_id)
            if entry is None or not entry.get("session"):
                raise SocialError(404, "no session is ready for you")
            session = self._sessions[entry["session"]]
            session["state"] = "active"
            self._queue.remove(entry)
            return {"status": "started", "session": self._spec(session)}

    def end_session(self, tester_id: str, code: Any) -> dict[str, Any]:
        if not isinstance(code, str):
            raise SocialError(400, "session is required")
        with self._lock:
            self._check_rate(tester_id, "session")
            target = self._sessions.get(code)
            if target is None:
                raise SocialError(404, "session not found")
            if target.get("kind") == "hosted":
                if target["owner"] != tester_id:
                    raise SocialError(403, "only the host can end a hosted session")
                self._close(target)
            else:
                self._sessions.pop(code, None)
            self._tick()
            return {"ok": True, "active_sessions": self._server_count(), "max_sessions": self.max_sessions()}

    # session slots, reservations and the player wait queue
    def _tick(self) -> None:
        self._expire()
        self._advance()
        self._sync_slots()

    @staticmethod
    def _free(slot: dict[str, Any]) -> None:
        slot.clear()
        slot["state"] = "free"

    def _slot_of(self, session: dict[str, Any], tester_id: str) -> dict[str, Any] | None:
        return next((x for x in session["slots"] if x["state"] != "free" and x.get("tester_id") == tester_id), None)

    def _session_of(self, tester_id: str) -> dict[str, Any] | None:
        """The active session in which the tester holds a taken slot."""
        for session in self._sessions.values():
            slot = self._slot_of(session, tester_id)
            if session["state"] == "active" and slot is not None and slot["state"] == "taken":
                return session
        return None

    def _wait_entry(self, tester_id: str) -> dict[str, Any] | None:
        return next((e for e in self._wait if e["tester_id"] == tester_id), None)

    def _take(self, session: dict[str, Any], slot: dict[str, Any], tester_id: str) -> None:
        slot.clear()
        slot.update({"state": "taken", "tester_id": tester_id})
        entry = self._wait_entry(tester_id)
        if entry is not None:
            self._wait.remove(entry)

    def _sync_slots(self) -> None:
        now = self.clock()
        for session in self._sessions.values():
            for slot in session["slots"]:
                if slot["state"] != "reserved":
                    continue
                if slot.get("invite_id"):
                    if slot["invite_id"] not in self._invites:
                        self._free(slot)
                elif slot["reserved_until"] <= now:
                    entry = self._wait_entry(slot["tester_id"])
                    if entry is not None:
                        self._wait.remove(entry)
                    self._free(slot)
        self._wait[:] = [e for e in self._wait if e.get("session") or now - e["last_poll"] <= QUEUE_DROP_SECONDS]
        for entry in self._wait:
            if entry.get("session") and entry["session"] not in self._sessions:
                entry.pop("session")
        for entry in self._wait:
            if entry.get("session"):
                continue
            target = next(((s, x) for s in self._sessions.values() if s["state"] == "active"
                           for x in s["slots"] if x["state"] == "free"), None)
            if target is None:
                break
            session, slot = target
            slot.update({"state": "reserved", "tester_id": entry["tester_id"],
                         "reserved_until": now + ASSIGN_SECONDS})
            entry["session"] = session["id"]

    def _drop_if_empty(self, session: dict[str, Any]) -> None:
        if session.get("kind") == "world":
            return  # T-1305: a server world lives as long as its process (the world manager closes it on exit)
        if session.get("kind") == "hosted":
            if self._slot_of(session, session["owner"]) is None:
                self._close(session)
            return
        taken = [x for x in session["slots"] if x["state"] == "taken"]
        if taken:
            session["owner"] = taken[0]["tester_id"]
            return
        self._sessions.pop(session["id"], None)
        for invite_id in [i for i, v in self._invites.items() if v.get("session") == session["id"]]:
            del self._invites[invite_id]

    @staticmethod
    def bot_slots(session: dict[str, Any]) -> int:
        """T-1324 (owner 2026-11-26): how many of the session's free slots a hired bot fills: at most half of the slots and
        never a slot a player holds or a reserved one."""
        free = sum(1 for x in session["slots"] if x["state"] == "free")
        return max(0, min(int(session.get("bots", 0) or 0), len(session["slots"]) // 2, free))

    def _session_view(self, session: dict[str, Any]) -> dict[str, Any]:
        now = self.clock()
        slots = []
        bots_left = self.bot_slots(session)
        free_seen = sum(1 for x in session["slots"] if x["state"] == "free")
        for slot in session["slots"]:
            view: dict[str, Any] = {"state": slot["state"], "kind": "free" if slot["state"] == "free" else "player"}
            if slot["state"] != "free":
                view["tester_id"] = slot["tester_id"]
                view["nickname"] = self._nickname_of(slot["tester_id"])
            else:
                # T-1324: bots take the LAST free slots; the state stays "free" (a joining player takes the slot and the bot
                # leaves; launchers older than 1.7.3 see a plain free slot)
                if free_seen <= bots_left:
                    view["kind"] = "bot"
                    view["nickname"] = "BOT"
                free_seen -= 1
            if slot["state"] == "reserved":
                view["reserved_seconds"] = max(0, int(slot["reserved_until"] - now))
            slots.append(view)
        extra = {"join": dict(session["join"])} if session.get("kind") in ("hosted", "world") else {}
        owner_presence = self._presence.get(session["owner"], {})
        platform = session.get("platform") or owner_presence.get("platform", "")
        return {**extra, "kind": session.get("kind", "server"), "session": session["id"], "host_tester_id": session["owner"],
                "host_nickname": self._nickname_of(session["owner"]), "slots": slots,
                "platform": platform, "game_version": owner_presence.get("game_version", ""),
                "free_slots": sum(1 for x in session["slots"] if x["state"] == "free"),
                "bots": self.bot_slots(session), "max_bots": len(session["slots"]) // 2}

    def list_sessions(self, tester_id: str) -> dict[str, Any]:
        with self._lock:
            self._check_rate(tester_id, "session")
            self._tick()
            sessions = [self._session_view(s) for s in self._sessions.values() if s["state"] == "active"]
        return {"sessions": sessions, "max_sessions": self.max_sessions()}

    def join_session(self, tester_id: str, payload: dict[str, Any]) -> dict[str, Any]:
        code = payload.get("session")
        player = payload.get("player", tester_id)
        if not isinstance(code, str) or not isinstance(player, str) or not player:
            raise SocialError(400, "session is required")
        with self._lock:
            self._check_rate(tester_id, "session")
            self._tick()
            session = self._sessions.get(code)
            if session is None or session["state"] != "active":
                raise SocialError(404, "session not found")
            slot = self._slot_of(session, player)
            if session.get("kind") == "hosted" and player != session["owner"]:
                self._check_contact(player, session["owner"])
            if slot is None:
                slot = next((x for x in session["slots"] if x["state"] == "free"), None)
                if slot is None:
                    raise SocialError(409, "no free slot")
            for other in list(self._sessions.values()):
                if other is not session:
                    other_slot = self._slot_of(other, player)
                    if other_slot is not None and other_slot["state"] == "taken":
                        self._free(other_slot)
                        self._drop_if_empty(other)
            for invite_id in [i for i, v in self._invites.items() if v["to"] == player and v.get("session") == code]:
                del self._invites[invite_id]
            self._take(session, slot, player)
            if session.get("kind") == "world":
                self._world_member(player, code)
            self._tick()
            return {"ok": True, "session": self._session_view(session)}

    def leave_session(self, tester_id: str, payload: dict[str, Any]) -> dict[str, Any]:
        player = payload.get("player", tester_id)
        if not isinstance(player, str) or not player:
            raise SocialError(400, "invalid player")
        with self._lock:
            self._check_rate(tester_id, "session")
            self._tick()
            for session in list(self._sessions.values()):
                slot = self._slot_of(session, player)
                if slot is None:
                    continue
                if slot.get("invite_id"):
                    self._invites.pop(slot["invite_id"], None)
                if session.get("kind") == "hosted" and session["owner"] == player:
                    self._close(session)
                    self._tick()
                    return {"ok": True, "closed": True}
                self._free(slot)
                self._drop_if_empty(session)
                self._tick()
                return {"ok": True}
            raise SocialError(404, "not in a session")

    def _wait_status(self, tester_id: str) -> dict[str, Any]:
        entry = self._wait_entry(tester_id)
        if entry is None:
            return {"status": "none"}
        if entry.get("session"):
            session = self._sessions[entry["session"]]
            slot = self._slot_of(session, tester_id)
            return {"status": "assigned", "session": self._spec(session), "session_id": session["id"],
                    "kind": session.get("kind", "server"),
                    "claim_seconds": max(0, int(slot["reserved_until"] - self.clock())) if slot else 0}
        waiting = [e for e in self._wait if not e.get("session")]
        return {"status": "waiting", "position": waiting.index(entry) + 1}

    def queue_join(self, tester_id: str) -> dict[str, Any]:
        with self._lock:
            self._check_rate(tester_id, "session")
            self._tick()
            if self._session_of(tester_id) is not None:
                raise SocialError(409, "you are already in a session")
            entry = self._wait_entry(tester_id)
            if entry is None:
                self._wait.append({"tester_id": tester_id, "last_poll": self.clock()})
                self._tick()
            else:
                entry["last_poll"] = self.clock()
            return self._wait_status(tester_id)

    def queue_get(self, tester_id: str) -> dict[str, Any]:
        with self._lock:
            self._check_rate(tester_id, "session")
            self._tick()
            entry = self._wait_entry(tester_id)
            if entry is not None:
                entry["last_poll"] = self.clock()
            return self._wait_status(tester_id)

    def queue_leave(self, tester_id: str) -> dict[str, Any]:
        with self._lock:
            self._check_rate(tester_id, "session")
            entry = self._wait_entry(tester_id)
            if entry is not None:
                self._wait.remove(entry)
                for session in self._sessions.values():
                    slot = self._slot_of(session, tester_id)
                    if slot is not None and slot["state"] == "reserved" and not slot.get("invite_id"):
                        self._free(slot)
            self._tick()
            return {"ok": True, "left": entry is not None}

    # --- T-1305: server worlds (world_manager.WorldManager runs the processes; these keep the invite/session view) ---
    def _world_member(self, tester_id: str, world_id: str) -> None:
        if self.world_member_hook is not None:
            self.world_member_hook(tester_id, world_id)

    def world_ready(self, world_id: str, owner: str, spec: dict[str, Any], players: int) -> None:
        """The world process printed its ready line: it shows as a session (invites, sessions list) until it stops."""
        with self._lock:
            session = self._sessions.get(world_id)
            if session is None:
                slots = [{"state": "free"} for _ in range(max(1, min(PLAYER_SLOTS, players)))]
                session = {"id": world_id, "owner": owner, "state": "active", "created": self.clock(), "slots": slots,
                           "kind": "world", "platform": ""}
                self._sessions[world_id] = session
            session["join"] = dict(spec)
            session["state"] = "active"

    def world_bots(self, world_id: str, bots: int) -> None:
        """T-1324: the world process reported its hired bots (status.json): the sessions list shows them as BOT slots."""
        with self._lock:
            session = self._sessions.get(world_id)
            if session is not None and session.get("kind") == "world":
                session["bots"] = max(0, int(bots))

    def world_seats(self) -> dict[str, int]:
        """Taken or reserved seats per world session (the owner's player cap counts them)."""
        with self._lock:
            return {sid: sum(1 for x in s["slots"] if x["state"] != "free") for sid, s in self._sessions.items()
                    if s.get("kind") == "world"}

    def world_seated(self, tester_id: str) -> bool:
        """True while the tester holds a taken or reserved seat in a world session."""
        with self._lock:
            return any(self._slot_of(s, tester_id) is not None for s in self._sessions.values() if s.get("kind") == "world")

    def world_stopped(self, world_id: str) -> None:
        with self._lock:
            session = self._sessions.get(world_id)
            if session is not None and session.get("kind") == "world":
                self._close(session)
            self._tick()

    def world_take_slot(self, tester_id: str, world_id: str) -> dict[str, Any] | None:
        """The tester plays in this (ready) world now: their slot there (freed in any other session). None = full."""
        with self._lock:
            session = self._sessions.get(world_id)
            if session is None:
                return None
            slot = self._slot_of(session, tester_id)
            if slot is None:
                slot = next((x for x in session["slots"] if x["state"] == "free"), None)
                if slot is None:
                    return None
            for other in list(self._sessions.values()):
                if other is not session:
                    other_slot = self._slot_of(other, tester_id)
                    if other_slot is not None and other_slot["state"] == "taken":
                        self._free(other_slot)
                        self._drop_if_empty(other)
            self._take(session, slot, tester_id)
            self._tick()
            return self._session_view(session)

    def cancel_session(self, tester_id: str) -> dict[str, Any]:
        """Leave the game-capacity queue (also gives back a reserved, unclaimed game slot)."""
        with self._lock:
            self._check_rate(tester_id, "session")
            entry = self._entry_of(tester_id)
            if entry is not None:
                self._queue.remove(entry)
                if entry.get("session"):
                    self._sessions.pop(entry["session"], None)
            self._tick()
            return {"ok": True, "cancelled": entry is not None}

    # friends, mute, block, report (T-1015)
    def _load_friends(self) -> dict[str, Any]:
        try:
            data = json.loads(self.friends_path.read_text(encoding="utf-8"))
        except (OSError, json.JSONDecodeError):
            data = {}
        if not isinstance(data, dict):
            data = {}

        def lists(key: str) -> dict[str, list[str]]:
            raw = data.get(key)
            raw = raw if isinstance(raw, dict) else {}
            return {k: [x for x in v if isinstance(x, str)] for k, v in raw.items() if isinstance(v, list)}

        settings = data.get("settings")
        requests = data.get("requests")
        return {
            "friends": lists("friends"), "muted": lists("muted"), "blocked": lists("blocked"),
            "settings": {k: v for k, v in (settings if isinstance(settings, dict) else {}).items() if isinstance(v, dict)},
            "requests": [r for r in (requests if isinstance(requests, list) else [])
                         if isinstance(r, dict) and "id" in r and "created_epoch" in r],
        }

    def _save_friends(self) -> None:
        try:
            UploadApplication._write_json_atomically(self.friends_path, self._fr, ".friends-")
        except OSError:
            raise SocialError(503, "friend storage unavailable")

    def _is_friend(self, a: str, b: str) -> bool:
        return b in self._fr["friends"].get(a, [])

    def _is_blocked(self, by: str, other: str) -> bool:
        return other in self._fr["blocked"].get(by, [])

    def _friends_only(self, tester_id: str) -> bool:
        return bool(self._fr["settings"].get(tester_id, {}).get("friends_only"))

    def _check_contact(self, sender: str, target: str) -> None:
        """Raises 403 when `target` may not be contacted (invite, slot, join) by `sender`."""
        if self._is_blocked(target, sender) or self._is_blocked(sender, target):
            raise SocialError(403, "that tester does not accept this")
        if self._friends_only(target) and not self._is_friend(sender, target):
            raise SocialError(403, "friends only")

    def _list_add(self, key: str, owner: str, other: str) -> None:
        items = self._fr[key].setdefault(owner, [])
        if other not in items:
            items.append(other)

    def _list_del(self, key: str, owner: str, other: str) -> None:
        items = self._fr[key].get(owner, [])
        if other in items:
            items.remove(other)

    def _expire_requests(self) -> None:
        now = self.clock()
        kept = [r for r in self._fr["requests"] if now - r["created_epoch"] < FRIEND_REQUEST_TTL_SECONDS]
        if len(kept) != len(self._fr["requests"]):
            self._fr["requests"] = kept

    def _make_friends(self, a: str, b: str) -> None:
        self._list_add("friends", a, b)
        self._list_add("friends", b, a)
        self._fr["requests"] = [r for r in self._fr["requests"] if {r["from"], r["to"]} != {a, b}]

    def request_friend(self, tester_id: str, payload: dict[str, Any], known_ids: set[str]) -> dict[str, Any]:
        target = payload.get("to")
        nick = payload.get("to_nickname")
        with self._lock:
            self._check_rate(tester_id, "friends")
            if target is None and isinstance(nick, str) and nick.strip():
                folded = nick.strip().lower()
                target = next((t for t, p in self._profiles.items() if isinstance(p, dict)
                               and str(p.get("nickname", "")).lower() == folded), None)
            if not isinstance(target, str) or target not in known_ids:
                raise SocialError(404, "unknown tester")
            if target == tester_id:
                raise SocialError(400, "cannot add yourself")
            if self._is_blocked(target, tester_id):
                raise SocialError(403, "that tester does not accept friend requests")
            if self._is_blocked(tester_id, target):
                raise SocialError(403, "unblock that tester first")
            self._expire_requests()
            if self._is_friend(tester_id, target):
                raise SocialError(409, "already friends")
            for r in self._fr["requests"]:
                if r["from"] == target and r["to"] == tester_id:
                    self._make_friends(tester_id, target)
                    self._save_friends()
                    return {"ok": True, "friends": True, "tester_id": target, "nickname": self._nickname_of(target)}
            for r in self._fr["requests"]:
                if r["from"] == tester_id and r["to"] == target:
                    return {"ok": True, "friends": False, "id": r["id"]}
            if sum(1 for r in self._fr["requests"] if r["from"] == tester_id) >= 50:
                raise SocialError(429, "too many pending friend requests")
            request = {"id": uuid.uuid4().hex, "from": tester_id, "to": target,
                       "created": self._iso(), "created_epoch": self.clock(), "notified": False}
            self._fr["requests"].append(request)
            self._save_friends()
            return {"ok": True, "friends": False, "id": request["id"], "nickname": self._nickname_of(target)}

    def answer_friend(self, tester_id: str, payload: dict[str, Any]) -> dict[str, Any]:
        request_id, accept = payload.get("id"), payload.get("accept")
        if not isinstance(request_id, str) or not isinstance(accept, bool):
            raise SocialError(400, "id and accept are required")
        with self._lock:
            self._check_rate(tester_id, "friends")
            self._expire_requests()
            request = next((r for r in self._fr["requests"] if r["id"] == request_id and r["to"] == tester_id), None)
            if request is None:
                raise SocialError(404, "friend request not found or expired")
            if accept and (self._is_blocked(tester_id, request["from"]) or self._is_blocked(request["from"], tester_id)):
                raise SocialError(403, "that tester does not accept this")
            if accept:
                self._make_friends(tester_id, request["from"])
            else:
                self._fr["requests"].remove(request)
            self._save_friends()
            return {"ok": True, "accepted": accept, "tester_id": request["from"]}

    def remove_friend(self, tester_id: str, payload: dict[str, Any]) -> dict[str, Any]:
        other = payload.get("other")
        if not isinstance(other, str) or not other:
            raise SocialError(400, "other is required")
        with self._lock:
            self._check_rate(tester_id, "friends")
            self._list_del("friends", tester_id, other)
            self._list_del("friends", other, tester_id)
            self._save_friends()
        return {"ok": True}

    def set_relation(self, tester_id: str, payload: dict[str, Any], action: str) -> dict[str, Any]:
        other = payload.get("other")
        if not isinstance(other, str) or not other:
            raise SocialError(400, "other is required")
        if other == tester_id:
            raise SocialError(400, "cannot do that to yourself")
        with self._lock:
            self._check_rate(tester_id, "friends")
            if action == "mute":
                self._list_add("muted", tester_id, other)
            elif action == "unmute":
                self._list_del("muted", tester_id, other)
            elif action == "block":
                self._list_add("blocked", tester_id, other)
                self._list_add("muted", tester_id, other)
                self._list_del("friends", tester_id, other)
                self._list_del("friends", other, tester_id)
                self._fr["requests"] = [r for r in self._fr["requests"] if {r["from"], r["to"]} != {tester_id, other}]
                for invite_id in [i for i, v in self._invites.items()
                                  if {v["from"], v["to"]} == {tester_id, other}]:
                    invite = self._invites.pop(invite_id)
                    session = self._sessions.get(invite.get("session") or "")
                    slot = next((x for x in session["slots"] if x.get("invite_id") == invite_id), None) if session else None
                    if slot is not None:
                        self._free(slot)
                self._tick()
            else:  # unblock
                self._list_del("blocked", tester_id, other)
                self._list_del("muted", tester_id, other)
            self._save_friends()
        return {"ok": True}

    def set_settings(self, tester_id: str, payload: dict[str, Any]) -> dict[str, Any]:
        value = payload.get("friends_only")
        if not isinstance(value, bool):
            raise SocialError(400, "friends_only must be true or false")
        with self._lock:
            self._check_rate(tester_id, "friends")
            self._fr["settings"].setdefault(tester_id, {})["friends_only"] = value
            self._save_friends()
        return {"ok": True, "settings": {"friends_only": value}}

    def is_blocked_by(self, by: str, other: str) -> bool:
        with self._lock:
            return self._is_blocked(by, other)

    def nickname_of(self, tester_id: str) -> str:
        with self._lock:
            return self._nickname_of(tester_id)

    def _person(self, tester_id: str) -> dict[str, Any]:
        return {"tester_id": tester_id, "nickname": self._nickname_of(tester_id)}

    def list_friends(self, tester_id: str) -> dict[str, Any]:
        with self._lock:
            self._check_rate(tester_id, "invite_read")
            self._expire_requests()
            now = self.clock()
            friends = []
            for other in self._fr["friends"].get(tester_id, []):
                record = self._presence.get(other)
                online = bool(record and now - record["seen"] <= PRESENCE_ONLINE_SECONDS)
                friends.append({**self._person(other), "online": online,
                                "status": record["status"] if online else "offline"})
            friends.sort(key=lambda f: (not f["online"], f["nickname"].lower()))
            incoming = [{"id": r["id"], "from": r["from"], "nickname": self._nickname_of(r["from"]), "created": r["created"]}
                        for r in self._fr["requests"] if r["to"] == tester_id]
            outgoing = [{"id": r["id"], "to": r["to"], "nickname": self._nickname_of(r["to"]), "created": r["created"]}
                        for r in self._fr["requests"] if r["from"] == tester_id]
            return {
                "friends": friends, "incoming": incoming, "outgoing": outgoing,
                "muted": [self._person(t) for t in self._fr["muted"].get(tester_id, [])],
                "blocked": [self._person(t) for t in self._fr["blocked"].get(tester_id, [])],
                "settings": {"friends_only": self._friends_only(tester_id)},
            }

    def new_friend_requests(self, tester_id: str) -> list[dict[str, Any]]:
        """Requests not yet shown to the tester (called under the lock by take_invites)."""
        self._expire_requests()
        fresh = []
        for r in self._fr["requests"]:
            if r["to"] == tester_id and not r.get("notified"):
                r["notified"] = True
                fresh.append({"id": r["id"], "from": r["from"], "nickname": self._nickname_of(r["from"])})
        return fresh

    def report_chat(self, tester_id: str, payload: dict[str, Any]) -> dict[str, Any]:
        seq, reason = payload.get("seq"), payload.get("reason", "")
        if not isinstance(seq, int) or isinstance(seq, bool):
            raise SocialError(400, "seq must be a number")
        if not isinstance(reason, str) or len(reason.strip()) > 200 or not reason.strip():
            raise SocialError(400, "reason must be 1-200 characters")
        reason = reason.strip()
        with self._lock:
            self._check_rate(tester_id, "friends")
            message = next((m for m in self._chat if m["seq"] == seq), None)
            if message is None:
                raise SocialError(404, "message not found")
            if message["tester_id"] == tester_id:
                raise SocialError(400, "cannot report your own message")
            if self.chat_logged:
                entry = {"ts": self._iso(), "reporter": tester_id, "seq": seq, "reported": message["tester_id"],
                         "text": message["text"], "reason": reason}
                try:
                    self.chat_log_dir.mkdir(parents=True, exist_ok=True)
                    with (self.chat_log_dir / "reports.jsonl").open("a", encoding="utf-8") as output:
                        output.write(json.dumps(entry, ensure_ascii=False) + "\n")
                except OSError:
                    pass
            else:
                logging.getLogger("friends").warning(
                    "chat report reporter=%s reported=%s seq=%s reason=%s", tester_id, message["tester_id"], seq, reason)
        return {"ok": True}

    # chat
    def send_chat(self, tester_id: str, text: Any) -> dict[str, Any]:
        if not isinstance(text, str):
            raise SocialError(400, "text must be text")
        text = text.strip()
        if not text or len(text) > CHAT_MAX_CHARS:
            raise SocialError(400, f"text must be 1-{CHAT_MAX_CHARS} characters")
        if any(ord(char) < 32 for char in text):
            raise SocialError(400, "text contains control characters")
        with self._lock:
            now = self.clock()
            times = self._chat_times.setdefault(tester_id, deque())
            while times and now - times[0] >= 60.0:
                times.popleft()
            if (times and now - times[-1] < CHAT_PER_SECOND_GAP) or len(times) >= CHAT_PER_MINUTE:
                raise SocialError(429, "chat rate limit exceeded")
            times.append(now)
            self._seq += 1
            message = {
                "seq": self._seq, "ts": self._iso(), "tester_id": tester_id,
                "nickname": self._nickname_of(tester_id), "text": text,
            }
            self._chat.append(message)
            if self.chat_logged:
                try:
                    self._persist_chat(message)
                except OSError:
                    pass  # chat keeps working from memory if the disk is unavailable
        return {"ok": True, "seq": message["seq"]}

    def _persist_chat(self, message: dict[str, Any]) -> None:
        self.chat_log_dir.mkdir(parents=True, exist_ok=True)
        day = message["ts"][:10]
        line = json.dumps({k: message[k] for k in ("ts", "tester_id", "nickname", "text")}, ensure_ascii=False)
        with (self.chat_log_dir / f"{day}.jsonl").open("a", encoding="utf-8") as output:
            output.write(line + "\n")
        UploadApplication._write_json_atomically(
            self.chat_ring_path, {"seq": self._seq, "messages": list(self._chat)}, ".chat-ring-")

    PUNCH_TTL = 60.0
    PUNCH_MAX_PER_CODE = 16
    PUNCH_MAX_CODES = 64
    PUNCH_CODE_RE = re.compile(r"^[A-Za-z0-9_-]{1,24}$")

    def punch_register(self, tester_id: str, payload: dict[str, Any], host_tester: str = "") -> dict[str, Any]:
        """T-1291: a joining client reports its public UDP endpoint (from STUN) for a session code."""
        code = payload.get("code")
        endpoint = payload.get("endpoint")
        if not isinstance(code, str) or not self.PUNCH_CODE_RE.match(code):
            raise SocialError(400, "code must be 1-24 letters, digits, - or _")
        if not isinstance(endpoint, str) or not self._valid_endpoint(endpoint):
            raise SocialError(400, "endpoint must be a public IPv4 address and port as ip:port")
        with self._lock:
            self._check_rate(tester_id, "punch")
            if host_tester:  # T-1298: the code of a live listen-server host: only players of that session may punch to it
                self._tick()
                self._relay_check(tester_id, host_tester, code)
            now = self.clock()
            for key in list(self._punch):
                self._punch[key] = {e: t for e, t in self._punch[key].items() if now - t <= self.PUNCH_TTL}
                if not self._punch[key]:
                    del self._punch[key]
            if code not in self._punch and len(self._punch) >= self.PUNCH_MAX_CODES:
                raise SocialError(429, "too many open punch codes")
            entries = self._punch.setdefault(code, {})
            if endpoint not in entries and len(entries) >= self.PUNCH_MAX_PER_CODE:
                raise SocialError(429, "too many pending clients for this code")
            entries[endpoint] = now
            return {"ok": True, "ttl": self.PUNCH_TTL}

    def punch_pending(self, tester_id: str, code: Any) -> dict[str, Any]:
        """T-1291: the game server polls the endpoints that registered in the last PUNCH_TTL seconds (not cleared: it re-sends)."""
        if not isinstance(code, str) or not self.PUNCH_CODE_RE.match(code):
            raise SocialError(400, "code must be 1-24 letters, digits, - or _")
        with self._lock:
            self._check_rate(tester_id, "punch")
            now = self.clock()
            entries = self._punch.get(code, {})
            return {"endpoints": sorted(e for e, t in entries.items() if now - t <= self.PUNCH_TTL)}

    # ---- T-1298: relay for listen-server games (relay_hub.py, docs/tech/nat-traversal.md) ----
    RELAY_BYTES_PER_SECOND = 256 * 1024

    def relay_rate(self) -> float:
        """Bytes per second one relayed session may use (server-config.json relay_bytes_per_second)."""
        try:
            value = json.loads(self.config_path.read_text(encoding="utf-8")).get("relay_bytes_per_second")
            if isinstance(value, (int, float)) and not isinstance(value, bool) and value > 0:
                return float(value)
        except (OSError, json.JSONDecodeError, AttributeError):
            pass
        return float(self.RELAY_BYTES_PER_SECOND)

    def _relay_check(self, guest: str, host_tester: str, code: str) -> None:
        """Caller holds the lock. The code must belong to a live hosted session of `host_tester` (its join spec carries
        wan.code), and the guest must hold a slot in it (taken, or reserved by an invite) and not be blocked by the host."""
        session = next((s for s in self._sessions.values() if s.get("kind") == "hosted" and s["owner"] == host_tester
                        and s["state"] == "active" and isinstance(s.get("join"), dict)
                        and isinstance(s["join"].get("wan"), dict) and s["join"]["wan"].get("code") == code), None)
        if session is None:
            raise SocialError(404, "session not found")
        if guest == host_tester:
            return
        if self._is_blocked(host_tester, guest):
            raise SocialError(403, "not allowed")
        if self._slot_of(session, guest) is None:
            raise SocialError(403, "join the session first")

    def relay_gate(self, tester_id: str, code: Any, host_tester: str | None) -> None:
        """Rate limit for relay connects; for a guest (host_tester given) also the session check."""
        if not isinstance(code, str) or not self.PUNCH_CODE_RE.match(code):
            raise SocialError(400, "code must be 1-24 letters, digits, - or _")
        with self._lock:
            self._check_rate(tester_id, "relay")
            if host_tester is not None:
                if not host_tester:
                    raise SocialError(404, "host is not online")
                self._tick()
                self._relay_check(tester_id, host_tester, code)

    def relay_status(self, tester_id: str, code: Any, info: dict[str, Any], host_tester: str) -> dict[str, Any]:
        """What a joining guest may use for this code: {"host_online", "relay", "host_endpoint", "host_nat", "reason"}."""
        if not isinstance(code, str) or not self.PUNCH_CODE_RE.match(code):
            raise SocialError(400, "code must be 1-24 letters, digits, - or _")
        with self._lock:
            self._check_rate(tester_id, "punch")
            body = {"host_online": bool(info.get("host_online")), "relay": False, "host_endpoint": "", "host_nat": "",
                    "reason": ""}
            if not body["host_online"]:
                body["reason"] = "host is not online"
                return body
            self._tick()
            try:
                self._relay_check(tester_id, host_tester, code)
            except SocialError as error:
                body["reason"] = error.message
                return body
            body.update({"relay": True, "host_endpoint": info.get("host_endpoint", ""), "host_nat": info.get("host_nat", "")})
            return body

    # ---- T-1312: outside paths (punch / relay) to a server world on this machine ----
    def world_relay_check(self, tester_id: str, world_id: Any, rate: str | None = "punch") -> None:
        """Only players with a seat in the world (taken, or reserved by an invite) may punch or relay to it, never one the
        owner blocked. `rate` = the rate group to count (None: the caller counts it)."""
        if not isinstance(world_id, str) or not self.PUNCH_CODE_RE.match(world_id):
            raise SocialError(400, "code must be 1-24 letters, digits, - or _")
        with self._lock:
            if rate:
                self._check_rate(tester_id, rate)
            self._tick()
            session = self._sessions.get(world_id)
            if session is None or session.get("kind") != "world" or session["state"] != "active":
                raise SocialError(404, "world is not running")
            if tester_id == session["owner"] and self._slot_of(session, tester_id) is not None:
                return
            if self._is_blocked(session["owner"], tester_id):
                raise SocialError(403, "not allowed")
            if self._slot_of(session, tester_id) is None:
                raise SocialError(403, "join the world first")

    def world_relay_status(self, tester_id: str, world_id: Any, info: dict[str, Any]) -> dict[str, Any]:
        """/friends/relay/status for a world code: the same answer shape a joining guest gets for a PC host."""
        body = {"host_online": bool(info.get("ready")), "relay": False, "host_endpoint": "", "host_nat": "", "reason": "",
                "world": True}
        if not body["host_online"]:
            with self._lock:
                self._check_rate(tester_id, "punch")
            body["reason"] = "world is starting"
            return body
        try:
            self.world_relay_check(tester_id, world_id)
        except SocialError as error:
            if error.status == 400:
                raise
            body["reason"] = error.message
            return body
        endpoint = str(info.get("endpoint", ""))
        body.update({"relay": True, "host_endpoint": endpoint, "host_nat": "cone" if endpoint else ""})
        return body

    @staticmethod
    def _valid_endpoint(text: str) -> bool:
        host, sep, port = text.rpartition(":")
        if not sep or not port.isdigit() or not 1 <= int(port) <= 65535:
            return False
        try:
            address = ipaddress.IPv4Address(host)
        except ValueError:
            return False
        return address.is_global

    def read_chat(self, tester_id: str, since: int) -> dict[str, Any]:
        with self._lock:
            self._check_rate(tester_id, "chat_read")
            hidden = set(self._fr["muted"].get(tester_id, [])) | set(self._fr["blocked"].get(tester_id, []))
            messages = [m for m in self._chat if m["seq"] > since and m["tester_id"] not in hidden]
            return {"messages": messages, "last_seq": self._seq, "logged": self.chat_logged}


class UploadHTTPServer(ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True

    def __init__(self, address: tuple[str, int], app: UploadApplication) -> None:
        self.app = app
        super().__init__(address, UploadRequestHandler)


class UploadRequestHandler(BaseHTTPRequestHandler):
    server: UploadHTTPServer
    protocol_version = "HTTP/1.1"

    def log_message(self, format: str, *args: Any) -> None:
        # Do not include request headers, which contain the friend's secret key.
        # Checklist tokens and relay/punch codes (T-1298) travel in the query string: keep them out of the log.
        super().log_message(format, *(re.sub(r"(token|code)=[^&\s]+", r"\1=...", x) if isinstance(x, str) else x for x in args))

    def _reply(self, status: int, body: dict[str, Any]) -> None:
        encoded = json.dumps(body, separators=(",", ":")).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(encoded)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(encoded)
        self.close_connection = True

    def _checklist(self, method: str) -> bool:
        split = urlsplit(self.path)
        m = re.fullmatch(r"/friends/checklist/([^/]+?)(/submit)?", split.path)
        if not m or bool(m.group(2)) != (method == "POST"):
            return False
        store = self.server.app.checklists
        cid = m.group(1)
        try:
            if method == "GET":
                token = parse_qs(split.query).get("token", [""])[0]
                self._reply(200, store.get(cid, token))
                return True
            try:
                length = int(self.headers.get("Content-Length", ""))
            except ValueError:
                length = -1
            if length < 0 or self.headers.get("Transfer-Encoding"):
                raise ChecklistError(411, "content length required")
            if length > MAX_CHECKLIST_BODY:
                raise ChecklistError(413, "submission exceeds size limit")
            try:
                payload = json.loads(self.rfile.read(length))
            except (ValueError, UnicodeDecodeError):
                raise ChecklistError(400, "invalid JSON")
            if not isinstance(payload, dict):
                raise ChecklistError(400, "invalid JSON")
            token = payload.get("token", "")
            self._reply(200, store.submit(cid, token if isinstance(token, str) else "", payload))
        except ChecklistError as error:
            self._reply(error.status, {"error": error.message})
        return True

    def do_GET(self) -> None:
        if self._checklist("GET"):
            return
        if urlsplit(self.path).path in RELAY_ROUTES:
            self._relay(urlsplit(self.path).path)
            return
        if urlsplit(self.path).path == "/friends/health":
            self._reply(200, {"ok": True})
            return
        path = urlsplit(self.path).path
        if path in SOCIAL_GET_ROUTES or path.startswith(PROGRESS_ROUTE + "/"):
            self._social("GET")
            return
        self._reply(404, {"error": "not found"})

    def do_POST(self) -> None:
        if self._checklist("POST"):
            return
        route = urlsplit(self.path).path
        if route == "/friends/register":
            self._register()
            return
        if route in SOCIAL_POST_ROUTES:
            self._social("POST")
            return
        if route != "/friends/upload":
            self._reply(404, {"error": "not found"})
            return

        key = self.headers.get("X-Friend-Key", "")
        friend, blocked = self.server.app.lookup_friend_key(key)
        if blocked:
            self._reply(403, {"error": "tester is blocked"})
            return
        if friend is None:
            self._reply(401, {"error": "unknown friend key"})
            return
        if not FRIEND_NAME_RE.fullmatch(friend):
            self._reply(403, {"error": "invalid friend storage path"})
            return

        run_name = self.headers.get("X-Run-Name", "")
        if not RUN_NAME_RE.fullmatch(run_name):
            self._reply(400, {"error": "invalid run name"})
            return

        if self.headers.get("Transfer-Encoding"):
            self._reply(411, {"error": "content length required"})
            return
        try:
            length = int(self.headers.get("Content-Length", ""))
        except ValueError:
            length = -1
        if length < 0:
            self._reply(411, {"error": "content length required"})
            return
        if length > self.server.app.max_bytes:
            self._reply(413, {"error": "upload exceeds size limit"})
            return

        directory = self.server.app.safe_friend_directory(friend)
        if directory is None:
            self._reply(403, {"error": "invalid friend storage path"})
            return

        today = datetime.now(timezone.utc).strftime("%Y-%m-%d")
        try:
            reserved = self.server.app.reserve(key, today, run_name)
        except (OSError, json.JSONDecodeError):
            self._reply(503, {"error": "upload quota is unavailable"})
            return
        if not reserved:
            self._reply(429, {"error": "daily upload limit reached"})
            return

        temp = directory / f".upload-{uuid.uuid4().hex}.tmp"
        target = directory / f"{today}_{run_name}.zip"
        stored = False
        try:
            remaining = length
            with temp.open("xb") as output:
                while remaining:
                    chunk = self.rfile.read(min(64 * 1024, remaining))
                    if not chunk:
                        raise OSError("request body ended before Content-Length")
                    output.write(chunk)
                    remaining -= len(chunk)
                output.flush()
                os.fsync(output.fileno())
            if not zipfile.is_zipfile(temp):
                self._reply(400, {"error": "body is not a zip archive"})
                return
            self.server.app.store_reserved(key, today, run_name, temp, target)
            stored = True
            self._reply(201, {"ok": True, "run": run_name, "date": today})
        except (OSError, ValueError, json.JSONDecodeError):
            self._reply(400, {"error": "upload could not be stored"})
        finally:
            if not stored:
                try:
                    temp.unlink(missing_ok=True)
                except OSError:
                    pass
                self.server.app.release(key, today, run_name)

    def _social(self, method: str) -> None:
        app = self.server.app
        split = urlsplit(self.path)
        route = split.path
        key = self.headers.get("X-Friend-Key", "")
        friend, blocked = app.lookup_friend_key(key)
        if blocked:
            self._reply(403, {"error": "tester is blocked"})
            return
        if friend is None:
            self._reply(401, {"error": "unknown friend key"})
            return
        payload: dict[str, Any] = {}
        query = {k: v[0] for k, v in parse_qs(split.query).items()}
        subject = ""
        if route.startswith(PROGRESS_ROUTE + "/"):  # GET /friends/progress/<tester_id>: the key alone proves who asks
            subject = route[len(PROGRESS_ROUTE) + 1:]
            route = PROGRESS_ROUTE
            query.setdefault("tester_id", friend)
        if method == "POST":
            if self.headers.get("Transfer-Encoding"):
                self._reply(411, {"error": "content length required"})
                return
            try:
                length = int(self.headers.get("Content-Length", ""))
            except ValueError:
                length = -1
            if length < 0:
                self._reply(411, {"error": "content length required"})
                return
            if length > SOCIAL_MAX_BODY:
                self._reply(413, {"error": "request exceeds size limit"})
                return
            try:
                payload = json.loads(self.rfile.read(length))
            except (json.JSONDecodeError, UnicodeDecodeError):
                self._reply(400, {"error": "invalid JSON"})
                return
            if not isinstance(payload, dict):
                self._reply(400, {"error": "invalid JSON"})
                return
            claimed = payload.get("tester_id", payload.get("from") if route == "/friends/invite" else None)
        else:
            claimed = query.get("tester_id")
        if not isinstance(claimed, str) or not claimed:
            self._reply(400, {"error": "tester_id is required"})
            return
        if claimed != friend:
            self._reply(403, {"error": "tester_id does not match friend key"})
            return
        social = app.social
        try:
            if route == PROGRESS_ROUTE:
                if method == "POST":
                    body = app.progress.update(friend, payload)
                else:
                    if not TESTER_ID_RE.match(subject) or subject not in app.known_tester_ids():
                        raise SocialError(404, "unknown tester")
                    if subject != friend and social.is_blocked_by(subject, friend):
                        raise SocialError(403, "not allowed")
                    body = app.progress.read(friend, subject)
                    body["nickname"] = social.nickname_of(subject)
            elif route == "/friends/presence" and method == "POST":
                body = social.heartbeat(friend, payload)
            elif route == "/friends/presence":
                body = {"testers": social.online(friend)}
            elif route == "/friends/profile":
                body = social.set_nickname(friend, payload.get("nickname"))
            elif route == "/friends/invite":
                body = social.create_invite(friend, payload, app.known_tester_ids())
            elif route == "/friends/invites":
                body = social.take_invites(friend)
            elif route == "/friends/invite/answer":
                body = social.answer_invite(friend, payload)
            elif route == "/friends/chat" and method == "POST":
                body = social.send_chat(friend, payload.get("text"))
            elif route == "/friends/session/request":
                body = social.request_session(friend, payload)
            elif route == "/friends/session/queue":
                body = social.queue_status(friend)
            elif route == "/friends/session/claim":
                body = social.claim_session(friend)
            elif route == "/friends/session/end":
                body = social.end_session(friend, payload.get("session"))
            elif route == "/friends/session/cancel":
                body = social.cancel_session(friend)
            elif route == "/friends/sessions":
                body = social.list_sessions(friend)
            elif route == "/friends/session/host":
                body = social.host_session(friend, payload)
            elif route == "/friends/session/join":
                body = social.join_session(friend, payload)
            elif route == "/friends/session/leave":
                body = social.leave_session(friend, payload)
            elif route == "/friends/queue/join":
                body = social.queue_join(friend)
            elif route == "/friends/queue/leave":
                body = social.queue_leave(friend)
            elif route == "/friends/queue":
                body = social.queue_get(friend)
            elif route == "/friends/friends":
                body = social.list_friends(friend)
            elif route == "/friends/friend/request":
                body = social.request_friend(friend, payload, app.known_tester_ids())
            elif route == "/friends/friend/answer":
                body = social.answer_friend(friend, payload)
            elif route == "/friends/friend/remove":
                body = social.remove_friend(friend, payload)
            elif route in ("/friends/mute", "/friends/unmute", "/friends/block", "/friends/unblock"):
                body = social.set_relation(friend, payload, route.rsplit("/", 1)[1])
            elif route == "/friends/punch/register":
                code = payload.get("code")
                world = app.world_wan(code)
                if world:  # T-1312: a server world here: seat check, then the world process punches (punch.json)
                    social.world_relay_check(friend, code, rate=None)
                    body = social.punch_register(friend, payload, "")
                    body["host_notified"] = app.worlds.punch_notify(code, payload["endpoint"])
                    body["host_endpoint"] = world.get("endpoint", "")
                else:
                    host_tester = app.relay.host_tester(code) if isinstance(code, str) else ""
                    body = social.punch_register(friend, payload, host_tester)
                    if host_tester:  # T-1298: the host game hears about the guest at once over its relay socket
                        body["host_notified"] = app.relay.notify_punch(code, payload["endpoint"])
                        body["host_endpoint"] = app.relay.host_info(code).get("host_endpoint", "")
            elif route == "/friends/relay/status":
                code = query.get("code")
                world = app.world_wan(code)
                if world:  # T-1312: a server world on this machine
                    body = social.world_relay_status(friend, code, world)
                else:
                    info = app.relay.host_info(code) if isinstance(code, str) else {}
                    body = social.relay_status(friend, code, info, app.relay.host_tester(code) if isinstance(code, str) else "")
            elif route == "/friends/punch/pending":
                body = social.punch_pending(friend, query.get("code"))
            elif route == "/friends/settings":
                body = social.set_settings(friend, payload)
            elif route == "/friends/chat/report":
                body = social.report_chat(friend, payload)
            elif route in ("/friends/world/request", "/friends/world"):
                body = app.world_call(friend, payload if method == "POST" else None)
            else:
                try:
                    since = int(query.get("since", "0"))
                except ValueError:
                    raise SocialError(400, "since must be a number")
                body = social.read_chat(friend, since)
        except SocialError as error:
            self._reply(error.status, {"error": error.message})
            return
        body["chat_logged"] = social.chat_logged
        self._reply(200, body)

    def _relay(self, route: str) -> None:
        """T-1298: WebSocket relay (relay_hub.py). Host: /friends/relay/host?tester_id=&code=; guest: /friends/relay/join?..."""
        app = self.server.app
        query = {k: v[0] for k, v in parse_qs(urlsplit(self.path).query).items()}
        ws_key = self.headers.get("Sec-WebSocket-Key", "")
        if self.headers.get("Upgrade", "").lower() != "websocket" or not ws_key:
            self._reply(400, {"error": "websocket upgrade required"})
            return
        friend, blocked = app.lookup_friend_key(self.headers.get("X-Friend-Key", ""))
        if blocked:
            self._reply(403, {"error": "tester is blocked"})
            return
        if friend is None:
            self._reply(401, {"error": "unknown friend key"})
            return
        if query.get("tester_id") != friend:
            self._reply(403, {"error": "tester_id does not match friend key"})
            return
        code = query.get("code")
        is_host = route == "/friends/relay/host"
        world = app.world_wan(code)  # T-1312: a server world on this machine (the relay forwards to its local port)
        try:
            if world and is_host:
                raise SocialError(409, "code in use")
            if world:
                app.social.world_relay_check(friend, code, rate="relay")
                if not world.get("ready"):
                    raise SocialError(404, "world is starting")
            else:
                app.social.relay_gate(friend, code, None if is_host else app.relay.host_tester(code or ""))
        except SocialError as error:
            self._reply(error.status, {"error": error.message})
            return
        self.wfile.write(("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                          f"Sec-WebSocket-Accept: {accept_key(ws_key)}\r\n\r\n").encode("ascii"))
        self.wfile.flush()
        self.close_connection = True
        conn = WsConn(self.connection)
        try:
            if world:
                guest = app.relay.open_world_guest(code, friend, conn, int(world["port"]),
                                                   int(app.worlds.cfg["world_max_players"]) if app.worlds is not None else 4)
                app.relay.serve_world_guest(guest)
            elif is_host:
                link = app.relay.add_host(code, friend, conn)
                logging.getLogger("relay").info("relay host up code=%s.. host=%s", code[:4], friend)
                app.relay.serve_host(link)
                logging.getLogger("relay").info("relay host down code=%s.. host=%s", code[:4], friend)
            else:
                link, guest = app.relay.add_guest(code, friend, conn)
                app.relay.serve_guest(link, guest)
        except RelayError as error:
            try:
                conn.send_json({"t": "error", "status": error.status, "error": error.message})
            except Exception:
                pass
            conn.close()

    def _register(self) -> None:
        if self.headers.get("Transfer-Encoding"):
            self._reply(411, {"error": "content length required"})
            return
        try:
            length = int(self.headers.get("Content-Length", ""))
        except ValueError:
            length = -1
        if length < 0:
            self._reply(411, {"error": "content length required"})
            return
        if length > 4096:
            self._reply(413, {"error": "registration request exceeds size limit"})
            return
        try:
            payload = json.loads(self.rfile.read(length))
        except (json.JSONDecodeError, UnicodeDecodeError):
            self._reply(400, {"error": "invalid registration request"})
            return
        if not isinstance(payload, dict):
            self._reply(400, {"error": "invalid registration request"})
            return
        machine_hash = payload.get("machine_hash", "")
        pc_name = payload.get("pc_name", "")
        if not isinstance(machine_hash, str) or not isinstance(pc_name, str):
            self._reply(400, {"error": "invalid registration request"})
            return
        try:
            client_ip = self._client_ip()
        except ValueError:
            self._reply(400, {"error": "invalid client address"})
            return
        status, response = self.server.app.register(machine_hash, pc_name, client_ip)
        self._reply(status, response)

    def _client_ip(self) -> str:
        peer = ipaddress.ip_address(self.client_address[0])
        # Funnel's local reverse proxy connects on loopback and supplies the public peer address.
        # Ignore forwarding headers from any non-local peer.
        if peer.is_loopback:
            forwarded = self.headers.get("X-Forwarded-For", "").split(",", 1)[0].strip()
            if forwarded:
                return ipaddress.ip_address(forwarded).compressed
        return peer.compressed


def create_server(
    host: str,
    port: int,
    keys_path: Path,
    upload_root: Path,
    max_bytes: int = MAX_UPLOAD_BYTES,
    daily_limit: int = DAILY_UPLOAD_LIMIT,
    registration_daily_limit: int = DAILY_REGISTRATION_LIMIT,
    channel: str | None = None,
    clock: Callable[[], float] = time.time,
    social_dir: Path | None = None,
    checklist_dir: Path | None = None,
) -> UploadHTTPServer:
    if max_bytes <= 0 or daily_limit <= 0 or registration_daily_limit <= 0:
        raise ValueError("upload limits must be positive")
    if channel is None:
        channel = os.environ.get("HH_CHANNEL", "testing")
    data_dir = Path(social_dir) if social_dir else Path(keys_path).expanduser().parent
    social = SocialState(data_dir, channel, clock)
    app = UploadApplication(keys_path, upload_root, max_bytes, daily_limit, registration_daily_limit, social)
    app.progress = ProgressStore(data_dir, clock)
    app.checklists = ChecklistStore(Path(checklist_dir) if checklist_dir else data_dir / "checklists", clock)
    app.relay = RelayHub(social.relay_rate)  # T-1298
    app.worlds = make_world_manager(social, clock)  # T-1305: None unless server-config.json has "worlds": {"enabled": true, ...}
    return UploadHTTPServer((host, port), app)


def make_world_manager(social: "SocialState", clock: Callable[[], float] = time.time,
                       spawn: Callable[..., Any] | None = None,
                       port_free: Callable[[int], bool] | None = None) -> "WorldManager | None":
    """T-1305: the server-world manager from the "worlds" section of server-config.json (read once at start), wired to the
    social state (worlds show as sessions, joiners become members). None when the section is missing or not enabled."""
    try:
        raw = json.loads(social.config_path.read_text(encoding="utf-8")).get("worlds")
    except (OSError, json.JSONDecodeError, AttributeError):
        raw = None
    if not isinstance(raw, dict) or raw.get("enabled") is not True:
        return None
    config = dict(raw)  # owner 2026-11-25: the player cap (server_max_players, world_max_players) replaces the 4-worlds cap
    manager = WorldManager(config, clock=clock, spawn=spawn, port_free=port_free)
    manager.on_ready = social.world_ready
    manager.on_stopped = social.world_stopped
    manager.on_bots = social.world_bots  # T-1324
    social.world_member_hook = manager.add_member
    return manager


def main() -> None:
    import sys
    if len(sys.argv) >= 3 and sys.argv[1] == "--new-checklist":
        try:
            from tools.server.new_checklist import main as new_main
        except ModuleNotFoundError:
            from new_checklist import main as new_main
        raise SystemExit(new_main(sys.argv[2:]))
    home = Path.home()
    keys_path = Path(os.environ.get("FRIEND_KEYS_PATH", str(home / "updates" / "friend-keys.json")))
    upload_root = Path(os.environ.get("FRIENDS_UPLOAD_ROOT", str(home / "demo-notes" / "friends")))
    host = os.environ.get("FRIENDS_UPLOAD_HOST", "127.0.0.1")
    port = int(os.environ.get("FRIENDS_UPLOAD_PORT", "8766"))
    registration_limit = int(os.environ.get("FRIENDS_REGISTRATION_DAILY_LIMIT", str(DAILY_REGISTRATION_LIMIT)))
    server = create_server(host, port, keys_path, upload_root, registration_daily_limit=registration_limit)
    relay_log = logging.getLogger("relay")  # T-1298: relay connects and bytes per guest go to the service log
    if not relay_log.handlers:
        handler = logging.StreamHandler()
        handler.setFormatter(logging.Formatter("%(asctime)s %(message)s"))
        relay_log.addHandler(handler)
        relay_log.setLevel(logging.INFO)
    print(f"Friends registration/upload/social server listening on {host}:{port} (channel {server.app.social.channel})", flush=True)
    worlds = getattr(server.app, "worlds", None)
    if worlds is not None:  # T-1305
        worlds.start_thread()
        print(f"Server worlds on: root {worlds.root}, max {worlds.cfg['server_max_players']} players "
              f"(world {worlds.cfg['world_max_players']}), ports {worlds.cfg['port_first']}-"
              f"{worlds.cfg['port_last']}, idle {worlds.cfg['idle_minutes']} min, retention {worlds.cfg['retention_days']} days",
              flush=True)

        def on_term(*_: Any) -> None:
            raise KeyboardInterrupt
        import signal
        signal.signal(signal.SIGTERM, on_term)  # systemd stop: worlds save and stop below
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        if worlds is not None:
            worlds.stop_thread()
            worlds.stop_all()  # every world saves and stops (stop.request), killed after 30 s
        server.server_close()


if __name__ == "__main__":
    main()
