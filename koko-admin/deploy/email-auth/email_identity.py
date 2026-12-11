"""Verify passwords for existing email identities."""
import hashlib
import hmac
import re


def normalize_email(value):
    email = value.strip().lower()
    if (len(email) > 254 or not email.isascii()
            or not re.fullmatch(r"[^\s@]+@[^\s@]+\.[^\s@]+", email)
            or email.endswith("@phone.koko")):
        raise ValueError("邮箱格式不正确")
    return email


def _password_hash(password, salt):
    return hashlib.pbkdf2_hmac(
        "sha256", password.encode("utf-8"), salt, 600_000,
    ).hex()


def verify_email_password(collection, *, email, password):
    """Return the existing user ID only after password verification."""
    try:
        email = normalize_email(email)
    except ValueError:
        return None
    if len(password) > 128:
        return None
    record = collection.find_one({"_id": email})
    salt = bytes.fromhex(record["salt"]) if record else bytes(16)
    actual = _password_hash(password, salt)
    expected = record["password_hash"] if record else "0" * len(actual)
    if hmac.compare_digest(actual, expected) and record:
        return record["user_id"]
    return None
