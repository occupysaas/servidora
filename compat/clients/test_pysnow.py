"""Compatibility checks using the unmodified pysnow (MIT) client."""

import os
import pytest
import pysnow
from pysnow.exceptions import ResponseError
from requests.exceptions import HTTPError


def _client(email_env: str, token_env: str) -> pysnow.Client:
    return pysnow.Client(
        host=os.environ["SERVIDORA_HOST"],
        user=os.environ[email_env],
        password=os.environ[token_env],
        use_ssl=True,
    )


def test_pysnow_crud_query_builder_and_display_values():
    client = _client("ADMIN_EMAIL", "ADMIN_TOKEN")
    devices = client.resource(api_path="/table/x_device")
    outages = client.resource(api_path="/table/x_outage")

    # 1. Create device
    created_dev = devices.create(payload={"tag": "PYSNOW-DEV-01", "retired": False})
    dev_id = created_dev["sys_id"]
    assert dev_id

    # 2. Update device
    updated = devices.update(query={"sys_id": dev_id}, payload={"tag": "PYSNOW-DEV-01-V2"})
    assert updated["tag"] == "PYSNOW-DEV-01-V2"

    # 3. Create outage referencing device
    created_outage = outages.create(
        payload={
            "short_description": "pysnow DNS timeout",
            "device": dev_id,
            "severity": "medium",
        }
    )
    outage_id = created_outage["sys_id"]
    assert created_outage["number"].startswith("OUT")

    # 4. Query using pysnow QueryBuilder + field projection + display values
    qb = pysnow.QueryBuilder().field("severity").equals("medium").AND().field("device.tag").equals("PYSNOW-DEV-01-V2")
    outages.parameters.display_value = True
    outages.parameters.exclude_reference_link = True
    outages.parameters.fields = ["sys_id", "number", "short_description", "device"]
    outages.parameters.limit = 5

    rows = outages.get(query=qb).all()
    assert len(rows) == 1
    assert rows[0]["sys_id"] == outage_id
    assert rows[0]["device"] == "PYSNOW-DEV-01-V2"

    # 5. Cleanup
    outages.delete(query={"sys_id": outage_id})
    devices.delete(query={"sys_id": dev_id})


def test_pysnow_enforces_access_rules_for_non_admin():
    admin = _client("ADMIN_EMAIL", "ADMIN_TOKEN")
    user = _client("USER_EMAIL", "USER_TOKEN")

    admin_devs = admin.resource(api_path="/table/x_device")
    user_devs = user.resource(api_path="/table/x_device")

    active_id = admin_devs.create(payload={"tag": "PYSNOW-ACL-ACTIVE", "retired": False})["sys_id"]
    retired_id = admin_devs.create(payload={"tag": "PYSNOW-ACL-RETIRED", "retired": True})["sys_id"]

    try:
        qb = pysnow.QueryBuilder().field("tag").starts_with("PYSNOW-ACL-")
        rows = user_devs.get(query=qb).all()
        assert [r["tag"] for r in rows] == ["PYSNOW-ACL-ACTIVE"]

        # Non-admin write to x_device must be refused (HTTP 403)
        with pytest.raises((ResponseError, HTTPError)) as exc_info:
            user_devs.create(payload={"tag": "PYSNOW-ACL-DENIED", "retired": False}).one()
        if isinstance(exc_info.value, HTTPError):
            assert exc_info.value.response.status_code == 403
    finally:
        admin_devs.delete(query={"sys_id": active_id})
        admin_devs.delete(query={"sys_id": retired_id})
