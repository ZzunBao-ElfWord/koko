"""Certificate-mode gateway for wallet payouts."""
import base64
import binascii
import json
from datetime import datetime
from pathlib import Path
from zoneinfo import ZoneInfo

import httpx
from cryptography import x509
from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import padding, rsa

from alipay_transfer import QUERY, TRANSFER

GATEWAY = "https://openapi.alipay.com/gateway.do"


class UnconfirmedPayout(Exception):
    """The provider response cannot be used for a ledger update."""


class AlipayGateway:
    def __init__(self, *, app_id, private_key_path, app_cert_path,
                 alipay_cert_path, app_cert_sn, root_cert_sn):
        if not all((app_id, app_cert_sn, root_cert_sn)):
            raise ValueError("Missing Alipay certificate configuration")
        key_bytes = Path(private_key_path).read_bytes().strip()
        if not key_bytes.startswith(b"-----BEGIN"):
            key_bytes = (b"-----BEGIN PRIVATE KEY-----\n" + key_bytes
                         + b"\n-----END PRIVATE KEY-----\n")
        self.private_key = serialization.load_pem_private_key(key_bytes, password=None)
        app_cert = x509.load_pem_x509_certificate(Path(app_cert_path).read_bytes())
        if (not isinstance(self.private_key, rsa.RSAPrivateKey)
                or self.private_key.public_key() != app_cert.public_key()):
            raise ValueError("Private key does not match the app certificate")
        alipay_cert = x509.load_pem_x509_certificate(Path(alipay_cert_path).read_bytes())
        self.alipay_key = alipay_cert.public_key()
        if not isinstance(self.alipay_key, rsa.RSAPublicKey):
            raise ValueError("Invalid Alipay RSA certificate")
        self.app_id = app_id
        self.app_cert_sn = app_cert_sn
        self.root_cert_sn = root_cert_sn

    def call(self, method, payload):
        if method not in (TRANSFER, QUERY):
            raise ValueError("Unsupported payout method")
        params = {
            "app_id": self.app_id, "method": method, "format": "JSON",
            "charset": "utf-8", "sign_type": "RSA2", "version": "1.0",
            "timestamp": datetime.now(ZoneInfo("Asia/Shanghai")).strftime("%Y-%m-%d %H:%M:%S"),
            "app_cert_sn": self.app_cert_sn, "alipay_root_cert_sn": self.root_cert_sn,
            "biz_content": json.dumps(payload, ensure_ascii=False, separators=(",", ":")),
        }
        content = "&".join(f"{key}={params[key]}" for key in sorted(params))
        signature = self.private_key.sign(content.encode(), padding.PKCS1v15(), hashes.SHA256())
        params["sign"] = base64.b64encode(signature).decode("ascii")
        try:
            response = httpx.post(GATEWAY, data=params, timeout=10)
            response.raise_for_status()
            return self.verify_response(method, response.text)
        except httpx.HTTPError:
            raise UnconfirmedPayout("Alipay gateway response unavailable") from None

    def verify_response(self, method, raw):
        # The signature covers the original response object's bytes.
        decoder = json.JSONDecoder()
        try:
            envelope = json.loads(raw, object_pairs_hook=_unique_fields)
            expected = method.replace(".", "_") + "_response"
            index = raw.index("{") + 1
            for name in envelope:
                index += len(raw[index:]) - len(raw[index:].lstrip())
                _, index = decoder.raw_decode(raw, index)
                index = raw.index(":", index) + 1
                index += len(raw[index:]) - len(raw[index:].lstrip())
                value, end = decoder.raw_decode(raw, index)
                if name == expected:
                    self.alipay_key.verify(
                        base64.b64decode(envelope["sign"], validate=True),
                        raw[index:end].encode(), padding.PKCS1v15(), hashes.SHA256(),
                    )
                    if isinstance(value, dict) and value.get("code") == "10000":
                        return value
                    break
                index = end + len(raw[end:]) - len(raw[end:].lstrip()) + 1
        except (ValueError, TypeError, KeyError, binascii.Error, InvalidSignature):
            pass
        raise UnconfirmedPayout("Unverified or unsuccessful Alipay response")


def _unique_fields(pairs):
    fields = dict(pairs)
    if len(fields) != len(pairs):
        raise ValueError("Duplicate JSON field")
    return fields
