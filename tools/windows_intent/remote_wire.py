"""Codex Remote Control data plane for a single authorized F9 connection.

Format references and the MIT notice are in remote.md and NOTICE-remote.txt.
This module has no account, credential, network or filesystem access.
"""

import base64
import binascii
import json
import time
import uuid

from inbox import decode, require


CLIENT_NAME = "WindowsAgent"
TARGET = 100 * 1024
FRAME = 150 * 1024
MESSAGE = 64 * 1024 * 1024
PARTS = (MESSAGE + TARGET - 1) // TARGET
MAX_SEQ = (1 << 64) - 1


def encode(value):
    return json.dumps(value, separators=(",", ":"), ensure_ascii=False, allow_nan=False)


def identifier(value, size=128):
    return (
        type(value) is str
        and value.isprintable()
        and 0 < len(value.encode()) <= size
        and value.strip() == value
    )


def pair_request(client, code):
    require(identifier(client), "invalid_remote_client")
    require(isinstance(code, str) and code.isascii(), "invalid_pairing_code")
    code = "".join(code.replace("-", "").split()).upper()
    require(len(code) == 8 and code.isalnum(), "invalid_pairing_code")
    return {"client_id": client, "manual_pairing_code": code[:4] + "-" + code[4:]}


def environments(fetch):
    """Read all bounded pages. Ambiguous IDs and repeated cursors are terminal."""
    rows = {}
    cursor = None
    seen = set()
    for _ in range(32):
        page = fetch(cursor)
        require(
            type(page) is dict and type(page.get("items")) is list,
            "invalid_remote_hosts",
        )
        for host in page["items"]:
            require(type(host) is dict and len(rows) < 100, "invalid_remote_hosts")
            env = host.get("env_id")
            require(
                identifier(env) and type(host.get("online")) is bool,
                "invalid_remote_hosts",
            )
            require(env not in rows, "ambiguous_remote_host")
            rows[env] = host
        cursor = page.get("cursor")
        if cursor is None:
            return rows
        require(
            identifier(cursor, 1024) and cursor not in seen and len(rows) < 100,
            "invalid_remote_cursor",
        )
        seen.add(cursor)
    raise ValueError("invalid_remote_cursor")


def segments(meta, message):
    raw = encode(message).encode()
    require(len(raw) <= MESSAGE, "remote_message_too_large")
    if len(raw) <= TARGET:
        single = encode(dict(meta, type="client_message", message=message))
        if len(single.encode()) <= TARGET:
            yield single
            return
    # All parts of one logical RPC carry one sequence number. Split bytes,
    # never Unicode code points. Leave room for base64 and the routing data.
    count = max(2, (len(raw) + TARGET - 1) // TARGET)
    size = (len(raw) + count - 1) // count
    for i, pos in enumerate(range(0, len(raw), size)):
        piece = encode(
            dict(
                meta,
                type="client_message_chunk",
                segment_id=i,
                segment_count=count,
                message_size_bytes=len(raw),
                message_chunk_base64=base64.b64encode(raw[pos : pos + size]).decode(),
            )
        )
        require(len(piece.encode()) <= FRAME, "remote_frame_too_large")
        yield piece


class RelayStream:
    """One host, one fresh stream. A sequence gap never triggers replay."""

    def __init__(self, client, environment):
        require(identifier(client) and identifier(environment), "invalid_remote_target")
        self.client = client
        self.environment = environment
        self.stream = str(uuid.uuid4())
        self.next_out = 1
        self.last_in = None
        self.partial = {}
        self.buffered = 0

    def _address(self):
        require(self.next_out <= MAX_SEQ, "remote_sequence_exhausted")
        meta = dict(
            client_id=self.client,
            env_id=self.environment,
            stream_id=self.stream,
            seq_id=self.next_out,
        )
        self.next_out += 1
        return meta

    def send(self, message):
        require(type(message) is dict, "invalid_rpc_message")
        require(
            (self.next_out == 1) == (message.get("method") == "initialize"),
            "remote_initialize_required",
        )
        return segments(dict(self._address(), skip_history=False), message)

    def closing(self):
        return encode(dict(self._address(), type="client_closed"))

    def _fragment(self, seq, e):
        idx, count, total = (
            e.get(k) for k in ("segment_id", "segment_count", "message_size_bytes")
        )
        require(
            type(count) is int
            and 1 < count <= PARTS
            and type(idx) is int
            and 0 <= idx < count
            and type(total) is int
            and count <= total <= MESSAGE,
            "invalid_remote_fragment",
        )
        try:
            data = base64.b64decode(e.get("message_chunk_base64"), validate=True)
        except (ValueError, TypeError, binascii.Error):
            raise ValueError("invalid_remote_fragment") from None
        require(data and len(data) <= total, "invalid_remote_fragment")
        if seq not in self.partial:
            require(len(self.partial) < 8, "too_many_remote_assemblies")
            self.partial[seq] = (count, total, {}, time.monotonic())
        n, size, chunks, _ = self.partial[seq]
        require((n, size) == (count, total), "remote_fragment_conflict")
        if idx in chunks:
            require(chunks[idx] == data, "remote_fragment_conflict")
            return None
        require(self.buffered + len(data) <= MESSAGE, "remote_buffer_limit")
        require(
            sum(map(len, chunks.values())) + len(data) <= total,
            "invalid_remote_fragment",
        )
        chunks[idx] = data
        self.buffered += len(data)
        if len(chunks) < count:
            return None
        raw = b"".join(chunks[i] for i in range(count))
        require(len(raw) == total, "remote_fragment_size_mismatch")
        del self.partial[seq]
        self.buffered -= total
        message = decode(raw)
        require(type(message) is dict, "invalid_rpc_message")
        return message

    def check_deadline(self):
        require(
            all(time.monotonic() - a[3] < 15 for a in self.partial.values()),
            "remote_fragment_timeout",
        )

    def receive(self, raw):
        self.check_deadline()
        require(
            type(raw) in (str, bytes)
            and len(raw.encode() if type(raw) is str else raw) <= FRAME,
            "remote_frame_too_large",
        )
        e = decode(raw)
        require(type(e) is dict, "invalid_remote_frame")
        kind = e.get("type")
        if kind in ("ack", "pong"):
            return None
        require(
            kind in ("server_message", "server_message_chunk"),
            "unexpected_remote_event",
        )
        require(
            e.get("client_id") == self.client and e.get("env_id") == self.environment,
            "remote_host_mismatch",
        )
        require(identifier(e.get("stream_id")), "invalid_remote_stream")
        if e["stream_id"] != self.stream:
            return None
        seq = e.get("seq_id")
        require(type(seq) is int and 0 <= seq <= MAX_SEQ, "invalid_remote_sequence")
        if self.last_in is not None and seq <= self.last_in:
            return None
        if kind == "server_message_chunk":
            message = self._fragment(seq, e)
            if message is None:
                return None
        else:
            require(seq not in self.partial, "remote_fragment_conflict")
            message = e.get("message")
        require(
            (self.last_in is None or seq == self.last_in + 1)
            and not any(index < seq for index in self.partial),
            "remote_sequence_gap",
        )
        require(type(message) is dict, "invalid_rpc_message")
        require(
            message.get("type") != "error" or "id" in message, "remote_request_failed"
        )
        self.last_in = seq
        return message
