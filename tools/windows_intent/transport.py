"""F9 journal, cancellation markers and the display-only reply mailbox."""

from pathlib import Path
import re
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from windows_companion.connection import (
    CLIENT as CLIENT,
    SFTP as Channel,
    TransportError as TransportError,
)

REMOTE = re.compile(r'/[A-Za-z]:/[^\\\r\n"\x00*?\[\]]+/WindowsIntent')
FILE = re.compile(r"(?:index\.json|queue\.json|status\.json|frames/[0-9a-f]{32}\.jpg)")


class SFTP(Channel):
    directories = REMOTE
    files = FILE

    def transition(self, bid, before, after):
        # Windows and the sender contend for one exact file. A failed
        # SFTP rename grants no permission to forward the corresponding prompt.
        choices = {
            "waiting": {"dispatching", "answering", "done", "cancelled"},
            "dispatching": {"waiting", "answering", "done", "cancelled"},
            "answering": {"done"},
        }
        if not re.fullmatch("[0-9a-f]{32}", bid) or after not in choices.get(
            before, ()
        ):
            raise ValueError("invalid_queue_transition")
        base = f"{self.directory}/queue/{bid}."
        self._send(f'@rename "{base}{before}" "{base}{after}"')

    def answer(self, body, xml, reference=None):
        """Commit the scene before its digest and routing envelope."""
        if (
            not 0 < len(body) <= 8192
            or not 0 < len(xml) <= 4096
            or (reference is not None and not 0 < len(reference) <= 32 << 20)
        ):
            raise ValueError("answer_too_large")
        file = Path(self.tmp.name) / "reply"
        try:
            for name, data in (
                ("reference.jpg", reference),
                ("overlay.xml", xml),
                ("answer.json", body),
            ):
                if data is None:
                    continue
                file.write_bytes(data)
                path = self.directory + "/" + name
                self._send(f'@put reply "{path}.part"')
                self._send(f'@rename "{path}.part" "{path}"')
        finally:
            file.unlink(missing_ok=True)
