"""Bounded WSS connection for the Mac sender. Nothing here can replay an RPC."""

import asyncio
import inspect

from codex_rpc import TIMEOUT
from inbox import require
from remote_wire import CLIENT_NAME, FRAME


class RelaySocket:
    """Serialize TLS reads and writes on one private loop, including the upgrade.

    The caller is a synchronous, single-threaded worker. Polling at zero waits
    for one event-loop tick and retains the outstanding receive across polls.
    """

    def __init__(self, url, tls, headers):
        try:
            from websockets.asyncio.client import connect
        except ImportError:
            raise ValueError("websockets_required") from None
        require(hasattr(connect, "process_redirect"), "websockets_version_unsupported")

        class Pinned(connect):
            def process_redirect(self, exc):
                # Never forward grant headers to a redirect.
                return exc

        async def open_stream():
            options = {}
            if "proxy" in inspect.signature(connect).parameters:
                options["proxy"] = None
            attempt = Pinned(
                url,
                ssl=tls,
                user_agent_header=CLIENT_NAME,
                additional_headers={**headers, "originator": CLIENT_NAME},
                compression=None,
                max_size=FRAME,
                open_timeout=TIMEOUT,
                close_timeout=1,
                **options,
            )
            try:
                return await attempt
            except BaseException:
                # A denied upgrade may have initiated TLS shutdown without
                # waiting for the corresponding TCP close notification.
                connection = getattr(attempt, "connection", None)
                if connection is not None:
                    try:
                        await asyncio.wait_for(connection.wait_closed(), 1)
                    except asyncio.TimeoutError:
                        connection.transport.abort()
                        await asyncio.wait_for(connection.wait_closed(), 1)
                raise

        self.loop = asyncio.new_event_loop()
        self.ws = self.pending = None
        try:
            self.ws = self.loop.run_until_complete(open_stream())
        except BaseException:
            self.close()
            raise

    def send(self, packet):
        self.loop.run_until_complete(asyncio.wait_for(self.ws.send(packet), TIMEOUT))

    def recv(self, timeout):
        if self.pending is None:
            self.pending = self.loop.create_task(self.ws.recv())
        ready, _ = self.loop.run_until_complete(
            asyncio.wait({self.pending}, timeout=timeout)
        )
        if not ready:
            raise TimeoutError
        task, self.pending = self.pending, None
        return task.result()

    def close(self):
        if self.loop.is_closed():
            return

        async def shutdown():
            if self.pending is not None:
                self.pending.cancel()
                await asyncio.gather(self.pending, return_exceptions=True)
            if self.ws is not None:
                try:
                    await self.ws.close()
                finally:
                    # On Python 3.10 a peer-initiated TLS shutdown may leave the
                    # asyncio wrapper open after the underlying FD is gone.
                    self.ws.transport.close()

        try:
            self.loop.run_until_complete(shutdown())
        finally:
            self.loop.close()
