"""Request payloads for certificate-mode Alipay withdrawal integration."""
from decimal import Decimal

TRANSFER = "alipay.fund.trans.uni.transfer"
QUERY = "alipay.fund.trans.common.query"


def query_payload(merchant_order, *, product_code, biz_scene):
    if not merchant_order or not product_code or not biz_scene:
        raise ValueError("Missing merchant order or approved Alipay scene")
    return {
        "out_biz_no": merchant_order,
        "product_code": product_code,
        "biz_scene": biz_scene,
    }


def transfer_payload(payout, *, product_code, biz_scene, account, legal_name, scene_fields):
    if not account or not legal_name:
        raise ValueError("Verified recipient details are required")
    cents = payout["amount_cents"]
    if type(cents) is not int or cents <= 0:
        raise ValueError("Invalid withdrawal amount")
    payload = query_payload(
        payout["merchant_order"], product_code=product_code, biz_scene=biz_scene,
    )
    payload.update({
        "trans_amount": format(Decimal(cents) / 100, ".2f"),
        "order_title": "KOKO空空收益提现",
        "payee_info": {
            "identity": account,
            "identity_type": "ALIPAY_LOGON_ID",
            "name": legal_name,
        },
    })
    if payload.keys() & scene_fields.keys():
        raise ValueError("Scene fields cannot override withdrawal details")
    payload.update(scene_fields)
    return payload
