"""Persist the transfer identity before any request to a payout provider."""
import hashlib
import re
import time


def reserve_transfer(wallets, *, user_id, request_id, destination_id, operator,
                     provider_details=None):
    """Return the same merchant order on retry, with an immutable destination."""
    if not re.fullmatch(r"[a-f0-9]{32}", request_id):
        raise ValueError("Invalid withdrawal request ID")
    if not destination_id or not operator:
        raise ValueError("A verified destination and operator are required")

    field = f"withdrawals.{request_id}"
    wallet = wallets.find_one({"_id": user_id}) or {}
    order = wallet.get("withdrawals", {}).get(request_id)
    if not order or order["status"] != "approved":
        raise ValueError("Withdrawal must be approved")
    existing = order.get("payout")
    if existing:
        return (existing, False) if provider_details else existing

    identity = hashlib.sha256(f"{user_id}:{request_id}".encode()).hexdigest()
    payout = {
        "merchant_order": f"koko{identity[:28]}",
        "destination_id": destination_id,
        "amount_cents": order["amount_cents"],
        "operator": operator,
        "created_at": int(time.time()),
        **(provider_details or {}),
    }
    result = wallets.update_one(
        {
            "_id": user_id,
            "withdrawal_pending": request_id,
            f"{field}.status": "approved",
            f"{field}.payout": {"$exists": False},
            "frozen": {"$gte": order["amount_cents"]},
            "$or": [{"apple_refund_debt": 0}, {"apple_refund_debt": {"$exists": False}}],
        },
        {"$set": {f"{field}.payout": payout}},
    )
    if result.modified_count:
        return (payout, True) if provider_details else payout

    latest = wallets.find_one({"_id": user_id}) or {}
    latest_order = latest.get("withdrawals", {}).get(request_id, {})
    if latest_order.get("status") == "approved" and latest_order.get("payout"):
        payout = latest_order["payout"]
        return (payout, False) if provider_details else payout
    raise ValueError("Withdrawal state has changed")


def confirmed_result(payout, result):
    """Map a verified provider result to a ledger action, or leave funds frozen."""
    if result.get("out_biz_no") != payout["merchant_order"]:
        return None
    status = result.get("status")
    if status == "SUCCESS":
        return "paid"
    if status == "FAIL":
        return "failed"
    return None


def reconcile_transfer(payout, query, settle):
    """Query with the persisted identity and settle only a terminal result."""
    result = query(payout["merchant_order"])
    action = confirmed_result(payout, result)
    if action is None:
        return None
    return settle(action, payout["merchant_order"])
