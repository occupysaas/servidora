"""Compatibility checks using the unmodified PySNC (MIT) client."""

import os
import pytest
from pysnc import ServiceNowClient
from pysnc.exceptions import RoleException


def _client(email_env: str, token_env: str) -> ServiceNowClient:
    return ServiceNowClient(
        os.environ["SERVIDORA_URL"],
        (os.environ[email_env], os.environ[token_env]),
        auto_retry=False,
    )


def test_pysnc_crud_and_queries_on_custom_and_extended_tables():
    client = _client("ADMIN_EMAIL", "ADMIN_TOKEN")

    # 1. Create and retrieve a custom table record (x_device)
    dev = client.GlideRecord("x_device")
    dev.initialize()
    dev.tag = "PYSNC-DEV-01"
    dev.retired = False
    dev_id = dev.insert()
    assert dev_id

    fetched = client.GlideRecord("x_device")
    assert fetched.get(dev_id)
    assert fetched.get_value("tag") == "PYSNC-DEV-01"

    # 2. Update the record
    fetched.tag = "PYSNC-DEV-01-UPDATED"
    assert fetched.update()

    verify = client.GlideRecord("x_device")
    assert verify.get(dev_id)
    assert verify.get_value("tag") == "PYSNC-DEV-01-UPDATED"

    # 3. Create an extended table record (x_outage extends task) referencing x_device
    outage = client.GlideRecord("x_outage")
    outage.initialize()
    outage.short_description = "PySNC core router flap"
    outage.device = dev_id
    outage.severity = "high"
    outage_id = outage.insert()
    assert outage_id

    # 4. Query through reference dot-walking and encoded query
    q = client.GlideRecord("x_outage")
    q.add_encoded_query("device.tag=PYSNC-DEV-01-UPDATED^severity=high")
    q.order_by("number")
    q.limit = 10
    q.query()
    rows = list(q)
    assert len(rows) == 1
    assert rows[0].get_value("sys_id") == outage_id
    assert rows[0].get_value("number").startswith("OUT")
    assert rows[0].get_display_value("device") == "PYSNC-DEV-01-UPDATED"

    # 5. Verify inheritance: querying base task returns the x_outage record
    tasks = client.GlideRecord("task")
    tasks.add_query("sys_id", outage_id)
    tasks.query()
    assert tasks.next()
    assert tasks.get_value("sys_class_name") == "x_outage"

    # 6. Delete both records
    assert rows[0].delete()
    assert verify.delete()

    gone = client.GlideRecord("x_outage")
    assert not gone.get(outage_id)


def test_pysnc_enforces_access_rules_for_non_admin():
    admin = _client("ADMIN_EMAIL", "ADMIN_TOKEN")
    user = _client("USER_EMAIL", "USER_TOKEN")

    # Seed one active and one retired device as admin
    active = admin.GlideRecord("x_device")
    active.initialize()
    active.tag = "PYSNC-ACL-ACTIVE"
    active.retired = False
    active_id = active.insert()

    retired = admin.GlideRecord("x_device")
    retired.initialize()
    retired.tag = "PYSNC-ACL-RETIRED"
    retired.retired = True
    retired_id = retired.insert()

    try:
        # Non-admin read rule (retired=false) exposes active but hides retired
        visible = user.GlideRecord("x_device")
        visible.add_query("tag", "STARTSWITH", "PYSNC-ACL-")
        visible.query()
        tags = [r.get_value("tag") for r in visible]
        assert tags == ["PYSNC-ACL-ACTIVE"]

        # Non-admin cannot create x_device (no create rule granted)
        denied = user.GlideRecord("x_device")
        denied.initialize()
        denied.tag = "PYSNC-ACL-DENIED"
        with pytest.raises(RoleException):
            denied.insert()
    finally:
        for rid in (active_id, retired_id):
            rec = admin.GlideRecord("x_device")
            if rec.get(rid):
                rec.delete()


def test_pysnc_attachments_upload_list_read_and_delete():
    admin = _client("ADMIN_EMAIL", "ADMIN_TOKEN")
    user = _client("USER_EMAIL", "USER_TOKEN")

    active = admin.GlideRecord("x_device")
    active.initialize()
    active.tag = "PYSNC-ATT-ACTIVE"
    active.retired = False
    active_id = active.insert()

    retired = admin.GlideRecord("x_device")
    retired.initialize()
    retired.tag = "PYSNC-ATT-RETIRED"
    retired.retired = True
    retired_id = retired.insert()

    try:
        # Upload attachments via unmodified PySNC GlideRecord.add_attachment
        rec = admin.GlideRecord("x_device")
        assert rec.get(active_id)
        loc = rec.add_attachment("diag.txt", b"router ok\n", content_type="text/plain")
        assert "/api/now/attachment/" in loc

        hidden = admin.GlideRecord("x_device")
        assert hidden.get(retired_id)
        hidden.add_attachment("retired.txt", b"retired secret\n", content_type="text/plain")

        # List and read back via unmodified PySNC GlideRecord.get_attachments
        atts = rec.get_attachments()
        assert len(atts) == 1
        assert atts.next()
        assert atts.file_name == "diag.txt"
        assert atts.read() == b"router ok\n"

        # Non-admin sees attachment on active device, NEVER sees attachment on retired device
        user_att = user.Attachment("x_device")
        user_att.query()
        names = [a.file_name for a in user_att]
        assert "diag.txt" in names
        assert "retired.txt" not in names

        # Delete attachment via unmodified PySNC Attachment.delete
        atts.delete()
        after = rec.get_attachments()
        assert len(after) == 0
    finally:
        for rid in (active_id, retired_id):
            rec = admin.GlideRecord("x_device")
            if rec.get(rid):
                rec.delete()
