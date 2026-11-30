"""T-1305 (D-51, 0.3.16 S1): server worlds - the session manager part that starts and stops world processes.

One world = one headless game process (`HexAndHaggle.x86_64 --headless -- --server --world=<id> ...`, ServerMode /
ServerWorld in the game) on one UDP port. The manager:
  - starts a world on request (a NEW world owned by the asking player, or the player's existing world, restarted from its
    save when it was stopped), ports from `port_first`..`port_last`; owner 2026-11-25: at most `server_max_players` (12)
    players on the server at one time in any combination, a world holds up to `world_max_players` (4) (players_in_use);
  - passes the idle time to the game (`--idle-exit-minutes`): the game freezes when empty, SAVES and exits by itself after
    the idle time; the manager reaps the exit and frees the slot (and, as a backstop, asks a world that stays empty past the
    idle time + grace to stop through `stop.request`, then kills it after `stop_grace_seconds`);
  - keeps who belongs to which world (`manager-state.json` in the worlds root, keyed by the launcher's tester id);
  - deletes saves older than `retention_days` (ONE value; owner 2026-11-25: 7 days, may change) and logs every deletion
    (`retention.log` in the worlds root): whole worlds without activity, single players' files (`players/<key>.json`, a
    `<key>.expired` marker tells the game to drop that player's data from the world on its next start) and memberships.

T-1312 (0.3.17): players outside the LAN / tailnet reach a world through the same two paths a PC-hosted game uses
(docs/tech/nat-traversal.md): UDP hole punching to the world's own port (this machine's NAT keeps ports; the public address
comes from STUN on the world port just before the world starts, or from `public_ip`) and the session server's relay, which
for a world forwards each relayed player to the world's local UDP port (relay_hub.RelayHub.open_world_guest). A ready
world's join spec then carries `wan.code` (the world id) next to its direct endpoints; `punch_notify` hands a registered
player's public endpoint to the world process through `punch.json` in its folder (the game's WorldPunch sends the punch
from the world's ENet socket).

T-1321 (0.3.18): a world tells clients its game version early. A ready spec carries the `version` and `protocol` of the
world process (its ready line); a starting reply carries the build's version; a request that names the client's `version`
is refused with status `version_mismatch` (nothing is started) when the world would run another one. So a client of another
version never connects to a world that could only REJECT it (0.3.18 client vs the 0.3.17 world: no message, no fallback).

Nothing here is tied to one machine: every path, port, address, cap and time comes from the config (the "worlds" section of
the session server's server-config.json, see worlds-config.example.json and docs/tech/dedicated-server.md "Install on any
Linux server"). Python standard library only; `clock` and `spawn` are injectable for tests.
"""
from __future__ import annotations

import json
import os
import struct
import re
import secrets
import shutil
import socket
import subprocess
import threading
import time
from pathlib import Path
from typing import Any, Callable
try:  # T-1346: the same two ways run_upload_server imports this module (package from the repo, plain file on the server)
    from tools.server.account_store import AccountStore
except ImportError:  # pragma: no cover - the deployed folder runs the files side by side
    from account_store import AccountStore

WORLD_ALPHABET = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"  # the session-code alphabet: a world id doubles as its session code
WORLD_ID_RE = re.compile(r"^[A-HJ-NP-Z2-9]{6}$")
PLAYER_FILE_RE = re.compile(r"^[A-Za-z0-9_]{1,64}\.json$")
READY_PREFIX = "[server] ready"
READY_VERSION_RE = re.compile(r"\bversion=(\S+)")  # T-1321: "[server] ready world=X port=N protocol=3 version=0.3.18"
READY_PROTOCOL_RE = re.compile(r"\bprotocol=(\d+)")
VERSION_RE = re.compile(r"^[0-9A-Za-z._+-]{1,32}$")
DAY = 86400.0

DEFAULTS: dict[str, Any] = {
    "enabled": False,
    "binary": "",                      # the normal Linux export (HexAndHaggle.x86_64); the stripped server export segfaults (T-1290 F1)
    "binary_args": ["--headless"],     # engine arguments before "--"
    "wrapper": "",                     # optional tools/server/hh-server.sh (turns SIGTERM into a clean stop)
    "worlds_root": "~/hexhaggle/worlds",
    "server_max_players": 12,          # owner 2026-11-25: players on this server at one time, in any combination of worlds
    "world_max_players": 4,            # owner 2026-11-25: players one world holds (1-4)
    "max_worlds": 0,                   # optional extra cap on world processes; 0 = none (the player cap decides)
    "max_players": 4,                  # world size when the launcher does not say
    # T-1337 (owner 2026-11-29: "keep only 4 players version ... Cut the 2 players version (tun of as a swithch for now)"):
    # off = every world is world_max_players (4) whatever the launcher asks, and a world saved as 2 runs as 4; true = the
    # launcher's choice 1..world_max_players again (the code is kept; docs/production/pre-release-checks.md).
    "small_worlds": False,
    "port_first": 24680,
    "port_last": 24699,
    "idle_minutes": 10.0,              # owner 2026-11-25: an empty world saves and stops after 10 minutes
    "retention_days": 7.0,             # owner 2026-11-25: saves older than this are deleted (ONE value)
    "public_hosts": [],                # addresses clients use to reach this machine (LAN, tailnet, public IP), tried in order
    "start_timeout_seconds": 240.0,
    "max_fps": 30,
    "status_seconds": 5.0,
    "idle_grace_seconds": 120.0,       # backstop: an empty world still running this long after its idle time gets stop.request
    "stop_grace_seconds": 60.0,        # after stop.request: killed when still running after this
    "retention_sweep_seconds": 600.0,
    "extra_args": [],                  # more game arguments (tests: --time-scale=..., --bots=0)
    "env": {},                         # extra environment for world processes (XDG_DATA_HOME keeps Godot's user dir apart)
    # T-1312: outside players (hole punch + relay). "auto" = the public address by STUN on the world port before it starts;
    # an IPv4 address = that address with the world's port (a NAT that keeps ports, or a server with a public address);
    # "" = no outside path (the spec has no wan code; only public_hosts are offered).
    "public_ip": "auto",
    "stun_servers": ["stun.l.google.com:19302", "stun.cloudflare.com:3478"],
    "stun_timeout_seconds": 1.0,
    "punch_ttl_seconds": 60.0,         # a registered player's endpoint stays in punch.json this long (the game punches 20 s)
}

PUNCH_FILE = "punch.json"
PUNCH_MAX_ENDPOINTS = 16
NOT_SAVES = ("status.json", "server.log", PUNCH_FILE)  # files in a world folder that are not save data (retention age)


def load_config(raw: Any, fallback_max: int = 4) -> dict[str, Any]:
    """The worlds config with defaults; unknown keys are kept, wrong types fall back to the default."""
    cfg = dict(DEFAULTS)
    if isinstance(raw, dict):
        for key, value in raw.items():
            if key in DEFAULTS and DEFAULTS[key] is not None and not isinstance(value, type(DEFAULTS[key])) \
                    and not (isinstance(DEFAULTS[key], float) and isinstance(value, int) and not isinstance(value, bool)):
                continue
            cfg[key] = value
    cfg["server_max_players"] = max(1, int(cfg["server_max_players"]))
    cfg["world_max_players"] = max(1, min(4, int(cfg["world_max_players"])))
    if int(cfg["max_worlds"]) <= 0:
        cfg["max_worlds"] = cfg["server_max_players"]  # every world has at least one player: the player cap bounds the worlds
    cfg["max_players"] = max(1, min(int(cfg["world_max_players"]), int(cfg["max_players"])))
    cfg["worlds_root"] = str(Path(os.path.expanduser(str(cfg["worlds_root"]))))
    return cfg


class WorldManager:
    """Thread safe. Callbacks `on_ready(world_id, owner, spec, players)` and `on_stopped(world_id)` run outside the lock."""

    def __init__(self, config: dict[str, Any], clock: Callable[[], float] = time.time,
                 spawn: Callable[..., Any] | None = None, port_free: Callable[[int], bool] | None = None,
                 stun: Callable[[int], str] | None = None) -> None:
        self.cfg = load_config(config)
        self.clock = clock
        self.spawn = spawn or self._spawn_process
        self.port_free = port_free or self._port_free
        self.stun = stun or self._stun_probe  # T-1312: (local port) -> "public ip:port" or ""
        self._public_ip = ""  # T-1312: the last address STUN saw (used when a later probe gets no answer)
        self.root = Path(self.cfg["worlds_root"])
        self.root.mkdir(parents=True, exist_ok=True)
        self.accounts = AccountStore(self.root)  # T-1346 stage 5: every player's one server wallet + assets (<root>/accounts, kept by retention)
        self.state_path = self.root / "manager-state.json"
        self.log_path = self.root / "manager.log"
        self.retention_log_path = self.root / "retention.log"
        self.on_ready: Callable[[str, str, dict[str, Any], int], None] | None = None
        self.on_stopped: Callable[[str], None] | None = None
        self.on_bots: Callable[[str, int], None] | None = None  # T-1324: (world, hired bots) when the world reports a change
        self._lock = threading.RLock()
        self._procs: dict[str, dict[str, Any]] = {}
        self._last_sweep = -1e18
        self._state = self._load_state()
        self._thread: threading.Thread | None = None
        self._stop = threading.Event()
        self._build_version_cache: tuple[str, float, str] = ("", -1.0, "")  # T-1321: (packs.json path, mtime, version)
        self._last_protocol = 0  # T-1321: the protocol of the last ready world (0 = none seen yet)

    # --- state ------------------------------------------------------------------------------------------------------
    def _load_state(self) -> dict[str, Any]:
        try:
            data = json.loads(self.state_path.read_text(encoding="utf-8"))
            if isinstance(data, dict) and isinstance(data.get("worlds"), dict):
                return data
        except (OSError, json.JSONDecodeError):
            pass
        return {"worlds": {}}

    def _save_state(self) -> None:
        tmp = self.state_path.with_name(self.state_path.name + ".tmp")
        tmp.write_text(json.dumps(self._state, indent=1, sort_keys=True), encoding="utf-8")
        os.replace(tmp, self.state_path)

    def log(self, text: str) -> None:
        line = f"{time.strftime('%Y-%m-%dT%H:%M:%S', time.gmtime(self.clock()))}Z {text}"
        try:
            with self.log_path.open("a", encoding="utf-8") as out:
                out.write(line + "\n")
        except OSError:
            pass
        print(f"[worlds] {text}", flush=True)

    def _retention_log(self, text: str) -> None:
        line = f"{time.strftime('%Y-%m-%dT%H:%M:%S', time.gmtime(self.clock()))}Z {text}"
        with self.retention_log_path.open("a", encoding="utf-8") as out:
            out.write(line + "\n")
        self.log(text)

    def world_dir(self, world_id: str) -> Path:
        return self.root / world_id

    # --- public API -------------------------------------------------------------------------------------------------
    def running_count(self) -> int:
        with self._lock:
            return len(self._procs)

    def world_of(self, tester_id: str) -> str:
        """The tester's newest world that still exists (running, or saved and not expired); "" when none."""
        with self._lock:
            best, best_seen = "", -1.0
            limit = float(self.cfg["retention_days"]) * DAY
            for world_id, rec in self._state["worlds"].items():
                seen = rec.get("members", {}).get(tester_id)
                if seen is None or self.clock() - float(seen) > limit:
                    continue
                if world_id not in self._procs and not self.world_dir(world_id).is_dir():
                    continue
                if float(seen) > best_seen:
                    best, best_seen = world_id, float(seen)
            return best

    def request(self, tester_id: str, players: int | None = None, fresh: bool = False,
                client_version: str = "", client_protocol: int = 0) -> dict[str, Any]:
        """Co-op Play: the tester's world (started from its save when stopped) or a NEW world owned by the tester.
        T-1321: a client that names its version gets `version_mismatch` (nothing started) when the world runs another one."""
        events: list[tuple] = []
        with self._lock:
            self._tick_locked(events)
            world_id = "" if fresh else self.world_of(tester_id)
            refusal = self._version_refusal(tester_id, world_id, client_version, client_protocol)
            if refusal:
                self._emit(events)
                return refusal
            if world_id:
                self._touch(world_id, tester_id)
                reply = self._ensure_running(world_id, events)
            else:
                if len(self._procs) >= int(self.cfg["max_worlds"]):
                    reply = self._full_reply()
                else:
                    world_id = self._new_world_id()
                    self._state["worlds"][world_id] = {
                        "owner": tester_id, "created": self.clock(), "members": {tester_id: self.clock()},
                        "players": self.world_size(players)}
                    self._save_state()
                    self.log(f"new world={world_id} owner={tester_id}")
                    reply = self._ensure_running(world_id, events)
        self._emit(events)
        return reply

    def join(self, tester_id: str, world_id: str, client_version: str = "", client_protocol: int = 0) -> dict[str, Any]:
        """A friend joins a world (invite, sessions list): membership, and the world started from its save when stopped."""
        events: list[tuple] = []
        with self._lock:
            self._tick_locked(events)
            if world_id not in self._state["worlds"]:
                return {"status": "unknown_world", "world": world_id}
            refusal = self._version_refusal(tester_id, world_id, client_version, client_protocol)
            if refusal:
                self._emit(events)
                return refusal
            self._touch(world_id, tester_id)
            reply = self._ensure_running(world_id, events)
        self._emit(events)
        return reply

    def add_member(self, tester_id: str, world_id: str) -> None:
        with self._lock:
            if world_id in self._state["worlds"]:
                self._touch(world_id, tester_id)

    def status(self, tester_id: str) -> dict[str, Any]:
        events: list[tuple] = []
        with self._lock:
            self._tick_locked(events)
            world_id = self.world_of(tester_id)
            reply = self._reply(world_id) if world_id else {"status": "none"}
        self._emit(events)
        return reply

    # --- T-1321: the game version a world runs ------------------------------------------------------------------------
    def build_version(self) -> str:
        """The game version of the build new worlds start with: `version` of packs.json next to the binary (every export
        has it), else the version of a ready world, else "" (unknown: nothing is refused)."""
        binary = str(self.cfg.get("binary", "") or "")
        if binary:
            path = Path(os.path.expanduser(binary)).parent / "packs.json"
            try:
                mtime = path.stat().st_mtime
                cached_path, cached_mtime, cached = self._build_version_cache
                if cached_path != str(path) or cached_mtime != mtime:
                    data = json.loads(path.read_text(encoding="utf-8"))
                    version = str(data.get("version", "")) if isinstance(data, dict) else ""
                    cached = version if VERSION_RE.match(version) else ""
                    self._build_version_cache = (str(path), mtime, cached)
                if cached:
                    return cached
            except (OSError, ValueError):
                pass
        with self._lock:
            for rec in self._procs.values():
                if rec.get("version"):
                    return str(rec["version"])
        return ""

    def world_version(self, world_id: str) -> str:
        """The version a running world reported (its ready line), else the build's version (the world is not running)."""
        with self._lock:
            proc = self._procs.get(world_id) if world_id else None
            if proc is not None and proc.get("version"):
                return str(proc["version"])
        return self.build_version()

    def _version_refusal(self, tester_id: str, world_id: str, client_version: Any, client_protocol: Any) -> dict[str, Any]:
        """{} when the client may go on (it named no version, the server's is unknown, or they match), else the reply."""
        if not isinstance(client_version, str) or not VERSION_RE.match(client_version):
            return {}
        server_version = self.world_version(world_id)
        proc = self._procs.get(world_id) if world_id else None
        server_protocol = int(proc.get("protocol", 0) or 0) if proc is not None else 0
        server_protocol = server_protocol or self._last_protocol
        protocol = client_protocol if isinstance(client_protocol, int) and not isinstance(client_protocol, bool) else 0
        if server_version and server_version != client_version:
            what = "version"
        elif server_protocol and protocol and server_protocol != protocol:
            what = "protocol"
        else:
            return {}
        self.log(f"refused tester={tester_id} world={world_id or '-'} reason=version_mismatch ({what}) "
                 f"client={client_version}/{protocol or '?'} server={server_version or '?'}/{server_protocol or '?'}")
        out: dict[str, Any] = {"status": "version_mismatch", "version": server_version, "client_version": client_version}
        if server_protocol:
            out["protocol"] = server_protocol
        if world_id:
            out["world"] = world_id
            out["owner"] = self._state["worlds"].get(world_id, {}).get("owner", "")
        return out

    def overview(self) -> dict[str, Any]:
        """No personal data: what a status page or a health check may show."""
        with self._lock:
            return {"running": len(self._procs), "max_worlds": int(self.cfg["max_worlds"]),
                    "worlds": [{"world": w, "state": p["state"], "port": p["port"]} for w, p in sorted(self._procs.items())]}

    def tick(self) -> None:
        events: list[tuple] = []
        with self._lock:
            self._tick_locked(events)
        self._emit(events)

    def stop_all(self, wait_seconds: float = 30.0) -> None:
        """Manager shutdown: every world saves and stops (stop.request), killed after wait_seconds."""
        with self._lock:
            procs = list(self._procs.items())
            for world_id, _ in procs:
                self._request_stop(world_id, "manager_stop")
        deadline = time.time() + wait_seconds
        for world_id, rec in procs:
            proc = rec["proc"]
            while proc.poll() is None and time.time() < deadline:
                time.sleep(0.2)
            if proc.poll() is None:
                self.log(f"kill world={world_id} reason=no_clean_stop_on_manager_stop")
                proc.kill()
        self.tick()

    def start_thread(self, interval: float = 1.0) -> None:
        if self._thread is not None:
            return

        def loop() -> None:
            while not self._stop.wait(interval):
                try:
                    self.tick()
                except Exception as error:  # the loop must survive a bad tick
                    self.log(f"tick error {error!r}")
        self._thread = threading.Thread(target=loop, name="world-manager", daemon=True)
        self._thread.start()

    def stop_thread(self) -> None:
        self._stop.set()

    # --- internals --------------------------------------------------------------------------------------------------
    def _emit(self, events: list[tuple]) -> None:
        for event in events:
            try:
                if event[0] == "ready" and self.on_ready is not None:
                    self.on_ready(*event[1:])
                elif event[0] == "stopped" and self.on_stopped is not None:
                    self.on_stopped(event[1])
                elif event[0] == "bots" and self.on_bots is not None:
                    self.on_bots(event[1], event[2])
            except Exception as error:
                self.log(f"callback error {event[0]} {error!r}")

    def _touch(self, world_id: str, tester_id: str) -> None:
        self._state["worlds"][world_id].setdefault("members", {})[tester_id] = self.clock()
        self._save_state()

    def _new_world_id(self) -> str:
        while True:
            code = "".join(secrets.choice(WORLD_ALPHABET) for _ in range(6))
            if code not in self._state["worlds"] and not self.world_dir(code).exists():
                return code

    def _full_reply(self) -> dict[str, Any]:
        return {"status": "full", "max_worlds": int(self.cfg["max_worlds"]), "running": len(self._procs),
                "server_max_players": int(self.cfg["server_max_players"])}

    def world_size(self, players: int | None) -> int:
        """The seats of a new world. T-1337: with small_worlds off (default) always world_max_players (4); on, the launcher's
        choice (1..world_max_players), else max_players."""
        if not self.cfg.get("small_worlds", False):
            return int(self.cfg["world_max_players"])
        if not players:
            return int(self.cfg["max_players"])
        return max(1, min(int(self.cfg["world_max_players"]), int(players)))

    def seats_of(self, rec: dict[str, Any]) -> int:
        """T-1337: the seats of a world record (a world saved as a 2-player world before T-1337 runs as world_size says)."""
        saved = rec.get("players", self.cfg["max_players"])
        return self.world_size(int(saved) if isinstance(saved, int) and not isinstance(saved, bool) else None)

    def players_in_use(self, seats_by_world: dict[str, int] | None = None) -> int:
        """Players on the server now (owner cap): per running world the larger of its connected players (status.json) and
        the seats the session server gave out (taken or reserved by an invite); a starting world counts its owner (1)."""
        seats_by_world = seats_by_world or {}
        with self._lock:
            total = 0
            for world_id, proc in self._procs.items():
                connected = int(self._read_status(world_id).get("players", 0) or 0) if proc["state"] == "ready" else 0
                total += max(connected, int(seats_by_world.get(world_id, 0)), 1 if proc["state"] == "starting" else 0)
            return total

    def spec(self, world_id: str) -> dict[str, Any]:
        """The --join spec of a running world: its direct endpoints (LAN, tailnet, ...), and since T-1312 its owner and size
        (a client that cannot reach its OWN world falls back to the PC host with that size) and, when this server has an
        outside address, `wan.code` = the world id (hole punch / relay through the session server, like a PC host)."""
        proc = self._procs[world_id]
        port = proc["port"]
        hosts = [h for h in self.cfg["public_hosts"] if isinstance(h, str) and h]
        rec = self._state["worlds"].get(world_id, {})
        out: dict[str, Any] = {"type": "server", "session": world_id, "endpoints": [f"{h}:{port}" for h in hosts],
                               "owner": str(rec.get("owner", "")), "players": self.seats_of(rec)}
        if proc.get("wan"):
            out["wan"] = {"code": world_id}
        if proc.get("version"):  # T-1321: the client compares this before it connects (another version is REJECTed)
            out["version"] = str(proc["version"])
        if proc.get("protocol"):
            out["protocol"] = int(proc["protocol"])
        return out

    # --- T-1312: outside players (hole punch + relay) -----------------------------------------------------------------
    def wan_info(self, world_id: str) -> dict[str, Any]:
        """What the punch / relay routes need: {"running", "ready", "port", "endpoint" (public ip:port, "" = none)}."""
        with self._lock:
            proc = self._procs.get(world_id) if isinstance(world_id, str) else None
            if proc is None:
                return {"running": False, "ready": False, "port": 0, "endpoint": ""}
            return {"running": True, "ready": proc["state"] == "ready", "port": int(proc["port"]),
                    "endpoint": str(proc.get("wan", ""))}

    def punch_notify(self, world_id: str, endpoint: str) -> bool:
        """A player registered its public endpoint for this world: the world process punches to it from its game port
        (it reads punch.json, WorldPunch in the game). False when the world is not running."""
        with self._lock:
            if world_id not in self._procs:
                return False
            path = self.world_dir(world_id) / PUNCH_FILE
            now = self.clock()
            try:
                known = json.loads(path.read_text(encoding="utf-8")).get("endpoints", {})
                known = known if isinstance(known, dict) else {}
            except (OSError, json.JSONDecodeError, AttributeError):
                known = {}
            ttl = float(self.cfg["punch_ttl_seconds"])
            fresh = {e: float(t) for e, t in known.items() if isinstance(t, (int, float)) and now - float(t) <= ttl}
            fresh[endpoint] = now
            newest = dict(sorted(fresh.items(), key=lambda kv: kv[1])[-PUNCH_MAX_ENDPOINTS:])
            tmp = path.with_name(PUNCH_FILE + ".tmp")
            try:
                tmp.write_text(json.dumps({"endpoints": newest, "written": now}), encoding="utf-8")
                os.replace(tmp, path)
            except OSError as error:
                self.log(f"punch file failed world={world_id} error={error!r}")
                return False
            return True

    def _probe_wan(self, port: int) -> str:
        """The world port's public endpoint: STUN on the free port just before the world binds it (public_ip "auto"),
        the configured address with the world's port, or "" (no outside path)."""
        public = str(self.cfg.get("public_ip", "") or "").strip()
        if not public:
            return ""
        if public != "auto":
            return f"{public}:{port}"
        seen = ""
        try:
            seen = str(self.stun(port) or "")
        except Exception as error:  # a STUN failure must never stop a world from starting
            self.log(f"stun error port={port} error={error!r}")
        if seen:
            self._public_ip = seen.rsplit(":", 1)[0]
            return seen
        return f"{self._public_ip}:{port}" if self._public_ip else ""

    def _stun_probe(self, port: int) -> str:
        """RFC 5389 binding request from local UDP `port` to the first STUN server that answers: "ip:port" or ""."""
        timeout = float(self.cfg["stun_timeout_seconds"])
        for server in self.cfg["stun_servers"]:
            host, _, sport = str(server).rpartition(":")
            if not host or not sport.isdigit():
                continue
            try:
                with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
                    sock.bind(("0.0.0.0", port))
                    sock.settimeout(timeout)
                    seen = stun_binding(sock, (socket.gethostbyname(host), int(sport)))
                if seen:
                    return seen
            except OSError:
                continue
        return ""

    def _reply(self, world_id: str) -> dict[str, Any]:
        rec = self._state["worlds"].get(world_id, {})
        proc = self._procs.get(world_id)
        if proc is None:
            return {"status": "stopped", "world": world_id, "owner": rec.get("owner", "")}
        out = {"status": "ready" if proc["state"] == "ready" else "starting", "world": world_id,
               "owner": rec.get("owner", ""), "players": self.seats_of(rec)}
        if proc["state"] == "ready":
            out["session"] = self.spec(world_id)
        else:
            out["retry_seconds"] = 2
            build = self.build_version()  # T-1321: a starting world already says which version it will run
            if build:
                out["version"] = build
        return out

    def _ensure_running(self, world_id: str, events: list[tuple]) -> dict[str, Any]:
        if world_id in self._procs:
            return self._reply(world_id)
        if len(self._procs) >= int(self.cfg["max_worlds"]):
            return {**self._full_reply(), "world": world_id}
        port = self._free_port()
        if port <= 0:
            self.log(f"refused world={world_id} reason=no_free_port")
            return {**self._full_reply(), "world": world_id, "reason": "no_free_port"}
        rec = self._state["worlds"][world_id]
        save_dir = self.world_dir(world_id)
        save_dir.mkdir(parents=True, exist_ok=True)
        wan = self._probe_wan(port)  # T-1312: before the world binds the port (STUN needs it free)
        for stale in ("stop.request", "status.json", PUNCH_FILE):  # a status.json of the last run must not mark the new process ready
            try:
                (save_dir / stale).unlink(missing_ok=True)
            except OSError:
                pass
        try:
            with (save_dir / "server.log").open("a", encoding="utf-8") as out:
                out.write(f"---- world manager start {time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime(self.clock()))} ----" + os.linesep)
        except OSError:
            pass
        args = self._command(world_id, port, self.seats_of(rec))
        env = dict(os.environ)
        env.update({str(k): str(v) for k, v in dict(self.cfg["env"]).items()})
        try:
            proc = self.spawn(args, env, save_dir / "server.log")
        except OSError as error:
            self.log(f"start failed world={world_id} error={error!r}")
            return {"status": "error", "world": world_id, "reason": "start_failed"}
        self._procs[world_id] = {"proc": proc, "port": port, "state": "starting", "started": self.clock(),
                                 "stop_requested": None, "ready_seen": False, "wan": wan}
        self.log(f"start world={world_id} port={port} pid={getattr(proc, 'pid', 0)} loaded_from_save={(save_dir / 'world.cfg').is_file()}"
                 f" wan={wan or '-'}")
        return self._reply(world_id)

    def _command(self, world_id: str, port: int, players: int) -> list[str]:
        cfg = self.cfg
        game = [f"--server", f"--world={world_id}", f"--port={port}", f"--worlds-root={self.root}",
                f"--save-dir={self.world_dir(world_id)}", f"--idle-exit-minutes={float(cfg['idle_minutes']):g}",
                f"--max-sessions={int(cfg['max_worlds'])}", f"--max-fps={int(cfg['max_fps'])}",
                f"--status-seconds={float(cfg['status_seconds']):g}", f"--players={players}", "--mode=online"]
        game += [str(a) for a in cfg["extra_args"]]
        if cfg["wrapper"]:
            # hh-server.sh adds --headless -- itself
            return [str(cfg["wrapper"]), str(cfg["binary"])] + game
        return [str(cfg["binary"])] + [str(a) for a in cfg["binary_args"]] + ["--"] + game

    def _free_port(self) -> int:
        used = {p["port"] for p in self._procs.values()}
        for port in range(int(self.cfg["port_first"]), int(self.cfg["port_last"]) + 1):
            if port not in used and self.port_free(port):
                return port
        return 0

    @staticmethod
    def _port_free(port: int) -> bool:
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            try:
                sock.bind(("0.0.0.0", port))
                return True
            except OSError:
                return False

    @staticmethod
    def _spawn_process(args: list[str], env: dict[str, str], log_path: Path) -> Any:
        """Starts the world; a reader thread copies its stdout to server.log and marks the ready line."""
        proc = subprocess.Popen(args, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL,
                                text=True, encoding="utf-8", errors="replace", bufsize=1, start_new_session=True)
        proc.ready_seen = False  # type: ignore[attr-defined]

        def pump() -> None:
            with open(log_path, "a", encoding="utf-8") as out:
                for line in proc.stdout:  # type: ignore[union-attr]
                    out.write(line)
                    out.flush()
                    if READY_PREFIX in line:
                        version = READY_VERSION_RE.search(line)  # T-1321: the version and protocol this world runs
                        protocol = READY_PROTOCOL_RE.search(line)
                        proc.game_version = version.group(1) if version else ""  # type: ignore[attr-defined]
                        proc.game_protocol = int(protocol.group(1)) if protocol else 0  # type: ignore[attr-defined]
                        proc.ready_seen = True  # type: ignore[attr-defined]
            proc.stdout.close()  # type: ignore[union-attr]
        threading.Thread(target=pump, name="world-log", daemon=True).start()
        return proc

    def _read_status(self, world_id: str) -> dict[str, Any]:
        try:
            data = json.loads((self.world_dir(world_id) / "status.json").read_text(encoding="utf-8"))
            return data if isinstance(data, dict) else {}
        except (OSError, json.JSONDecodeError):
            return {}

    def _request_stop(self, world_id: str, reason: str) -> None:
        rec = self._procs.get(world_id)
        if rec is None or rec["stop_requested"] is not None:
            return
        try:
            (self.world_dir(world_id) / "stop.request").write_text(reason, encoding="utf-8")
        except OSError:
            pass
        rec["stop_requested"] = self.clock()
        self.log(f"stop.request world={world_id} reason={reason}")

    def _tick_locked(self, events: list[tuple]) -> None:
        now = self.clock()
        cfg = self.cfg
        for world_id in list(self._procs):
            rec = self._procs[world_id]
            proc = rec["proc"]
            code = proc.poll()
            if code is not None:
                status = self._read_status(world_id)
                self.log(f"exit world={world_id} code={code} port={rec['port']} uptime_s={now - rec['started']:.0f} "
                         f"was={rec['state']} last_day={status.get('day', '?')} last_money={status.get('money', '?')}")
                del self._procs[world_id]
                wrec = self._state["worlds"].get(world_id)
                if wrec is not None:
                    wrec["last_stopped"] = now
                    self._save_state()
                events.append(("stopped", world_id))
                continue
            if rec["state"] == "starting":
                status = self._read_status(world_id)
                own_status = status.get("ready") is True and int(status.get("pid", 0) or 0) in (0, int(getattr(proc, "pid", 0) or 0))
                if getattr(proc, "ready_seen", False) or own_status:
                    rec["state"] = "ready"
                    version = str(getattr(proc, "game_version", "") or "") or (str(status.get("version", "")) if own_status else "")
                    rec["version"] = version if VERSION_RE.match(version) else ""  # T-1321
                    protocol = getattr(proc, "game_protocol", 0)
                    rec["protocol"] = protocol if isinstance(protocol, int) and not isinstance(protocol, bool) else 0
                    if rec["protocol"]:
                        self._last_protocol = rec["protocol"]
                    self.log(f"ready world={world_id} port={rec['port']} after_s={now - rec['started']:.0f}"
                             f" version={rec['version'] or '?'} protocol={rec['protocol'] or '?'}")
                    wrec = self._state["worlds"][world_id]
                    events.append(("ready", world_id, wrec.get("owner", ""), self.spec(world_id),
                                   self.seats_of(wrec)))
                elif now - rec["started"] > float(cfg["start_timeout_seconds"]):
                    self.log(f"kill world={world_id} reason=start_timeout after_s={now - rec['started']:.0f}")
                    proc.kill()
                continue
            status = self._read_status(world_id)
            if int(status.get("players", 0) or 0) > 0:
                self._state["worlds"][world_id]["last_active"] = now
            bots = world_bots(status)
            if bots != rec.get("bots", 0):  # T-1324: hired bots in the world's free slots (the session list shows them)
                rec["bots"] = bots
                events.append(("bots", world_id, bots))
            idle_limit = float(cfg["idle_minutes"]) * 60.0
            if idle_limit > 0 and status.get("frozen") is True \
                    and float(status.get("empty_s", 0) or 0) > idle_limit + float(cfg["idle_grace_seconds"]):
                self._request_stop(world_id, "idle_backstop")
            if rec["stop_requested"] is not None and now - rec["stop_requested"] > float(cfg["stop_grace_seconds"]):
                self.log(f"kill world={world_id} reason=no_clean_stop after_s={now - rec['stop_requested']:.0f}")
                proc.kill()
                rec["stop_requested"] = now  # one kill per grace period
        if now - self._last_sweep >= float(cfg["retention_sweep_seconds"]):
            self._last_sweep = now
            self.sweep_retention()

    # --- retention --------------------------------------------------------------------------------------------------
    def sweep_retention(self) -> list[str]:
        """Deletes saves older than retention_days and logs each deletion. Running worlds are never deleted. Returns the
        deleted paths (tests)."""
        deleted: list[str] = []
        with self._lock:
            limit = float(self.cfg["retention_days"]) * DAY
            now = self.clock()
            if limit <= 0:
                return deleted
            for path in sorted(self.root.iterdir()) if self.root.is_dir() else []:
                if not path.is_dir() or not WORLD_ID_RE.match(path.name):
                    continue
                newest = self._newest_mtime(path)
                age = now - newest
                if age > limit and path.name not in self._procs:  # a running world is never deleted
                    for file in sorted(p for p in path.rglob("*") if p.is_file()):
                        file.unlink()
                        deleted.append(str(file))
                        self._retention_log(f"deleted world={path.name} file={file.relative_to(self.root)} age_days={age / DAY:.1f}")
                    shutil.rmtree(path, ignore_errors=True)
                    self._state["worlds"].pop(path.name, None)
                    self._retention_log(f"deleted world={path.name} (no activity for {age / DAY:.1f} days, limit {limit / DAY:g})")
                    continue
                players = path / "players"
                for file in sorted(players.glob("*.json")) if players.is_dir() else []:
                    if not PLAYER_FILE_RE.match(file.name):
                        continue
                    file_age = now - file.stat().st_mtime
                    if file_age > limit:
                        file.unlink()
                        (players / (file.stem + ".expired")).write_text(f"{now:.0f}", encoding="utf-8")
                        deleted.append(str(file))
                        self._retention_log(f"deleted player file world={path.name} file={file.relative_to(self.root)} "
                                            f"age_days={file_age / DAY:.1f} (the game drops this player's data on its next start)")
            for world_id, rec in list(self._state["worlds"].items()):
                members = rec.get("members", {})
                for tester_id, seen in list(members.items()):
                    if now - float(seen) > limit:
                        del members[tester_id]
                        self._retention_log(f"dropped member world={world_id} tester={tester_id} age_days={(now - float(seen)) / DAY:.1f}")
                if world_id not in self._procs and not self.world_dir(world_id).is_dir():
                    self._state["worlds"].pop(world_id, None)
            self._save_state()
        return deleted

    @staticmethod
    def _newest_mtime(path: Path) -> float:
        """Newest save-relevant file time in a world folder (status.json / server.log do not count); the folder's own
        time when it holds no file."""
        times = [f.stat().st_mtime for f in path.rglob("*") if f.is_file() and f.name not in NOT_SAVES]
        return max(times) if times else path.stat().st_mtime


def world_bots(status: dict[str, Any]) -> int:
    """T-1324: the hired bots a world's status.json reports (0 for a missing, older or broken value). Bots do not count toward
    server_max_players: a bot slot always gives way to a real player, and at most half of a world's slots are bots."""
    value = status.get("bots", 0)
    if isinstance(value, bool) or not isinstance(value, int):
        return 0
    return max(0, min(value, 4 // 2))


def stun_binding(sock: socket.socket, server: tuple[str, int]) -> str:
    """T-1312: one STUN binding request on `sock` (bound, with a timeout): the XOR-MAPPED-ADDRESS as "ip:port", "" when the
    answer has none. Raises OSError (socket.timeout) when nothing comes back."""
    txn = os.urandom(12)
    sock.sendto(struct.pack(">HHI", 1, 0, 0x2112A442) + txn, server)
    while True:
        data, _ = sock.recvfrom(2048)
        if len(data) >= 20 and data[8:20] == txn:
            break
    i = 20
    while i + 4 <= len(data):
        kind, size = struct.unpack(">HH", data[i:i + 4])
        value = data[i + 4:i + 4 + size]
        if kind == 0x20 and len(value) >= 8 and value[1] == 1:
            port = struct.unpack(">H", value[2:4])[0] ^ 0x2112
            ip = ".".join(str(b ^ m) for b, m in zip(value[4:8], struct.pack(">I", 0x2112A442)))
            return f"{ip}:{port}"
        i += 4 + ((size + 3) & ~3)
    return ""
