#!/usr/bin/env python3
"""End-to-end MCP stdio suite against the deterministic JMAP fixture.

Covers all thirteen MCP tools with JMAP id-based refs, the full two-phase
write flow, and the guardrails. No Docker or network access is needed.
"""

from __future__ import annotations

import base64
import os
import sys

from jmap_fixture import JMAPFixture, PASSWORD, USERNAME
from mcp_smoke import EXPECTED_TOOLS, MCPClient, exact_subject
from mcp_write import expect_error, raw_call

SEND_SUBJECT = "Integration JMAP send"
SEND_TEXT = "jmap send text marker"
SEND_HTML = "<p>jmap send html marker</p>"
SEND_ATTACHMENT_NAME = "jmap-note.txt"
SEND_ATTACHMENT_BYTES = b"jmap attachment marker\n"
DRAFT_SUBJECT = "Integration JMAP draft"
DRAFT_TEXT = "jmap draft body marker"
DRAFT_ATTACHMENT_NAME = "jmap-draft.txt"
DRAFT_ATTACHMENT_BYTES = b"jmap draft attachment marker\n"


def search(client: MCPClient, folder: str, subject: str) -> list[dict]:
    return client.call_tool(
        "mail_search", {"folder": folder, "subject": subject, "limit": 10}
    )["messages"]


def configure_env(url: str) -> None:
    # Drop ambient secret sources so direct values win without ambiguity.
    for key in (
        "WORKMAIL_JMAP_PASSWORD_FILE",
        "WORKMAIL_IMAP_PASSWORD",
        "WORKMAIL_IMAP_PASSWORD_FILE",
        "WORKMAIL_SMTP_PASSWORD",
        "WORKMAIL_SMTP_PASSWORD_FILE",
    ):
        os.environ.pop(key, None)

    os.environ.update(
        {
            "WORKMAIL_BACKEND": "jmap",
            "WORKMAIL_JMAP_URL": url,
            "WORKMAIL_JMAP_USERNAME": USERNAME,
            "WORKMAIL_JMAP_PASSWORD": PASSWORD,
            "WORKMAIL_DEFAULT_FOLDER": "INBOX",
            "WORKMAIL_OPERATION_TIMEOUT": "10s",
        }
    )


def check_reads(client: MCPClient) -> None:
    folders = client.call_tool("mail_list_folders", {})["folders"]
    assert {folder.get("name") for folder in folders} >= {"INBOX", "Archive"}, folders

    stats = client.call_tool("mail_stats", {"folder": "INBOX"})["stats"]
    assert stats.get("folder") == "INBOX" and int(stats.get("total", 0)) >= 5, stats

    recent = client.call_tool("mail_recent", {"folder": "INBOX", "days": 1, "limit": 10})[
        "messages"
    ]
    assert "Integration plain message" in {item.get("subject") for item in recent}, recent

    attachment_summary = exact_subject(
        search(client, "INBOX", "Integration attachment"), "Integration attachment"
    )
    attachment_id = attachment_summary["id"]
    assert attachment_id, attachment_summary

    fetched = client.call_tool("mail_get", {"folder": "INBOX", "id": attachment_id})[
        "message"
    ]
    assert fetched["subject"] == "Integration attachment", fetched
    assert "attachment fixture body marker" in fetched.get("body_text", ""), fetched
    assert [a.get("filename") for a in fetched.get("attachments") or []] == ["hello.txt"], fetched

    attachment = client.call_tool(
        "mail_get_attachment",
        {"folder": "INBOX", "id": attachment_id, "attachment_index": 0},
    )["attachment"]
    assert base64.b64decode(attachment["data_base64"]) == b"hello from jmap fixture\n", attachment

    root = exact_subject(search(client, "INBOX", "Integration thread"), "Integration thread")
    thread = client.call_tool(
        "mail_get_thread", {"folder": "INBOX", "id": root["id"], "limit": 10}
    )["messages"]
    assert {"Integration thread", "Re: Integration thread"}.issubset(
        {item.get("subject") for item in thread}
    ), thread


def check_guardrails(client: MCPClient) -> None:
    expect_error(
        raw_call(
            client,
            "mail_get",
            {"folder": "INBOX", "uid": 1},
        ),
        "uid ref on jmap backend",
    )
    expect_error(
        raw_call(
            client,
            "mail_set_flags_request",
            {"folder": "INBOX", "id": "e1", "add": ["\\Deleted"]},
        ),
        "flag \\Deleted",
    )
    expect_error(
        raw_call(client, "mail_send_request", {"subject": "no recipients", "body_text": "x"}),
        "send without recipients",
    )
    expect_error(
        raw_call(
            client,
            "mail_send_request",
            {
                "to": [USERNAME],
                "subject": "bad attachment",
                "body_text": "x",
                "attachments": [{"filename": "bad.txt", "data_base64": "not base64!"}],
            },
        ),
        "send with bad attachment base64",
    )
    expect_error(
        raw_call(client, "mail_save_draft_request", {}),
        "draft without subject or body",
    )
    expect_error(
        raw_call(client, "mail_confirm", {"pending_id": "does-not-exist"}),
        "confirm unknown id",
    )


def check_writes(client: MCPClient) -> None:
    plain = exact_subject(
        search(client, "INBOX", "Integration plain message"), "Integration plain message"
    )
    pending = client.call_tool(
        "mail_set_flags_request", {"folder": "INBOX", "id": plain["id"], "add": ["Seen"]}
    )
    assert pending["kind"] == "set_flags", pending
    confirmed = client.call_tool("mail_confirm", {"pending_id": pending["pending_id"]})
    assert "\\Seen" in (confirmed.get("flags") or {}).get("added", []), confirmed
    expect_error(
        raw_call(client, "mail_confirm", {"pending_id": pending["pending_id"]}),
        "reused flags confirmation",
    )

    reply = exact_subject(search(client, "INBOX", "Re: Integration thread"), "Re: Integration thread")
    pending = client.call_tool(
        "mail_move_request", {"folder": "INBOX", "id": reply["id"], "dest": "Archive"}
    )
    assert pending["kind"] == "move", pending
    confirmed = client.call_tool("mail_confirm", {"pending_id": pending["pending_id"]})
    assert (confirmed.get("move") or {}).get("moved") is True, confirmed
    assert search(client, "INBOX", "Re: Integration thread") == [], "reply must leave INBOX"
    assert any(
        item.get("subject") == "Re: Integration thread"
        for item in search(client, "Archive", "Integration thread")
    ), "reply must arrive in Archive"

    disposable = exact_subject(
        search(client, "INBOX", "Integration disposable"), "Integration disposable"
    )
    pending = client.call_tool(
        "mail_delete_request", {"folder": "INBOX", "id": disposable["id"]}
    )
    assert pending["kind"] == "delete", pending
    confirmed = client.call_tool("mail_confirm", {"pending_id": pending["pending_id"]})
    assert (confirmed.get("delete") or {}).get("deleted") is True, confirmed
    assert search(client, "INBOX", "Integration disposable") == [], "disposable must be gone"
    expect_error(
        raw_call(client, "mail_get", {"folder": "INBOX", "id": disposable["id"]}),
        "get of deleted message",
    )

    pending = client.call_tool(
        "mail_send_request",
        {
            "to": [USERNAME],
            "subject": SEND_SUBJECT,
            "body_text": SEND_TEXT,
            "body_html": SEND_HTML,
            "attachments": [
                {
                    "filename": SEND_ATTACHMENT_NAME,
                    "content_type": "text/plain",
                    "data_base64": base64.b64encode(SEND_ATTACHMENT_BYTES).decode(),
                }
            ],
        },
    )
    assert pending["kind"] == "send", pending
    assert SEND_TEXT not in str(pending), pending
    assert SEND_ATTACHMENT_NAME not in str(pending), pending
    confirmed = client.call_tool("mail_confirm", {"pending_id": pending["pending_id"]})
    sent = confirmed.get("send") or {}
    assert sent.get("to_count") == 1 and sent.get("message_id"), confirmed
    assert sent.get("attachments") == 1, confirmed
    expect_error(
        raw_call(client, "mail_confirm", {"pending_id": pending["pending_id"]}),
        "reused send confirmation",
    )

    delivered = exact_subject(search(client, "INBOX", SEND_SUBJECT), SEND_SUBJECT)
    message = client.call_tool("mail_get", {"folder": "INBOX", "id": delivered["id"]})[
        "message"
    ]
    assert SEND_TEXT in message.get("body_text", ""), message
    assert SEND_HTML in message.get("body_html", ""), message
    assert [a.get("filename") for a in message.get("attachments") or []] == [SEND_ATTACHMENT_NAME], message
    attachment = client.call_tool(
        "mail_get_attachment",
        {"folder": "INBOX", "id": delivered["id"], "attachment_index": 0},
    )["attachment"]
    assert base64.b64decode(attachment["data_base64"]) == SEND_ATTACHMENT_BYTES, attachment

    pending = client.call_tool(
        "mail_save_draft_request",
        {
            "to": [USERNAME],
            "subject": DRAFT_SUBJECT,
            "body_text": DRAFT_TEXT,
            "attachments": [
                {
                    "filename": DRAFT_ATTACHMENT_NAME,
                    "content_type": "text/plain",
                    "data_base64": base64.b64encode(DRAFT_ATTACHMENT_BYTES).decode(),
                }
            ],
        },
    )
    assert pending["kind"] == "save_draft", pending
    assert DRAFT_TEXT not in str(pending), pending
    assert DRAFT_ATTACHMENT_NAME not in str(pending), pending
    confirmed = client.call_tool("mail_confirm", {"pending_id": pending["pending_id"]})
    draft = confirmed.get("draft") or {}
    assert draft.get("folder") == "Drafts" and draft.get("id"), confirmed
    assert draft.get("attachments") == 1, confirmed
    expect_error(
        raw_call(client, "mail_confirm", {"pending_id": pending["pending_id"]}),
        "reused draft confirmation",
    )

    stored = exact_subject(search(client, "Drafts", DRAFT_SUBJECT), DRAFT_SUBJECT)
    assert "\\Draft" in (stored.get("flags") or []), stored
    fetched_draft = client.call_tool("mail_get", {"folder": "Drafts", "id": stored["id"]})[
        "message"
    ]
    assert DRAFT_TEXT in fetched_draft.get("body_text", ""), fetched_draft
    assert [a.get("filename") for a in fetched_draft.get("attachments") or []] == [DRAFT_ATTACHMENT_NAME], fetched_draft
    draft_attachment = client.call_tool(
        "mail_get_attachment",
        {"folder": "Drafts", "id": stored["id"], "attachment_index": 0},
    )["attachment"]
    assert base64.b64decode(draft_attachment["data_base64"]) == DRAFT_ATTACHMENT_BYTES, draft_attachment


def main() -> int:
    if len(sys.argv) != 2:
        print(f"usage: {sys.argv[0]} /path/to/workmail-mcp", file=sys.stderr)
        return 2

    fixture = JMAPFixture()
    try:
        configure_env(fixture.url)
        client = MCPClient(sys.argv[1])
        try:
            init = client.request(
                "initialize",
                {
                    "protocolVersion": "2025-11-25",
                    "capabilities": {},
                    "clientInfo": {"name": "jmap-fixture-integration", "version": "1.0"},
                },
            )
            assert init["serverInfo"]["name"] == "workmail-mcp", init
            client.notify("notifications/initialized")

            names = {tool["name"] for tool in client.request("tools/list")["tools"]}
            assert names == EXPECTED_TOOLS, names

            check_reads(client)
            check_guardrails(client)
            check_writes(client)
        finally:
            client.close()
    finally:
        fixture.close()

    print("OK: JMAP MCP integration suite passed")
    print("OK: reads, two-phase writes, id refs, and guardrails passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
