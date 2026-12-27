"""Loopback-only controller fixture. Ephemeral test PKI, no real profiles."""

from datetime import datetime, timedelta, timezone
import ipaddress
import ssl

from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec

from inbox import atomic, put, get, require
from remote_access import RelayAccess, origin_url, private_file


def tls_fixture(root, directory):
    directory.mkdir(mode=0o700)
    pem = serialization.Encoding.PEM
    now = datetime.now(timezone.utc)

    def issue(name, issuer=None, ip=False):
        key = ec.generate_private_key(ec.SECP256R1())
        subject = x509.Name([x509.NameAttribute(x509.NameOID.COMMON_NAME, name)])
        spec = (
            x509.CertificateBuilder()
            .subject_name(subject)
            .issuer_name(issuer[0].subject if issuer else subject)
            .serial_number(x509.random_serial_number())
            .not_valid_before(now - timedelta(minutes=1))
            .not_valid_after(now + timedelta(hours=1))
            .public_key(key.public_key())
            .add_extension(
                x509.BasicConstraints(ca=not issuer, path_length=None), critical=True
            )
        )
        if ip:
            spec = spec.add_extension(
                x509.SubjectAlternativeName(
                    [x509.IPAddress(ipaddress.ip_address("127.0.0.1"))]
                ),
                critical=False,
            )
        return spec.sign(issuer[1] if issuer else key, hashes.SHA256()), key

    def identity(folder, name, pair):
        cert, key = pair
        atomic(folder / (name + ".pem"), cert.public_bytes(pem))
        atomic(
            folder / (name + "-key.pem"),
            key.private_bytes(
                pem, serialization.PrivateFormat.PKCS8, serialization.NoEncryption()
            ),
        )

    ca = issue("F9 test CA")
    atomic(directory / "relay-ca.pem", ca[0].public_bytes(pem))
    identity(directory, "client", issue("Synthetic F9", ca))
    identity(root, "host", issue("Synthetic host", ca, ip=True))
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    tls.load_cert_chain(root / "host.pem", root / "host-key.pem")
    tls.load_verify_locations(directory / "relay-ca.pem")
    tls.verify_mode = ssl.CERT_REQUIRED
    return tls


def profile(directory, port):
    put(
        directory / "profile.json",
        dict(
            version=1,
            clientId="f9-test",
            origin=f"https://127.0.0.1:{port}",
            control="/mock",
            pair="/pair",
        ),
    )


def test_context(directory):
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    tls.load_verify_locations(cafile=str(private_file(directory, "relay-ca.pem")))
    tls.load_cert_chain(
        private_file(directory, "client.pem"),
        private_file(directory, "client-key.pem"),
        password=lambda: b"",
    )
    return tls


class LoopbackAccess(RelayAccess):
    """Small fixture for CLI lifecycle tests, unavailable in the real receiver."""

    def __init__(self, root):
        directory = root / "remote-controller"
        private_file(directory, "")
        self.profile = get(private_file(directory, "profile.json"))
        self.origin = origin_url(self.profile["origin"])
        require(
            self.origin.hostname == "127.0.0.1"
            and self.origin.port
            and self.profile.get("version") == 1,
            "invalid_test_service",
        )
        self.tls = test_context(directory)
        self.authorization = {}
        self.client = self.profile["clientId"]

    def record_listing(self, count):
        pass

    def connect(self):
        return self._socket("/stream", {})


if __name__ == "__main__":
    # Start the same public CLI and worker in the separate synthetic home.
    # Keep all test credentials, alternate trust roots and dispatch here.
    import json
    import os
    import sys
    import direct
    import receiver
    import remote_client

    os.umask(0o077)
    remote_client.RelayAccess = LoopbackAccess
    try:
        if sys.argv[1] == "receiver":
            del sys.argv[1]
            direct.__file__ = __file__
            print(json.dumps(receiver.main()))
        else:
            direct.serve(*sys.argv[1:])
    except Exception as exc:
        if not sys.stdout.closed:
            print(json.dumps(dict(error=receiver.error_code(exc))))
        sys.exit(1)
