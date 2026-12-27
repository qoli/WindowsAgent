"""Bounded loopback-only Qwen4 selector for the price bridge."""

import http.client
import json
import time


class ModelUnavailable(Exception):
    """No usable decision. Neither a veto nor a price."""


class Qwen:
    MODEL = "qwen4-35b-a3b-ud-iq4_xs"

    def __init__(self, port):
        if type(port) is not int or not 1024 <= port <= 65535:
            raise ValueError("invalid Qwen4 port")
        self.port = port

    def complete(self, messages, schema, deadline, cancelled):
        """No redirects, proxy settings, prompt logging, retries or alternative models."""
        remaining = deadline - time.monotonic()
        if cancelled.is_set() or remaining <= 0:
            raise ModelUnavailable("expired")
        output = {
            "type": "json_schema",
            "json_schema": {"name": "approval", "strict": True, "schema": schema},
        }
        body = json.dumps(
            dict(
                model=self.MODEL,
                messages=messages,
                stream=False,
                temperature=0,
                reasoning_effort="off",
                max_tokens=64,
                response_format=output,
            ),
            ensure_ascii=False,
        ).encode()
        if len(body) > 24576:
            raise ModelUnavailable("prompt too long")
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=remaining)
        try:
            conn.request(
                "POST",
                "/v1/chat/completions",
                body,
                {"Content-Type": "application/json", "Connection": "close"},
            )
            reply = conn.getresponse()
            if reply.status != 200:
                raise ModelUnavailable("model HTTP error")
            data = reply.read(32769)
            if len(data) > 32768 or cancelled.is_set() or time.monotonic() > deadline:
                raise ModelUnavailable("expired or oversized reply")
            result = json.loads(data)
            (answer,) = result["choices"]
            if result["model"] != self.MODEL or answer["finish_reason"] != "stop":
                raise ModelUnavailable("model or finish reason")
            content = answer["message"]["content"]
            if not isinstance(content, str) or not content or len(content) > 256:
                raise ModelUnavailable("content")
            return content
        except (
            OSError,
            http.client.HTTPException,
            KeyError,
            TypeError,
            ValueError,
            RecursionError,
        ) as exc:
            raise ModelUnavailable(type(exc).__name__) from exc
        finally:
            conn.close()
