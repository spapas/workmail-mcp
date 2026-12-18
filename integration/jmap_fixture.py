#!/usr/bin/env python3
"""Deterministic JMAP fixture for end-to-end MCP tests.

Implements only the RFC 8620/8621 methods used by workmail-mcp:
session discovery, Blob upload, Mailbox/get, Email/query, Email/get,
Thread/get, Blob/get, Identity/get, Email/set, and EmailSubmission/set.
State is in memory and reset on every run.
"""

from __future__ import annotations

import base64
import datetime as dt
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any
from urllib.parse import urlparse

ACCOUNT = "a1"
USERNAME = "integration@example.test"
PASSWORD = "integration-secret"
AUTH = base64.b64encode(f"{USERNAME}:{PASSWORD}".encode()).decode()

CAP_CORE = "urn:ietf:params:jmap:core"
CAP_MAIL = "urn:ietf:params:jmap:mail"
CAP_SUBMISSION = "urn:ietf:params:jmap:submission"
CAP_BLOB = "urn:ietf:params:jmap:blob"

INBOX = "m-inbox"
ARCHIVE = "m-archive"
DRAFTS = "m-drafts"
SENT = "m-sent"


def now() -> str:
    return dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def address(email: str, name: str = "") -> dict[str, Any]:
    return {"name": name, "email": email}


class Store:
    def __init__(self) -> None:
        self.mailboxes = {
            INBOX: {"id": INBOX, "name": "INBOX", "role": "inbox"},
            ARCHIVE: {"id": ARCHIVE, "name": "Archive", "role": "archive"},
            DRAFTS: {"id": DRAFTS, "name": "Drafts", "role": "drafts"},
            SENT: {"id": SENT, "name": "Sent", "role": "sent"},
        }
        self.blobs = {"b1": b"hello from jmap fixture\n"}
        self.blob_counter = 1
        self.emails = {}
        self.counter = 0
        self._seed()

    def add_blob(self, data: bytes) -> str:
        self.blob_counter += 1
        blob_id = f"b-upload-{self.blob_counter}"
        self.blobs[blob_id] = data
        return blob_id

    def _next_id(self, prefix: str) -> str:
        self.counter += 1
        return f"{prefix}-{self.counter}"

    def _add(self, **fields: Any) -> dict[str, Any]:
        email_id = self._next_id("e")
        email = {
            "id": email_id,
            "threadId": fields.pop("threadId", self._next_id("t")),
            "mailboxIds": {INBOX: True},
            "keywords": {},
            "size": 200,
            "receivedAt": now(),
            "sentAt": now(),
            "from": [address("sender@example.test", "Sender")],
            "to": [address(USERNAME)],
            "cc": [],
            "subject": "",
            "header:message-id": [f"<{email_id}@fixture.test>"],
            "header:in-reply-to": [],
            "header:references": [],
            "textBody": [],
            "htmlBody": [],
            "bodyValues": {},
            "attachments": [],
        }
        email.update(fields)
        self.emails[email_id] = email
        return email

    def _seed(self) -> None:
        self._add(
            subject="Integration plain message",
            textBody=[{"partId": "text"}],
            bodyValues={"text": {"value": "plain body marker", "isTruncated": False}},
        )
        blob = self.blobs["b1"]
        self._add(
            subject="Integration attachment",
            textBody=[{"partId": "text"}],
            bodyValues={"text": {"value": "attachment fixture body marker", "isTruncated": False}},
            attachments=[
                {"blobId": "b1", "type": "text/plain", "name": "hello.txt", "size": len(blob)}
            ],
        )
        root = self._add(
            subject="Integration thread",
            threadId="t-thread",
            textBody=[{"partId": "text"}],
            bodyValues={"text": {"value": "thread root", "isTruncated": False}},
        )
        self._add(
            subject="Re: Integration thread",
            threadId="t-thread",
            textBody=[{"partId": "text"}],
            bodyValues={"text": {"value": "thread reply", "isTruncated": False}},
            **{
                "header:in-reply-to": root["header:message-id"],
                "header:references": root["header:message-id"],
            },
        )
        self._add(
            subject="Integration disposable",
            textBody=[{"partId": "text"}],
            bodyValues={"text": {"value": "disposable", "isTruncated": False}},
        )

    def mailboxes_payload(self) -> list[dict[str, Any]]:
        out = []
        for mailbox in self.mailboxes.values():
            members = [
                e for e in self.emails.values() if e["mailboxIds"].get(mailbox["id"])
            ]
            out.append(
                {
                    **mailbox,
                    "totalEmails": len(members),
                    "unreadEmails": sum(
                        1 for e in members if not e["keywords"].get("$seen")
                    ),
                }
            )
        return out

    def query(self, args: dict[str, Any]) -> list[str]:
        flt = args.get("filter") or {}
        hits = []
        for email in self.emails.values():
            if not self._matches(email, flt):
                continue
            hits.append(email)

        hits.sort(key=lambda e: e["receivedAt"], reverse=True)
        limit = args.get("limit")
        if isinstance(limit, int):
            hits = hits[:limit]
        return [e["id"] for e in hits]

    def _matches(self, email: dict[str, Any], flt: dict[str, Any]) -> bool:
        if "inMailbox" in flt and not email["mailboxIds"].get(flt["inMailbox"]):
            return False

        def strip(value: Any) -> str:
            return str(value).lower()

        if "subject" in flt and strip(flt["subject"]) not in strip(email["subject"]):
            return False

        if "from" in flt:
            senders = " ".join(a["email"] for a in email["from"])
            if strip(flt["from"]) not in strip(senders):
                return False

        if "to" in flt:
            recipients = " ".join(a["email"] for a in email["to"])
            if strip(flt["to"]) not in strip(recipients):
                return False

        if "text" in flt:
            haystack = " ".join(
                [email["subject"]]
                + [a["email"] for a in email["from"] + email["to"]]
                + [v["value"] for v in email["bodyValues"].values()]
            )
            if strip(flt["text"]) not in strip(haystack):
                return False

        if "after" in flt and email["receivedAt"] < flt["after"]:
            return False

        if "before" in flt and email["receivedAt"] >= flt["before"]:
            return False

        return True

    def email_create(self, fields: dict[str, Any]) -> dict[str, Any]:
        body_values = fields.get("bodyValues") or {}
        attachments = []
        for att in fields.get("attachments") or []:
            blob_id = att.get("blobId", "")
            blob = self.blobs.get(blob_id, b"")
            attachments.append(
                {
                    "blobId": blob_id,
                    "type": att.get("type") or "application/octet-stream",
                    "name": att.get("name") or "",
                    "disposition": att.get("disposition") or "attachment",
                    "size": len(blob),
                }
            )
        email = self._add(
            mailboxIds={key: True for key, on in (fields.get("mailboxIds") or {}).items() if on},
            to=fields.get("to") or [],
            cc=fields.get("cc") or [],
            bcc=fields.get("bcc") or [],
            keywords=fields.get("keywords") or {},
            subject=fields.get("subject") or "",
            textBody=fields.get("textBody") or [],
            htmlBody=fields.get("htmlBody") or [],
            bodyValues=body_values,
            attachments=attachments,
            **{"from": fields.get("from") or []},
        )
        for header in ("header:in-reply-to", "header:references"):
            if header in fields:
                email[header] = [fields[header]]
        return email

    def apply_patch(self, email: dict[str, Any], patch: dict[str, Any]) -> None:
        for path, value in patch.items():
            if "/" in path:
                section, _, key = path.partition("/")
                if value is None:
                    email.get(section, {}).pop(key, None)
                else:
                    email.setdefault(section, {})[key] = value
            else:
                email[path] = value

    def deliver(self, draft_id: str) -> None:
        draft = self.emails.get(draft_id)
        if draft is None:
            return
        copy = dict(draft)
        copy["id"] = self._next_id("e")
        copy["mailboxIds"] = {INBOX: True}
        copy["keywords"] = {"$seen": True}
        copy["receivedAt"] = now()
        copy["header:message-id"] = [f"<{copy['id']}@fixture.test>"]
        self.emails[copy["id"]] = copy


class JMAPHandler(BaseHTTPRequestHandler):
    store: Store = Store()

    def log_message(self, *_args: Any) -> None:
        pass

    def _authorized(self) -> bool:
        header = self.headers.get("Authorization", "")
        return header == f"Basic {AUTH}"

    def _send(self, status: int, payload: Any) -> None:
        body = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self) -> None:
        if not self._authorized():
            self._send(401, {"error": "unauthorized"})
            return
        if urlparse(self.path).path != "/.well-known/jmap":
            self._send(404, {"error": "not found"})
            return

        host = self.headers.get("Host", "127.0.0.1")
        self._send(
            200,
            {
                "capabilities": {
                    CAP_CORE: {},
                    CAP_MAIL: {},
                    CAP_SUBMISSION: {},
                    CAP_BLOB: {},
                },
                "accounts": {ACCOUNT: {"name": USERNAME, "isPersonal": True}},
                "primaryAccounts": {CAP_MAIL: ACCOUNT},
                "username": USERNAME,
                "apiUrl": f"http://{host}/jmap/",
                "uploadUrl": f"http://{host}/upload/{{accountId}}",
            },
        )

    def _upload(self) -> None:
        length = int(self.headers.get("Content-Length", "0"))
        data = self.rfile.read(length)
        blob_id = self.store.add_blob(data)
        self._send(
            200,
            {
                "accountId": ACCOUNT,
                "blobId": blob_id,
                "type": self.headers.get("Content-Type", "application/octet-stream"),
                "size": len(data),
            },
        )

    def do_POST(self) -> None:
        if not self._authorized():
            self._send(401, {"error": "unauthorized"})
            return

        if urlparse(self.path).path.startswith("/upload/"):
            self._upload()
            return

        length = int(self.headers.get("Content-Length", "0"))
        request = json.loads(self.rfile.read(length) or b"{}")
        responses = [
            list(self._dispatch(call)) for call in request.get("methodCalls", [])
        ]
        self._send(200, {"methodResponses": responses})

    def _dispatch(self, call: list[Any]) -> tuple[str, Any, str]:
        name, args, call_id = call[0], call[1] or {}, call[2]
        store = self.store

        if name == "Mailbox/get":
            return name, {"accountId": ACCOUNT, "list": store.mailboxes_payload()}, call_id

        if name == "Email/query":
            return name, {"accountId": ACCOUNT, "ids": store.query(args)}, call_id

        if name == "Email/get":
            ids = args.get("ids")
            if ids is None:
                emails = list(store.emails.values())
            else:
                emails = [store.emails[i] for i in ids if i in store.emails]
            return name, {"accountId": ACCOUNT, "list": emails}, call_id

        if name == "Thread/get":
            out = []
            for thread_id in args.get("ids") or []:
                members = [
                    e["id"] for e in store.emails.values() if e["threadId"] == thread_id
                ]
                out.append({"id": thread_id, "emailIds": members})
            return name, {"accountId": ACCOUNT, "list": out}, call_id

        if name == "Blob/get":
            out = []
            for blob_id in args.get("ids") or []:
                data = store.blobs.get(blob_id)
                if data is not None:
                    out.append(
                        {
                            "id": blob_id,
                            "data": base64.b64encode(data).decode(),
                            "size": len(data),
                        }
                    )
            return name, {"accountId": ACCOUNT, "list": out}, call_id

        if name == "Identity/get":
            return name, {
                "accountId": ACCOUNT,
                "list": [{"id": "identity-1", "email": USERNAME}],
            }, call_id

        if name == "Email/set":
            return name, self._email_set(args), call_id

        if name == "EmailSubmission/set":
            created = {}
            for key, submission in (args.get("create") or {}).items():
                store.deliver(submission.get("emailId", ""))
                created[key] = {"id": f"submission-{key}", "emailId": submission.get("emailId")}
            return name, {"accountId": ACCOUNT, "created": created}, call_id

        return "error", {"type": "unknownMethod"}, call_id

    def _email_set(self, args: dict[str, Any]) -> dict[str, Any]:
        store = self.store
        payload: dict[str, Any] = {"accountId": ACCOUNT}

        created = {}
        for key, fields in (args.get("create") or {}).items():
            created[key] = {"id": store.email_create(fields)["id"]}
        if created:
            payload["created"] = created

        updated = {}
        for email_id, patch in (args.get("update") or {}).items():
            email = store.emails.get(email_id)
            if email is None:
                continue
            store.apply_patch(email, patch)
            updated[email_id] = {}
        if updated:
            payload["updated"] = updated

        destroyed = [i for i in (args.get("destroy") or []) if store.emails.pop(i, None)]
        if destroyed:
            payload["destroyed"] = destroyed

        return payload


class JMAPFixture:
    """Runs the fixture on a loopback port until close()."""

    def __init__(self) -> None:
        self.store = Store()
        handler = type("BoundJMAPHandler", (JMAPHandler,), {"store": self.store})
        self._server = ThreadingHTTPServer(("127.0.0.1", 0), handler)
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)
        self._thread.start()

    @property
    def url(self) -> str:
        host, port = self._server.server_address[:2]
        return f"http://{host}:{port}"

    def close(self) -> None:
        self._server.shutdown()
        self._server.server_close()
        self._thread.join(timeout=5)
