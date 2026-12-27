"""Typed Remote Control v3 device proofs for WindowsAgent's own enrollment.

This layer has no browser, network, storage or bearer-token discovery. A trusted
signer owns a new device key. Only the two checked protocol objects can be signed.
"""

from base64 import b64encode, urlsafe_b64decode, urlsafe_b64encode
from datetime import datetime
from hashlib import sha256
from hmac import compare_digest
import re
import time

from inbox import require
from remote_wire import encode, identifier

ALGORITHM = "ecdsa_p256_sha256"
DOMAIN = "codex-device-key-sign-payload/v1"
ENROLLMENT = "remote_control_client_enrollment"
CONNECTION = "remote_control_client_websocket"
SESSION_SCOPE = "remote_control_controller_websocket"


def digest(data):
    return urlsafe_b64encode(sha256(data).digest()).decode().rstrip("=")


def opaque(value):
    return (
        isinstance(value, str)
        and 0 < len(value) <= 16384
        and value.isascii()
        and value.isprintable()
        and " " not in value
    )


def valid_nonce(value):
    if not isinstance(value, str) or not re.fullmatch(r"[a-zA-Z0-9_-]{43,684}", value):
        return False
    if len(value) % 4 == 1:
        return False
    data = urlsafe_b64decode(value + "=" * (-len(value) % 4))
    return len(data) >= 32 and value == urlsafe_b64encode(data).decode().rstrip("=")


def expiry(value):
    try:
        date = datetime.fromisoformat(value.replace("Z", "+00:00"))
        if date.tzinfo is not None:
            return int(date.timestamp())
    except (ValueError, AttributeError, TypeError, OverflowError):
        pass
    raise ValueError("invalid_remote_expiration")


class Controller:
    """One account, service and device. Never sign arbitrary server-supplied bytes."""

    def __init__(self, origin, account, client, key):
        require(
            identifier(account, 256) and identifier(client), "invalid_remote_client"
        )
        self.origin, self.account, self.client, self.key = origin, account, client, key
        self.identity = dict(
            algorithm=ALGORITHM,
            keyId=key.identifier,
            protectionClass=key.protection,
            publicKeySpkiDerBase64=b64encode(key.public).decode(),
        )
        self.identity_hash = digest(encode(self.identity).encode())

    def _proof(self, payload):
        data = encode(dict(domain=DOMAIN, payload=payload)).encode()
        signature = self.key.sign(data)
        return b64encode(data).decode(), b64encode(signature).decode()

    def enrollment(self, start, path, *, step_up=None):
        """Fresh enrollment needs an interactive grant. Refresh pins the key hash."""
        c = start.get("device_key_challenge") if type(start) is dict else None
        require(
            isinstance(c, dict)
            and start.get("client_id") == self.client == c.get("client_id")
            and start.get("account_user_id") == self.account == c.get("account_user_id")
            and c.get("purpose") == c.get("audience") == ENROLLMENT
            and c.get("target_origin") == self.origin
            and c.get("target_path") == path
            and identifier(c.get("challenge_id"), 256)
            and type(c.get("challenge_expires_at")) is int
            and c["challenge_expires_at"] > time.time()
            and valid_nonce(c.get("nonce"))
            and opaque(c.get("challenge_token")),
            "invalid_remote_enrollment_challenge",
        )
        hash_value = c.get("device_identity_hash")
        require(
            (step_up is not None and hash_value is None)
            or hash_value == self.identity_hash,
            "remote_device_mismatch",
        )
        body = dict(client_id=self.client)
        if step_up is not None:
            grant = step_up()
            require(opaque(grant), "remote_authorization_required")
            require(c["challenge_expires_at"] > time.time(), "remote_challenge_expired")
            body.update(
                step_up_token=grant,
                device_identity=dict(
                    key_id=self.key.identifier,
                    public_key_spki_der_base64=self.identity["publicKeySpkiDerBase64"],
                    algorithm=ALGORITHM,
                    protection_class=self.key.protection,
                ),
            )
        payload, signature = self._proof(
            dict(
                accountUserId=self.account,
                audience=ENROLLMENT,
                challengeExpiresAt=c["challenge_expires_at"],
                challengeId=c["challenge_id"],
                clientId=self.client,
                deviceIdentitySha256Base64url=self.identity_hash,
                nonce=c["nonce"],
                targetOrigin=self.origin,
                targetPath=path,
                type="remoteControlClientEnrollment",
            )
        )
        body["device_key_proof"] = dict(
            algorithm=ALGORITHM,
            challenge_token=c["challenge_token"],
            key_id=self.key.identifier,
            signature_der_base64=signature,
            signed_payload_base64=payload,
        )
        return body

    def session(self, result):
        require(
            type(result) is dict
            and self.account == result.get("account_user_id")
            and self.client == result.get("client_id")
            and result.get("scopes") == [SESSION_SCOPE]
            and opaque(result.get("remote_control_token")),
            "invalid_remote_session",
        )
        expires = expiry(result.get("expires_at"))
        require(expires > time.time(), "remote_session_expired")
        return result["remote_control_token"], expires

    def connection(self, event, path, session):
        token, expires = self.session(session)
        require(
            type(event) is dict
            and event.get("type") == "device_key_challenge"
            and event.get("accountUserId") == self.account
            and event.get("clientId") == self.client
            and event.get("scopes") == [SESSION_SCOPE]
            and event.get("purpose") == event.get("audience") == CONNECTION
            and event.get("targetOrigin") == self.origin
            and event.get("targetPath") == path
            and type(event.get("tokenExpiresAt")) is int
            and event["tokenExpiresAt"] == expires
            and valid_nonce(event.get("nonce"))
            and identifier(event.get("sessionId"), 256)
            and opaque(event.get("tokenSha256Base64url"))
            and compare_digest(event["tokenSha256Base64url"], digest(token.encode())),
            "invalid_remote_connection_challenge",
        )
        payload, signature = self._proof(
            dict(
                accountUserId=self.account,
                audience=CONNECTION,
                clientId=self.client,
                nonce=event["nonce"],
                scopes=[SESSION_SCOPE],
                sessionId=event["sessionId"],
                targetOrigin=self.origin,
                targetPath=path,
                tokenExpiresAt=expires,
                tokenSha256Base64url=event["tokenSha256Base64url"],
                type="remoteControlClientConnection",
            )
        )
        return dict(
            type="device_key_proof",
            keyId=self.key.identifier,
            algorithm=ALGORITHM,
            signatureDerBase64=signature,
            signedPayloadBase64=payload,
        )
