"""Tester checklist storage for the friends server (T-1050).

Checklists live in <dir>/<id>.json with a token_sha256; the plain token is never stored.
Submissions go to <dir>/<id>-submissions/<utc-timestamp>.json; re-submitting keeps history.
"""
from __future__ import annotations

import hashlib
import hmac
import json
import os
import re
import secrets
import tempfile
import threading
import time
from collections import deque
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

ID_RE = re.compile(r"[a-z0-9][a-z0-9_-]{2,63}")
TOKEN_RE = re.compile(r"[A-Za-z0-9_-]{16,128}")
MAX_SUBMIT_BYTES = 64 * 1024
RATE_LIMIT = (20, 60.0)  # requests per window, per checklist id and kind
PUBLIC_BASE = "https://updates.example.com"


class ChecklistError(Exception):
    def __init__(self, status: int, message: str) -> None:
        super().__init__(message)
        self.status = status
        self.message = message


def _hash(token: str) -> str:
    return hashlib.sha256(token.encode("utf-8")).hexdigest()


def create_checklist(source: Path, directory: Path) -> tuple[str, str]:
    """Copy a checklist definition into directory with a fresh token. Returns (id, plain token)."""
    data = json.loads(Path(source).read_text(encoding="utf-8"))
    cid = data.get("id", "")
    if not isinstance(cid, str) or not ID_RE.fullmatch(cid):
        raise ValueError("checklist id must match [a-z0-9][a-z0-9_-]{2,63}")
    if not isinstance(data.get("sections"), list):
        raise ValueError("checklist needs sections")
    token = secrets.token_urlsafe(24)
    data.pop("token", None)
    data["token_sha256"] = _hash(token)
    directory = Path(directory)
    directory.mkdir(parents=True, exist_ok=True)
    fd, temp = tempfile.mkstemp(prefix=".cl-", dir=str(directory))
    with os.fdopen(fd, "w", encoding="utf-8") as handle:
        json.dump(data, handle, indent=2, ensure_ascii=False)
    os.replace(temp, directory / f"{cid}.json")
    return cid, token


def checklist_url(cid: str, token: str, base: str = PUBLIC_BASE) -> str:
    return f"{base}/checklist.html?id={cid}&token={token}"


class ChecklistStore:
    def __init__(self, directory: Path, clock=time.time) -> None:
        self.dir = Path(directory)
        self.clock = clock
        self._lock = threading.Lock()
        self._rate: dict[str, deque] = {}

    def _rate_check(self, cid: str, kind: str) -> None:
        key = f"{cid if ID_RE.fullmatch(cid or '') else '_'}:{kind}"
        now = self.clock()
        events = self._rate.setdefault(key, deque())
        while events and now - events[0] > RATE_LIMIT[1]:
            events.popleft()
        if len(events) >= RATE_LIMIT[0]:
            raise ChecklistError(429, "rate limit exceeded")
        events.append(now)

    def _load(self, cid: str, token: str) -> dict[str, Any]:
        if not ID_RE.fullmatch(cid or "") or not TOKEN_RE.fullmatch(token or ""):
            raise ChecklistError(403, "invalid checklist or token")
        try:
            data = json.loads((self.dir / f"{cid}.json").read_text(encoding="utf-8"))
        except (OSError, ValueError):
            data = None
        stored = data.get("token_sha256", "") if isinstance(data, dict) else ""
        ok = hmac.compare_digest(_hash(token), stored or "0" * 64)
        if not ok or not stored:
            raise ChecklistError(403, "invalid checklist or token")
        return data

    def get(self, cid: str, token: str) -> dict[str, Any]:
        with self._lock:
            self._rate_check(cid, "get")
            data = self._load(cid, token)
        public = {k: v for k, v in data.items() if k != "token_sha256"}
        subdir = self.dir / f"{cid}-submissions"
        public["submission_count"] = len(list(subdir.glob("*.json"))) if subdir.is_dir() else 0
        return public

    def submit(self, cid: str, token: str, body: dict[str, Any]) -> dict[str, Any]:
        with self._lock:
            self._rate_check(cid, "submit")
            self._load(cid, token)
            if not isinstance(body.get("answers"), dict):
                raise ChecklistError(400, "answers must be an object")
            record = {k: v for k, v in body.items() if k != "token"}
            now = datetime.fromtimestamp(self.clock(), timezone.utc)
            record["received_utc"] = now.strftime("%Y-%m-%dT%H:%M:%SZ")
            subdir = self.dir / f"{cid}-submissions"
            subdir.mkdir(parents=True, exist_ok=True)
            stamp = now.strftime("%Y%m%dT%H%M%S") + f"{now.microsecond // 1000:03d}Z"
            target = subdir / f"{stamp}.json"
            n = 1
            while target.exists():
                target = subdir / f"{stamp}-{n}.json"
                n += 1
            record["revision"] = len(list(subdir.glob("*.json"))) + 1
            fd, temp = tempfile.mkstemp(prefix=".sub-", dir=str(subdir))
            with os.fdopen(fd, "w", encoding="utf-8") as handle:
                json.dump(record, handle, indent=2, ensure_ascii=False)
            os.replace(temp, target)
            return {"ok": True, "received_utc": record["received_utc"], "revision": record["revision"]}
