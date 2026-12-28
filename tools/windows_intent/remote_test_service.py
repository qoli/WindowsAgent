"""Isolated grant/relay double. No network destination except this loopback site.

Only the browser, hardware key and Keychain are replaced. Validate messages
from the client independently with the public key received at enrollment.
"""

import base64
from contextlib import ExitStack, contextmanager
from datetime import datetime, timezone
import hashlib
import http.client
import json
import secrets
import threading
import time
from urllib.parse import parse_qs, urlencode, urlsplit
from unittest.mock import patch

from aiohttp import web
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec

import inbox
from remote_test_fixture import test_context


def encoded(data):
    return json.dumps(data, separators=(",", ":"), ensure_ascii=False).encode()


def hashurl(data):
    return base64.urlsafe_b64encode(hashlib.sha256(data).digest()).decode().rstrip("=")


def unique():
    return secrets.token_urlsafe(32)


class Ephemeral:
    protection = "ephemeral_fixture"

    def __init__(self, reference, private):
        self.reference = reference
        self.identifier = reference["id"]
        self.private = private
        self.public = self.private.public_key().public_bytes(
            serialization.Encoding.DER, serialization.PublicFormat.SubjectPublicKeyInfo
        )
        self.signed = []

    def sign(self, data):
        self.signed.append(json.loads(data)["payload"]["type"])
        return self.private.sign(data, ec.ECDSA(hashes.SHA256()))


class ProofService:
    def __init__(self):
        self.steps = []
        self.issued = {}
        self.changed = {}
        self.browser_threads = []
        self.saved = None
        self.pending_saved = None
        self.access = None
        self.public = None
        self.key = None
        self.expire = None
        self.errors = []
        self.authority = None

    def mount(self, app):
        app.router.add_post("/test/token", self.exchange)
        for step in ("enroll", "refresh"):
            for stage in ("start", "finish"):
                app.router.add_post(f"/control/client/{step}/{stage}", self.challenge)

    def configure(self, directory, port):
        self.directory = directory
        self.authority = f"https://127.0.0.1:{port}"
        self.config = dict(
            version=3,
            origin=self.authority,
            issuer=self.authority,
            control="/control",
            authorize="/test/authorize",
            token="/test/token",
            redirectPort=0,
            pair="/pair",
            accountUserId="subject",
            workspaceId="test",
            appId="f9-loopback",
            scope="offline_access f9.fixture",
        )
        inbox.put(directory / "profile.json", self.config)

    def visit(self, url, new):
        assert new == 2 and url.startswith(self.authority + "/test/authorize?")
        params = parse_qs(urlsplit(url).query, keep_blank_values=True)
        assert params["originator"] == ["WindowsAgent"]
        assert params["client_id"] == ["f9-loopback"]
        args = {k: v[0] for k, v in params.items()}
        assert args["code_challenge_method"] == "S256"
        step = "reauth" in args
        if step:
            assert (
                args["scope"] == "codex.remote_control.enroll"
                and args["reauth"] == "remote_control"
            )
            assert args["max_age"] == "0"
        else:
            assert args["scope"] == self.config["scope"]
        target = urlsplit(args["redirect_uri"])
        assert target.hostname == "127.0.0.1" and target.path == "/auth/callback"
        code = unique()
        self.issued[code] = args
        self.steps.append("step-up" if step else "login")

        def callback():
            try:
                conn = http.client.HTTPConnection(
                    target.hostname, target.port, timeout=4
                )
                conn.request(
                    "GET",
                    "/auth/callback?"
                    + urlencode(
                        dict(code=code, state=args["state"], iss=self.authority)
                    ),
                )
                reply = conn.getresponse()
                assert reply.status == 200
                reply.read()
                conn.close()
            except Exception as e:
                self.errors.append(type(e).__name__)

        t = threading.Thread(target=callback, daemon=True)
        self.browser_threads.append(t)
        t.start()
        return True

    @contextmanager
    def patched(self):
        # The process-local doubles never accept a real device or profile.
        service = self

        class Keys:
            @staticmethod
            def check():
                pass

            @staticmethod
            def create():
                service.key = Ephemeral(
                    {"id": "test-key"}, ec.generate_private_key(ec.SECP256R1())
                )
                return service.key

            def __new__(cls, ref):
                assert ref == {"id": "test-key"} and service.key is not None
                return service.key

        class Vault:
            @staticmethod
            def backend():
                pass

            @staticmethod
            def check():
                pass

            def __init__(self, binding, key):
                assert key in ("test-key", "pending-account-refresh")
                self.key_id = key

            def save(self, value):
                if self.key_id == "pending-account-refresh":
                    service.pending_saved = value
                else:
                    service.saved = value

            def read(self):
                value = (
                    service.pending_saved
                    if self.key_id == "pending-account-refresh"
                    else service.saved
                )
                if not value:
                    raise ValueError("remote_authorization_required")
                return value

            def clear(self):
                if self.key_id == "pending-account-refresh":
                    service.pending_saved = None
                else:
                    service.saved = None

        tls = test_context(self.directory)

        def local():
            return tls

        with ExitStack() as stack:
            for attr, value in (
                ("remote_grant.webbrowser.open", self.visit),
                ("remote_access.MacKey", Keys),
                ("remote_access.Credentials", Vault),
                ("remote_access.tls_context", local),
                ("remote_grant.sys.stdin.isatty", lambda: True),
                ("remote_grant.sys.stderr.isatty", lambda: True),
            ):
                stack.enter_context(patch(attr, value))
            try:
                yield self
            finally:
                for t in self.browser_threads:
                    t.join(5)
                assert not self.errors, self.errors

    @staticmethod
    def check_identity(req):
        assert req.headers.getall("User-Agent", []) == ["WindowsAgent"]
        assert req.headers.getall("originator", []) == ["WindowsAgent"]

    async def exchange(self, req):
        self.check_identity(req)
        assert not req.headers.get("Authorization")
        form = await req.post()
        assert form["client_id"] == "f9-loopback"
        if form["grant_type"] == "authorization_code":
            reqargs = self.issued.pop(form["code"])
            assert reqargs["redirect_uri"] == form["redirect_uri"]
            assert reqargs["code_challenge"] == hashurl(form["code_verifier"].encode())
            scope = reqargs["scope"]
        else:
            assert (
                form["grant_type"] == "refresh_token"
                and form["refresh_token"] == self.refresh
            )
            scope = self.config["scope"]
            self.steps.append("renew")
        claims = {
            "exp": int(time.time()) + 300,
            "scope": scope,
            "https://api.openai.com/auth": {
                "chatgpt_account_user_id": "subject",
                "chatgpt_account_id": "test",
            },
        }
        token = (
            base64.urlsafe_b64encode(b'{"alg":"none"}').decode().rstrip("=")
            + "."
            + base64.urlsafe_b64encode(encoded(claims)).decode().rstrip("=")
            + "."
            + unique()
        )
        grant = dict(
            scope=scope, expires_in=300, token_type="Bearer", access_token=token
        )
        if "offline_access" in scope:
            self.refresh = grant["refresh_token"] = unique()
            self.access = grant["access_token"]
        else:
            self.stepup = grant["access_token"]
        return web.json_response(grant)

    def auth(self, req):
        self.check_identity(req)
        assert self.access and req.headers["Authorization"] == "Bearer " + self.access
        assert req.headers["ChatGPT-Account-Id"] == "test"

    def verify(self, payload, signature, expected):
        data = base64.b64decode(payload, validate=True)
        self.public.verify(
            base64.b64decode(signature, validate=True), data, ec.ECDSA(hashes.SHA256())
        )
        expected = encoded(
            dict(domain="codex-device-key-sign-payload/v1", payload=expected)
        )
        assert data == expected

    async def challenge(self, req):
        self.auth(req)
        body = await req.json()
        step, stage = req.path.rsplit("/", 2)[-2:]
        self.steps.append(step + "-" + stage)
        fresh = step == "enroll"
        if stage == "start":
            assert body == ({} if fresh else {"client_id": "f9-test"})
            c = dict(
                account_user_id="subject",
                client_id="f9-test",
                purpose="remote_control_client_enrollment",
                audience="remote_control_client_enrollment",
                target_origin=self.authority,
                target_path=f"/control/client/{step}/finish",
                challenge_id=unique(),
                challenge_token=unique(),
                nonce=unique(),
                challenge_expires_at=int(time.time()) + 60,
            )
            if not fresh:
                c["device_identity_hash"] = self.identity
            self.c = c
            return web.json_response(
                dict(
                    account_user_id="subject",
                    client_id="f9-test",
                    device_key_challenge={**c, **self.changed.get(step, {})},
                )
            )
        assert body["client_id"] == "f9-test"
        if fresh:
            assert body["step_up_token"] == self.stepup
            ident = body["device_identity"]
            assert ident["algorithm"] == "ecdsa_p256_sha256"
            assert ident["protection_class"] == "ephemeral_fixture"
            self.identity = hashurl(
                encoded(
                    dict(
                        algorithm=ident["algorithm"],
                        keyId=ident["key_id"],
                        protectionClass=ident["protection_class"],
                        publicKeySpkiDerBase64=ident["public_key_spki_der_base64"],
                    )
                )
            )
            self.public = serialization.load_der_public_key(
                base64.b64decode(ident["public_key_spki_der_base64"])
            )
        else:
            assert set(body) == {"client_id", "device_key_proof"}
        c = self.c
        proof = body["device_key_proof"]
        assert proof["challenge_token"] == c["challenge_token"]
        assert (
            proof["key_id"] == "test-key" and proof["algorithm"] == "ecdsa_p256_sha256"
        )
        self.verify(
            proof["signed_payload_base64"],
            proof["signature_der_base64"],
            dict(
                accountUserId="subject",
                audience=c["audience"],
                challengeExpiresAt=c["challenge_expires_at"],
                challengeId=c["challenge_id"],
                clientId="f9-test",
                deviceIdentitySha256Base64url=self.identity,
                nonce=c["nonce"],
                targetOrigin=self.authority,
                targetPath=req.path,
                type="remoteControlClientEnrollment",
            ),
        )
        self.session = unique()
        self.expire = int(time.time()) + 600
        result = dict(
            client_id="f9-test",
            account_user_id="subject",
            remote_control_token=self.session,
            scopes=["remote_control_controller_websocket"],
            expires_at=datetime.fromtimestamp(self.expire, timezone.utc).isoformat(),
        )
        result.update(self.changed.get("session", {}))
        return web.json_response(result)

    async def handshake(self, request, ws):
        self.auth(request)
        assert request.headers["x-codex-client-id"] == "f9-test"
        assert request.headers["x-codex-protocol-version"] == "3"
        assert request.headers["x-codex-client-session-token"] == self.session
        expected = dict(
            accountUserId="subject",
            audience="remote_control_client_websocket",
            clientId="f9-test",
            nonce=unique(),
            scopes=["remote_control_controller_websocket"],
            sessionId=unique(),
            targetOrigin=self.authority,
            targetPath="/control/client",
            tokenExpiresAt=self.expire,
            tokenSha256Base64url=hashurl(self.session.encode()),
            type="remoteControlClientConnection",
        )
        event = dict(
            expected, type="device_key_challenge", purpose=expected["audience"]
        )
        self.steps.append("challenge")
        await ws.send_json({**event, **self.changed.get("connection", {})})
        response = await ws.receive(timeout=5)
        if response.type != web.WSMsgType.TEXT:
            return False
        proof = response.json()
        assert proof["type"] == "device_key_proof" and proof["keyId"] == "test-key"
        assert proof["algorithm"] == "ecdsa_p256_sha256"
        self.verify(proof["signedPayloadBase64"], proof["signatureDerBase64"], expected)
        self.steps.append("verified")
        return True
