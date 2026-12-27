"""Boundaries observed by a fresh Remote Control data stream."""

import base64
import json
import unittest
from unittest.mock import patch

from remote_client import host_key
import remote_wire as wire


def b64(data):
    return base64.b64encode(data).decode()


class WireTests(unittest.TestCase):
    def setUp(self):
        self.stream = wire.RelayStream("controller", "owner")
        self.target = dict(
            client_id="controller", env_id="owner", stream_id=self.stream.stream
        )

    def inbound(self, seq, **fields):
        row = dict(
            self.target,
            type="server_message",
            seq_id=seq,
            message=dict(id=seq, result={}),
        )
        row.update(fields)
        return self.stream.receive(wire.encode(row))

    def chunk(self, idx, data, length, seq=1, **fields):
        obj = dict(
            self.target,
            type="server_message_chunk",
            seq_id=seq,
            segment_count=2,
            segment_id=idx,
            message_size_bytes=length,
            message_chunk_base64=b64(data),
        )
        obj.update(fields)
        return self.stream.receive(wire.encode(obj))

    def test_initialize_then_one_sequence_per_rpc_including_utf8_parts(self):
        with self.assertRaisesRegex(ValueError, "remote_initialize_required"):
            self.stream.send({"method": "thread/read"})
        init = dict(method="initialize", id=1)
        (raw,) = self.stream.send(init)
        self.assertEqual(
            json.loads(raw),
            dict(
                self.target,
                type="client_message",
                skip_history=False,
                seq_id=1,
                message=init,
            ),
        )
        with self.assertRaisesRegex(ValueError, "remote_initialize_required"):
            self.stream.send(init)
        # Intentionally include an emoji and CJK characters crossing byte boundaries.
        obj = dict(id=2, method="turn/start", params=dict(text="中🌿文" * 24000))
        pieces = list(self.stream.send(obj))
        self.assertEqual(len(pieces), 3)
        raw = bytearray()
        for i, piece in enumerate(pieces):
            self.assertLessEqual(len(piece.encode()), wire.FRAME)
            e = json.loads(piece)
            raw.extend(base64.b64decode(e.pop("message_chunk_base64"), validate=True))
            self.assertEqual(
                e,
                dict(
                    self.target,
                    type="client_message_chunk",
                    seq_id=2,
                    skip_history=False,
                    segment_count=3,
                    segment_id=i,
                    message_size_bytes=len(wire.encode(obj).encode()),
                ),
            )
        self.assertEqual(json.loads(raw), obj)
        self.assertEqual(
            json.loads(self.stream.closing()),
            dict(self.target, type="client_closed", seq_id=3),
        )

    def test_non_rpc_control_packets_stale_stream_duplicate_and_loss(self):
        for kind in ("ack", "pong"):
            self.assertIsNone(self.stream.receive(wire.encode(dict(type=kind))))
        other = wire.RelayStream("controller", "owner")
        self.assertIsNone(self.inbound(9, stream_id=other.stream))
        self.assertEqual(self.inbound(4)["id"], 4)
        self.assertIsNone(self.inbound(4))
        self.assertEqual(self.inbound(5)["id"], 5)
        with self.assertRaisesRegex(ValueError, "remote_sequence_gap"):
            self.inbound(7)

    def test_out_of_order_fragments_duplicates_and_release(self):
        data = wire.encode({"id": 2, "result": "截圖"}).encode()
        a, b = data[:-3], data[-3:]
        self.assertIsNone(self.chunk(1, b, len(data)))
        self.assertIsNone(self.chunk(1, b, len(data)))
        self.assertEqual(self.stream.buffered, len(b))
        self.assertEqual(self.chunk(0, a, len(data)), json.loads(data))
        self.assertEqual((self.stream.buffered, self.stream.partial), (0, {}))
        self.assertIsNone(self.chunk(1, b, len(data)))

    def test_no_interleaved_or_conflicting_substitution(self):
        self.assertIsNone(self.chunk(0, b"{", 2))
        for run, error in (
            (lambda: self.chunk(0, b"[", 2), "remote_fragment_conflict"),
            (lambda: self.chunk(1, b"}", 3), "remote_fragment_conflict"),
            (lambda: self.inbound(1), "remote_fragment_conflict"),
            (lambda: self.inbound(2), "remote_sequence_gap"),
        ):
            with self.assertRaisesRegex(ValueError, error):
                run()

    def test_fragment_limits_and_deadline(self):
        with patch("remote_wire.time.monotonic", return_value=10):
            for i in range(8):
                self.chunk(0, b"{", 2, seq=i)
            with self.assertRaisesRegex(ValueError, "too_many_remote_assemblies"):
                self.chunk(0, b"{", 2, seq=8)
        with patch("remote_wire.time.monotonic", return_value=25):
            with self.assertRaisesRegex(ValueError, "remote_fragment_timeout"):
                self.stream.check_deadline()

    def test_invalid_sizes_and_malformed_content(self):
        for kw in (
            dict(segment_id=-1),
            dict(segment_id=2),
            dict(segment_id=True),
            dict(segment_count=wire.PARTS + 1),
            dict(segment_count=1),
            dict(message_size_bytes=wire.MESSAGE + 1),
            dict(message_size_bytes=0),
            dict(message_chunk_base64="@@"),
            dict(message_chunk_base64=None),
        ):
            with (
                self.subTest(kw=kw),
                self.assertRaisesRegex(ValueError, "invalid_remote_fragment"),
            ):
                self.chunk(0, b"{", 2, **kw)
        self.chunk(0, b"{", 3)
        with self.assertRaisesRegex(ValueError, "remote_fragment_size_mismatch"):
            self.chunk(1, b"}", 3)
        with self.assertRaisesRegex(ValueError, "remote_frame_too_large"):
            self.stream.receive("x" * (wire.FRAME + 1))

    def test_null_result_and_other_invalid_messages(self):
        self.chunk(0, b"nu", 4)
        with self.assertRaisesRegex(ValueError, "invalid_rpc_message"):
            self.chunk(1, b"ll", 4)
        for kw, error in (
            (dict(client_id="else"), "remote_host_mismatch"),
            (dict(env_id="else"), "remote_host_mismatch"),
            (dict(stream_id=None), "invalid_remote_stream"),
            (dict(message=[]), "invalid_rpc_message"),
            (dict(message={"type": "error"}), "remote_request_failed"),
            (dict(type="command"), "unexpected_remote_event"),
        ):
            with self.subTest(kw=kw), self.assertRaisesRegex(ValueError, error):
                self.inbound(4, **kw)
        for value in (None, True, -1, wire.MAX_SEQ + 1):
            with self.assertRaisesRegex(ValueError, "invalid_remote_sequence"):
                self.inbound(value)

    def test_host_inventory_pagination_and_fingerprint_scope(self):
        h = dict(env_id="env", online=True)
        self.assertEqual(wire.environments(lambda _: dict(items=[h])), {"env": h})
        for get, error in (
            (lambda _: dict(items=[h, h]), "ambiguous_remote_host"),
            (lambda _: dict(items=[], cursor="repeat"), "invalid_remote_cursor"),
            (lambda _: dict(items=[dict(h, online=1)]), "invalid_remote_hosts"),
            (
                lambda _: dict(items=[dict(h, env_id=str(i)) for i in range(101)]),
                "invalid_remote_hosts",
            ),
        ):
            with self.assertRaisesRegex(ValueError, error):
                wire.environments(get)
        self.assertEqual(
            len(
                {
                    host_key(a, b, c)
                    for a, b, c in (
                        ("https://a", "b", "c"),
                        ("https://a", "d", "c"),
                        ("https://a", "b", "e"),
                        ("https://f", "b", "c"),
                    )
                }
            ),
            4,
        )

    def test_pairing_code_strict_ascii(self):
        self.assertEqual(
            wire.pair_request("demo", "t e-st \tOnLy"),
            dict(client_id="demo", manual_pairing_code="TEST-ONLY"),
        )
        for value in ("", None, "test_only", "ＴｅｓｔＯｎｌｙ", "testonly1"):
            with self.assertRaisesRegex(ValueError, "invalid_pairing_code"):
                wire.pair_request("demo", value)
