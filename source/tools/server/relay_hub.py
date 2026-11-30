"""T-1298: game-traffic relay over WebSocket for players whose network cannot be hole-punched (docs/tech/nat-traversal.md).

The relay is the safety net behind LAN -> Tailscale -> UDP hole punching. It carries the raw ENet UDP datagrams of a
listen-server game inside WebSocket binary frames, so it works through our HTTPS Funnel (TCP only) for any guest:
symmetric NAT, carrier-grade NAT, UDP blocked.

    host game  --ws /friends/relay/host?code=C-->  relay  <--ws /friends/relay/join?code=C--  guest game

Host frames carry a 2-byte big-endian guest id in front of each datagram; guest frames are the bare datagram. Text frames
are small JSON control messages:
  relay -> host  {"t":"open","id":n} / {"t":"close","id":n} / {"t":"punch","endpoint":"ip:port"}
  host -> relay  {"t":"hello","endpoint":"ip:port"|"","nat":"cone|symmetric|unknown|blocked"}

T-1312: a server world (world_manager.py) runs on THIS machine, so it needs no host socket: a relayed player of a world
(/friends/relay/join?code=<world id>) gets one UDP socket on 127.0.0.1 that talks to the world's game port, and the world's
ENet sees an ordinary peer (open_world_guest / serve_world_guest). Same frames, limits and byte log as a hosted game.

Limits: MAX_HOSTS live relay codes, MAX_GUESTS per code, MAX_FRAME bytes per datagram, a token bucket of bytes per
session (both directions together; frames over it are dropped like UDP would, ENet resends what matters). Bytes are logged
when a guest leaves. Standard library only; one thread per connection (the HTTP server is a ThreadingHTTPServer).
"""

from __future__ import annotations

import base64
import hashlib
import json
import logging
import socket
import struct
import threading
import time
from typing import Any, Callable

WS_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
OP_CONT, OP_TEXT, OP_BINARY, OP_CLOSE, OP_PING, OP_PONG = 0x0, 0x1, 0x2, 0x8, 0x9, 0xA

MAX_HOSTS = 32
MAX_GUESTS = 15  # 16 players per world (scale-to-16 rule), the host is the 16th
MAX_FRAME = 4096  # ENet datagrams stay under the 1400-byte MTU; anything bigger is not ours
MAX_CONTROL = 1024
DEFAULT_BYTES_PER_SECOND = 256 * 1024  # 8 players measured at 65 KB/s host upload (multiplayer.md, T-296)
PING_SECONDS = 15.0
IDLE_SECONDS = 45.0

log = logging.getLogger("relay")


class WsClosed(Exception):
    pass


def accept_key(key: str) -> str:
    return base64.b64encode(hashlib.sha1((key + WS_GUID).encode("ascii")).digest()).decode("ascii")


def encode_frame(opcode: int, payload: bytes, mask: bytes | None = None) -> bytes:
    """One unfragmented frame. Servers send unmasked; `mask` (4 bytes) is for test clients."""
    head = bytes([0x80 | opcode])
    size = len(payload)
    mask_bit = 0x80 if mask else 0
    if size < 126:
        head += bytes([mask_bit | size])
    elif size < 65536:
        head += bytes([mask_bit | 126]) + struct.pack(">H", size)
    else:
        head += bytes([mask_bit | 127]) + struct.pack(">Q", size)
    if mask:
        payload = bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
        return head + mask + payload
    return head + payload


class WsConn:
    """Server side of one upgraded connection. recv() returns (opcode, payload) for text/binary messages and answers
    pings itself; send_* are thread-safe."""

    def __init__(self, sock: socket.socket, max_message: int = MAX_FRAME) -> None:
        self.sock = sock
        self._buf = bytearray()  # own buffer: a timeout never loses bytes (a socket makefile's buffer can)
        self.max_message = max_message
        self.lock = threading.Lock()
        self.closed = False
        self.last_rx = time.monotonic()
        try:
            sock.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
        except OSError:
            pass

    def _read(self, n: int) -> bytes:
        while len(self._buf) < n:
            try:
                chunk = self.sock.recv(65536)
            except socket.timeout:
                if self._buf:
                    continue  # a frame is half in: keep reading it
                raise
            if not chunk:
                raise WsClosed("eof")
            self._buf += chunk
        data = bytes(self._buf[:n])
        del self._buf[:n]
        return data

    def recv(self) -> tuple[int, bytes]:
        message = b""
        message_op = None
        while True:
            b0, b1 = self._read(2)
            fin, opcode = b0 & 0x80, b0 & 0x0F
            size = b1 & 0x7F
            if size == 126:
                size = struct.unpack(">H", self._read(2))[0]
            elif size == 127:
                size = struct.unpack(">Q", self._read(8))[0]
            if size > max(self.max_message, MAX_CONTROL):
                raise WsClosed("frame too large")
            mask = self._read(4) if b1 & 0x80 else None
            payload = self._read(size) if size else b""
            if mask:
                payload = bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
            self.last_rx = time.monotonic()
            if opcode == OP_PING:
                self._send(OP_PONG, payload[:125])
                continue
            if opcode == OP_PONG:
                continue
            if opcode == OP_CLOSE:
                self.close()
                raise WsClosed("closed by peer")
            if opcode in (OP_TEXT, OP_BINARY):
                message_op, message = opcode, payload
            elif opcode == OP_CONT and message_op is not None:
                message += payload
            else:
                raise WsClosed("protocol error")
            if len(message) > self.max_message:
                raise WsClosed("message too large")
            if fin:
                return message_op, message

    def _send(self, opcode: int, payload: bytes) -> None:
        frame = encode_frame(opcode, payload)
        with self.lock:
            if self.closed:
                raise WsClosed("closed")
            try:
                self.sock.sendall(frame)
            except OSError as error:
                self.closed = True
                raise WsClosed(str(error))

    def send_binary(self, payload: bytes) -> None:
        self._send(OP_BINARY, payload)

    def send_json(self, body: dict[str, Any]) -> None:
        self._send(OP_TEXT, json.dumps(body, separators=(",", ":")).encode("utf-8"))

    def ping(self) -> None:
        self._send(OP_PING, b"hh")

    def close(self) -> None:
        with self.lock:
            if self.closed:
                return
            self.closed = True
            try:
                self.sock.sendall(encode_frame(OP_CLOSE, struct.pack(">H", 1000)))
            except OSError:
                pass
        try:
            self.sock.shutdown(socket.SHUT_RDWR)
        except OSError:
            pass


class TokenBucket:
    def __init__(self, rate: float, burst: float, clock: Callable[[], float] = time.monotonic) -> None:
        self.rate, self.burst, self.clock = rate, burst, clock
        self.tokens = burst
        self.stamp = clock()
        self.lock = threading.Lock()

    def take(self, n: int) -> bool:
        with self.lock:
            now = self.clock()
            self.tokens = min(self.burst, self.tokens + (now - self.stamp) * self.rate)
            self.stamp = now
            if self.tokens < n:
                return False
            self.tokens -= n
            return True


class HostLink:
    def __init__(self, code: str, tester: str, conn: WsConn, bucket: TokenBucket) -> None:
        self.code, self.tester, self.conn, self.bucket = code, tester, conn, bucket
        self.guests: dict[int, GuestLink] = {}
        self.endpoint = ""
        self.nat = ""
        self.next_id = 1
        self.dropped = 0


class GuestLink:
    def __init__(self, guest_id: int, tester: str, conn: WsConn) -> None:
        self.id, self.tester, self.conn = guest_id, tester, conn
        self.up = 0  # guest -> host bytes
        self.down = 0  # host -> guest bytes
        self.started = time.monotonic()


class RelayError(Exception):
    def __init__(self, status: int, message: str) -> None:
        super().__init__(message)
        self.status = status
        self.message = message


class WorldGuest:
    """T-1312: one relayed player of a server world on this machine: its WebSocket and its UDP socket to the world port."""

    def __init__(self, world: str, tester: str, conn: WsConn, udp: socket.socket, bucket: TokenBucket) -> None:
        self.world, self.tester, self.conn, self.udp, self.bucket = world, tester, conn, udp, bucket
        self.up = 0  # player -> world bytes
        self.down = 0  # world -> player bytes
        self.dropped = 0
        self.started = time.monotonic()


class RelayHub:
    def __init__(self, bytes_per_second: Callable[[], float] | None = None) -> None:
        self._lock = threading.Lock()
        self._hosts: dict[str, HostLink] = {}
        self._rate = bytes_per_second or (lambda: DEFAULT_BYTES_PER_SECOND)
        self._world_guests: dict[str, set[WorldGuest]] = {}  # T-1312: world id -> relayed players
        self._world_buckets: dict[str, TokenBucket] = {}  # T-1312: one byte budget per world (like one per hosted session)

    # ---- queries (used by /friends/relay/status and the punch rendezvous) ----
    def host_info(self, code: str) -> dict[str, Any]:
        with self._lock:
            link = self._hosts.get(code)
            if link is None:
                return {"host_online": False, "host_endpoint": "", "host_nat": "", "guests": 0}
            return {"host_online": True, "host_endpoint": link.endpoint, "host_nat": link.nat, "guests": len(link.guests)}

    def host_tester(self, code: str) -> str:
        with self._lock:
            link = self._hosts.get(code)
            return link.tester if link else ""

    def notify_punch(self, code: str, endpoint: str) -> bool:
        """Tells the host game at once that a guest registered its public endpoint (no polling on the host side)."""
        with self._lock:
            link = self._hosts.get(code)
        if link is None:
            return False
        try:
            link.conn.send_json({"t": "punch", "endpoint": endpoint})
            return True
        except WsClosed:
            return False

    def stats(self) -> dict[str, Any]:
        with self._lock:
            return {"hosts": len(self._hosts), "guests": sum(len(h.guests) for h in self._hosts.values())}

    # ---- T-1312: relayed players of a server world on this machine ----
    def open_world_guest(self, world: str, tester: str, conn: WsConn, port: int, max_guests: int = MAX_GUESTS) -> WorldGuest:
        """A relayed player of `world`: a UDP socket on 127.0.0.1 connected to the world's game port."""
        if not 0 < int(port) < 65536:
            raise RelayError(404, "world is not running")
        with self._lock:
            guests = self._world_guests.setdefault(world, set())
            if len(guests) >= max(1, int(max_guests)):
                raise RelayError(429, "too many guests")
            bucket = self._world_buckets.get(world)
            if bucket is None:
                rate = float(self._rate())
                bucket = self._world_buckets[world] = TokenBucket(rate, rate * 2)
            udp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
            try:
                udp.bind(("127.0.0.1", 0))
                udp.connect(("127.0.0.1", int(port)))
            except OSError:
                udp.close()
                raise RelayError(503, "world port not reachable")
            guest = WorldGuest(world, tester, conn, udp, bucket)
            guests.add(guest)
        log.info("relay world=%s guest=%s open local_port=%d -> %d", world, tester, udp.getsockname()[1], int(port))
        return guest

    def world_guest_count(self, world: str) -> int:
        with self._lock:
            return len(self._world_guests.get(world, ()))

    def serve_world_guest(self, guest: WorldGuest) -> None:
        """Pumps both ways until the player or the world goes away. Runs on the player's handler thread (+ one reader)."""
        reader = threading.Thread(target=self._world_down, args=(guest,), name="relay-world-down", daemon=True)
        reader.start()
        try:
            for opcode, payload in self._frames(guest.conn):
                if opcode != OP_BINARY or not payload:
                    continue
                if not guest.bucket.take(len(payload)):
                    guest.dropped += 1
                    continue
                try:
                    guest.udp.send(payload)
                    guest.up += len(payload)
                except OSError:  # the world port is gone (ICMP unreachable): ENet on the player side times out
                    guest.dropped += 1
        finally:
            self._close_world_guest(guest)
            reader.join(timeout=2.0)

    def _world_down(self, guest: WorldGuest) -> None:
        guest.udp.settimeout(1.0)
        while not guest.conn.closed:
            try:
                data = guest.udp.recv(65536)
            except socket.timeout:
                continue
            except ConnectionRefusedError:  # nothing listens on the world port right now
                continue
            except OSError:
                break
            if not data or len(data) > MAX_FRAME:
                continue
            if not guest.bucket.take(len(data)):
                guest.dropped += 1
                continue
            try:
                guest.conn.send_binary(data)
                guest.down += len(data)
            except WsClosed:
                break

    def _close_world_guest(self, guest: WorldGuest) -> None:
        with self._lock:
            guests = self._world_guests.get(guest.world)
            known = guests is not None and guest in guests
            if known:
                guests.discard(guest)
                if not guests:
                    del self._world_guests[guest.world]
                    self._world_buckets.pop(guest.world, None)
        guest.conn.close()
        try:
            guest.udp.close()
        except OSError:
            pass
        if known:
            log.info("relay world=%s guest=%s up=%d down=%d dropped=%d seconds=%.1f", guest.world, guest.tester, guest.up,
                     guest.down, guest.dropped, time.monotonic() - guest.started)

    # ---- host side ----
    def add_host(self, code: str, tester: str, conn: WsConn) -> HostLink:
        rate = float(self._rate())
        with self._lock:
            old = self._hosts.get(code)
            if old is not None and old.tester != tester:
                raise RelayError(409, "code in use")
            if old is None and len(self._hosts) >= MAX_HOSTS:
                raise RelayError(503, "relay full")
            link = HostLink(code, tester, conn, TokenBucket(rate, rate * 2))
            self._hosts[code] = link
        if old is not None:  # the same host reconnected: its old socket and guests go
            self._drop_host(old)
        return link

    def remove_host(self, link: HostLink) -> None:
        with self._lock:
            if self._hosts.get(link.code) is link:
                del self._hosts[link.code]
        self._drop_host(link)

    def _drop_host(self, link: HostLink) -> None:
        link.conn.close()
        for guest in list(link.guests.values()):
            guest.conn.close()

    def serve_host(self, link: HostLink) -> None:
        """Reads the host's frames until it goes away. Runs on the host's handler thread."""
        try:
            for opcode, payload in self._frames(link.conn):
                if opcode == OP_BINARY:
                    if len(payload) < 3:
                        continue
                    guest = link.guests.get(struct.unpack(">H", payload[:2])[0])
                    if guest is None:
                        continue
                    data = payload[2:]
                    if not link.bucket.take(len(data)):
                        link.dropped += 1
                        continue
                    try:
                        guest.conn.send_binary(data)
                        guest.down += len(data)
                    except WsClosed:
                        pass
                elif opcode == OP_TEXT:
                    self._host_control(link, payload)
        finally:
            self.remove_host(link)

    @staticmethod
    def _host_control(link: HostLink, payload: bytes) -> None:
        try:
            body = json.loads(payload.decode("utf-8"))
        except (ValueError, UnicodeDecodeError):
            return
        if not isinstance(body, dict) or body.get("t") != "hello":
            return
        endpoint = body.get("endpoint", "")
        nat = body.get("nat", "")
        link.endpoint = endpoint if isinstance(endpoint, str) and len(endpoint) <= 64 else ""
        link.nat = nat if isinstance(nat, str) and len(nat) <= 16 else ""

    # ---- guest side ----
    def add_guest(self, code: str, tester: str, conn: WsConn) -> tuple[HostLink, GuestLink]:
        with self._lock:
            link = self._hosts.get(code)
            if link is None:
                raise RelayError(404, "host is not online")
            if len(link.guests) >= MAX_GUESTS:
                raise RelayError(429, "too many guests")
            for _ in range(65535):
                guest_id = link.next_id
                link.next_id = link.next_id % 65535 + 1
                if guest_id not in link.guests:
                    break
            guest = GuestLink(guest_id, tester, conn)
            link.guests[guest_id] = guest
        try:
            link.conn.send_json({"t": "open", "id": guest_id})
        except WsClosed:
            self.remove_guest(link, guest)
            raise RelayError(404, "host is not online")
        return link, guest

    def remove_guest(self, link: HostLink, guest: GuestLink) -> None:
        with self._lock:
            known = link.guests.pop(guest.id, None) is guest
        guest.conn.close()
        if known:
            try:
                link.conn.send_json({"t": "close", "id": guest.id})
            except WsClosed:
                pass
            log.info("relay code=%s.. host=%s guest=%s up=%d down=%d dropped=%d seconds=%.1f", link.code[:4], link.tester,
                     guest.tester, guest.up, guest.down, link.dropped, time.monotonic() - guest.started)

    def serve_guest(self, link: HostLink, guest: GuestLink) -> None:
        prefix = struct.pack(">H", guest.id)
        try:
            for opcode, payload in self._frames(guest.conn):
                if opcode != OP_BINARY or not payload:
                    continue
                if not link.bucket.take(len(payload)):
                    link.dropped += 1
                    continue
                try:
                    link.conn.send_binary(prefix + payload)
                    guest.up += len(payload)
                except WsClosed:
                    break
        finally:
            self.remove_guest(link, guest)

    @staticmethod
    def _frames(conn: WsConn):
        """Yields (opcode, payload); pings the peer when quiet and ends after IDLE_SECONDS without any frame."""
        conn.sock.settimeout(PING_SECONDS)
        while not conn.closed:
            try:
                yield conn.recv()
            except socket.timeout:
                if time.monotonic() - conn.last_rx > IDLE_SECONDS:
                    return
                try:
                    conn.ping()
                except WsClosed:
                    return
            except (WsClosed, OSError, ValueError):
                return
