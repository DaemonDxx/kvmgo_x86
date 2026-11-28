#!/usr/bin/env python3
"""The uStreamer HTTP endpoints used by kvmd, nginx and the VNC JPEG fallback."""

import http.server
import itertools
import json
import os
from pathlib import Path
import socketserver
import sys
import threading
import time
from urllib.parse import parse_qs, urlsplit

WIDTH, HEIGHT = 320, 240
JPEG = Path(__file__).with_name("frame.jpg").read_bytes()
FRAME_HEADERS = {
    "Content-Type": "image/jpeg",
    "Content-Length": str(len(JPEG)),
    "X-UStreamer-Online": "true",
    "X-UStreamer-Width": str(WIDTH),
    "X-UStreamer-Height": str(HEIGHT),
}
CLIENTS = {}
CLIENT_IDS = itertools.count()
CLIENT_LOCK = threading.Lock()


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        url = urlsplit(self.path)
        if url.path == "/state":
            with CLIENT_LOCK:
                clients = dict(CLIENTS)
            state = {
                "source": {
                    "online": True,
                    "resolution": {"width": WIDTH, "height": HEIGHT},
                    "desired_fps": self.server.desired_fps,
                },
                "stream": {"queued_fps": 5, "clients_stat": clients},
            }
            self.reply(json.dumps({"ok": True, "result": state}).encode(), {
                "Content-Type": "application/json",
            })
        elif url.path == "/snapshot":
            self.reply(JPEG, FRAME_HEADERS)
        elif url.path == "/stream":
            self.stream(parse_qs(url.query).get("key", [""])[0])
        else:
            self.send_error(404)

    def reply(self, body, headers):
        self.send_response(200)
        for name, value in headers.items():
            self.send_header(name, value)
        self.end_headers()
        self.wfile.write(body)

    def stream(self, key):
        with CLIENT_LOCK:
            client = str(next(CLIENT_IDS))
            CLIENTS[client] = {"fps": 5}
        try:
            self.send_response(200)
            self.send_header("Content-Type", "multipart/x-mixed-replace; boundary=frame")
            if key:
                self.send_header("Set-Cookie", f"stream_client={key}/{client}; Path=/")
            self.end_headers()
            headers = "".join(f"{name}: {value}\r\n" for name, value in FRAME_HEADERS.items())
            part = b"--frame\r\n" + headers.encode() + b"\r\n" + JPEG + b"\r\n"
            while True:
                self.wfile.write(part)
                time.sleep(0.2)
        except (BrokenPipeError, ConnectionResetError):
            pass
        finally:
            with CLIENT_LOCK:
                del CLIENTS[client]

    def address_string(self):
        return "unix"

    def log_message(self, *_args):
        pass


class Server(socketserver.ThreadingUnixStreamServer):
    daemon_threads = True


if __name__ == "__main__":
    socket = Path(sys.argv[1])
    socket.unlink(missing_ok=True)
    with Server(str(socket), Handler) as server:
        server.desired_fps = int(sys.argv[2])
        os.chmod(socket, 0o660)
        server.serve_forever()
