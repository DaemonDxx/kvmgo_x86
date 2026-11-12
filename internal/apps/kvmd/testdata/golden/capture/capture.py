#!/usr/bin/env python3
"""Capture golden HTTP/WS responses from the Python kvmd daemon.

The harness runs inside the capture container (see Dockerfile), starts kvmd
with the deterministic configuration from /golden/config, replays
/golden/cases.json and writes canonical responses next to it.

Only the Python implementation is allowed to produce golden files; the Go test
only compares against them.
"""

import asyncio
import base64
import json
import os
import re
import shutil
import signal
import socket
import subprocess
import sys
import time
from pathlib import Path

import aiohttp

GOLDEN = Path(os.environ.get("GOLDEN_DIR", "/golden"))
SOCK = Path("/run/kvmd/kvmd.sock")
CASES = GOLDEN / "cases.json"
PYTHON = sys.executable

COOKIE_RE = re.compile(r"auth_token=([0-9a-f]{64})")


def load_cases() -> dict:
    with CASES.open("r", encoding="utf-8") as file:
        return json.load(file)


def normalize(value: object, path: tuple[str, ...] = ()) -> object:
    """Replace volatile fields with stable markers.

    The same rules live in golden_test.go; keeping the canon deterministic
    makes `make golden-capture` reproducible in CI.
    """
    if isinstance(value, dict):
        if is_plain_text_body(value):
            out = {}
            text = normalize_prometheus_text(str(value.get("text", "")))
            for key, item in value.items():
                if key == "text":
                    out[key] = text
                elif key == "base64":
                    out[key] = base64.b64encode(text.encode("utf-8")).decode("ascii")
                else:
                    out[key] = normalize(item, path + (key,))
            return out
        out = {}
        for key, item in value.items():
            if key == "set-cookie":
                out[key] = normalize_cookies(item)
            else:
                out[key] = normalize(item, path + (key,))
        return out
    if isinstance(value, list):
        return [normalize(item, path) for item in value]
    if isinstance(value, str):
        if path[-2:] == ("node", "host") or "kernel" in path:
            return "<string>"
        return value
    if isinstance(value, bool):
        if path and path[-1] == "online":
            return "<bool>"
        return value
    if isinstance(value, (int, float)):
        if path and path[-1] == "inactivity":
            return "<number>"
        if path[-3:] == ("health", "cpu", "percent"):
            return "<number>"
        if any(path[i:i + 2] == ("health", "mem") for i in range(len(path) - 1)):
            return "<number>"
        return value
    return value


PROMETHEUS_VOLATILE_RE = re.compile(
    r"(?m)^(pikvm_hw_(?:cpu|mem|temp|uptime)(?:_\w+)*)\s+\S+$",
)


def is_plain_text_body(value: dict) -> bool:
    content_type = value.get("content_type")
    return (
        isinstance(content_type, str)
        and content_type.startswith("text/plain")
        and "text" in value
    )


def normalize_prometheus_text(text: str) -> str:
    return PROMETHEUS_VOLATILE_RE.sub(r"\1 <number>", text)


def normalize_cookies(value: object) -> object:
    if not isinstance(value, list):
        return value
    out = []
    for item in value:
        if not isinstance(item, str):
            out.append(item)
            continue
        parts = item.split("; ")
        parts = [COOKIE_RE.sub("auth_token=<token>", part) for part in parts]
        if len(parts) > 1:
            parts[1:] = sorted(parts[1:])
        out.append("; ".join(parts))
    return out


def dump_json(path: Path, value: object) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("w", encoding="utf-8") as file:
        json.dump(normalize(value), file, ensure_ascii=False, indent=4, sort_keys=True)
        file.write("\n")


def canonical_body(raw: bytes, content_type: str) -> object:
    try:
        return json.loads(raw.decode("utf-8"))
    except Exception:
        return {
            "text": raw.decode("utf-8", errors="replace"),
            "base64": base64.b64encode(raw).decode("ascii"),
            "content_type": content_type,
        }


def canonical_headers(headers: "aiohttp.typedefs.LooseHeaders") -> dict:
    out: dict[str, object] = {}
    for key in ("content-type", "content-disposition", "location"):
        value = headers.get(key)
        if value is not None:
            out[key] = value
    cookies = headers.getall("set-cookie", [])
    if cookies:
        out["set-cookie"] = cookies
    return out


def wait_socket(deadline: float) -> None:
    while time.monotonic() < deadline:
        if SOCK.exists():
            try:
                with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as sock:
                    sock.settimeout(0.2)
                    sock.connect(str(SOCK))
                return
            except OSError:
                pass
        time.sleep(0.05)
    raise RuntimeError(f"kvmd socket {SOCK} did not appear")


def start_kvmd(scenario: dict) -> "subprocess.Popen[bytes]":
    log_path = Path(f"/tmp/kvmd-{scenario['name']}.log")
    log = log_path.open("wb")
    cmd = [
        PYTHON,
        "-m",
        "kvmd.apps.kvmd",
        "--main-config",
        str(GOLDEN / "config" / "main.yaml"),
        "--legacy-auth-config",
        str(GOLDEN / "config" / "empty.yaml"),
        "--override-dir",
        str(GOLDEN / "config" / "empty.d"),
        "--override-config",
        str(GOLDEN / scenario["override"]),
        "--run",
    ]
    env = dict(os.environ)
    env["PYTHONPATH"] = "/stubs:/src"
    env["PYTHONUNBUFFERED"] = "1"
    env["PYTHONDONTWRITEBYTECODE"] = "1"
    env["HOME"] = "/tmp"
    process = subprocess.Popen(
        cmd,
        stdout=log,
        stderr=log,
        env=env,
        cwd="/",
    )
    process._golden_log = log_path  # type: ignore[attr-defined]
    process._golden_log_file = log  # type: ignore[attr-defined]
    return process


def stop_kvmd(process: "subprocess.Popen[bytes]") -> None:
    if process.poll() is None:
        process.send_signal(signal.SIGTERM)
        try:
            process.wait(timeout=5)
        except Exception:
            process.kill()
            process.wait(timeout=5)
    process._golden_log_file.close()  # type: ignore[attr-defined]


async def http_cases(session: aiohttp.ClientSession, scenario: dict, cookie_box: dict) -> None:
    out_dir = GOLDEN / "http" / scenario["name"]
    if out_dir.exists():
        shutil.rmtree(out_dir)
    out_dir.mkdir(parents=True)

    for case in scenario.get("http", []):
        headers = dict(case.get("headers", {}))
        if case.get("use_cookie"):
            if "auth_token" not in cookie_box:
                raise RuntimeError(f"case {case['name']} needs a login cookie")
            headers["Cookie"] = f"auth_token={cookie_box['auth_token']}"

        body = None
        if "form" in case:
            body = case["form"]
            headers["Content-Type"] = "application/x-www-form-urlencoded"

        async with session.request(
            case["method"],
            f"http://localhost{case['path']}",
            headers=headers,
            data=body,
            allow_redirects=False,
        ) as response:
            raw = await response.read()
            content_type = response.headers.get("Content-Type", "")
            record = {
                "status": response.status,
                "headers": canonical_headers(response.headers),
                "body": canonical_body(raw, content_type),
            }
            if case.get("save_cookie"):
                for value in response.headers.getall("set-cookie", []):
                    match = COOKIE_RE.search(value)
                    if match:
                        cookie_box["auth_token"] = match.group(1)
                        break
                if "auth_token" not in cookie_box:
                    raise RuntimeError(f"case {case['name']} did not return an auth token")
            dump_json(out_dir / f"{case['name']}.json", record)


async def drain(ws: aiohttp.ClientWebSocketResponse, duration: float) -> list:
    """Collect all frames arriving within the given duration."""
    deadline = time.monotonic() + duration
    frames = []
    while True:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return frames
        try:
            message = await ws.receive(timeout=remaining)
        except asyncio.TimeoutError:
            return frames
        if message.type == aiohttp.WSMsgType.TEXT:
            frames.append(message)
        elif message.type == aiohttp.WSMsgType.BINARY:
            frames.append(message)
        elif message.type in (
            aiohttp.WSMsgType.CLOSED,
            aiohttp.WSMsgType.CLOSING,
            aiohttp.WSMsgType.ERROR,
        ):
            return frames


def ws_initial_events(messages: list, wanted: list[str], events: dict) -> None:
    for message in messages:
        if message.type != aiohttp.WSMsgType.TEXT:
            continue
        try:
            event = json.loads(message.data)
        except Exception:
            continue
        event_type = event.get("event_type")
        if event_type not in wanted:
            continue
        if event_type == "info" and event_type in events:
            # /info is broadcast per field; merge the partial updates so the
            # golden event contains the whole initial state.
            events[event_type]["event"].update(event.get("event") or {})
            continue
        if event_type not in events:
            events[event_type] = event


async def ws_case(session: aiohttp.ClientSession, scenario: dict) -> None:
    spec = scenario.get("ws")
    if not spec:
        return

    async with session.ws_connect(f"ws://localhost{spec['path']}") as ws:
        wanted = spec.get("collect", [])
        events: dict[str, object] = {}
        deadline = time.monotonic() + 10
        while len(events) < len(wanted) and time.monotonic() < deadline:
            ws_initial_events(await drain(ws, 0.5), wanted, events)
        # Let the remaining per-field info updates arrive before sealing the
        # merged initial state.
        ws_initial_events(await drain(ws, 0.7), wanted, events)

        missing = [name for name in wanted if name not in events]
        if missing:
            raise RuntimeError(f"missing ws events: {missing}; got {sorted(events)}")

        transcript: list[dict] = []
        for step in spec.get("steps", []):
            if step["kind"] == "text":
                await ws.send_str(step["text"])
            elif step["kind"] == "binary":
                await ws.send_bytes(base64.b64decode(step["base64"]))
            else:
                raise RuntimeError(f"unknown ws step kind: {step['kind']}")

            for message in await drain(ws, 0.2):
                if message.type == aiohttp.WSMsgType.BINARY:
                    transcript.append({
                        "type": "binary",
                        "data": bytes(message.data).hex(),
                    })
                elif message.type == aiohttp.WSMsgType.TEXT:
                    try:
                        event = json.loads(message.data)
                    except Exception:
                        continue
                    if event.get("event_type") == "pong":
                        transcript.append({"type": "text", "event": event})

        dump_json(GOLDEN / "ws" / f"{scenario['name']}.json", {
            "events": events,
            "transcript": transcript,
        })


async def ws_auth_case(session: aiohttp.ClientSession, scenario: dict) -> None:
    spec = scenario.get("ws_auth")
    if not spec:
        return
    try:
        async with session.ws_connect(f"ws://localhost{spec['path']}") as ws:
            await ws.close()
        status = 101
    except aiohttp.WSServerHandshakeError as ex:
        status = ex.status
    dump_json(GOLDEN / "ws" / f"{scenario['name']}-auth.json", {"status": status})


async def run_scenario(scenario: dict) -> None:
    process = start_kvmd(scenario)
    try:
        wait_socket(time.monotonic() + 20)
        connector = aiohttp.UnixConnector(path=str(SOCK))
        async with aiohttp.ClientSession(
            connector=connector,
            cookie_jar=aiohttp.DummyCookieJar(),
            timeout=aiohttp.ClientTimeout(total=20),
        ) as session:
            # Wait until the HTTP server is actually serving.
            deadline = time.monotonic() + 20
            while time.monotonic() < deadline:
                try:
                    async with session.get("http://localhost/auth/check") as response:
                        await response.read()
                    break
                except Exception:
                    await asyncio.sleep(0.05)
            else:
                raise RuntimeError("kvmd HTTP server did not become ready")

            cookie_box: dict[str, str] = {}
            await ws_case(session, scenario)
            await http_cases(session, scenario, cookie_box)
            await ws_auth_case(session, scenario)
    except Exception:
        process._golden_log_file.flush()  # type: ignore[attr-defined]
        log = process._golden_log  # type: ignore[attr-defined]
        if log.exists():
            print(f"--- kvmd log ({scenario['name']}) ---", file=sys.stderr)
            print(log.read_text(errors="replace"), file=sys.stderr)
        raise
    finally:
        stop_kvmd(process)


async def main() -> None:
    cases = load_cases()
    for scenario in cases["scenarios"]:
        print(f"capturing {scenario['name']} ...", file=sys.stderr)
        await run_scenario(scenario)
    print("capture complete", file=sys.stderr)


if __name__ == "__main__":
    asyncio.run(main())
