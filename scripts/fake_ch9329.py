#!/usr/bin/env python3
"""Minimal CH9329 serial responder for VNC acceptance tests.

It creates a PTY, exposes its slave as --link, logs every request frame to
--log and answers with a successful GET_INFO frame (LED byte 0x0F). This lets
the live input tests exercise the real kvmd HID plugin and the real CH9329
frame encoder even when the physical chip is not connected to a target.
"""

from __future__ import annotations

import argparse
import os
import pty
import select
import signal
import sys
import tty

FRAME_LENGTHS = {
    (0x00, 0x01, 0x00): 3,  # GET_INFO
    (0x00, 0x02, 0x08): 11,  # keyboard
    (0x00, 0x04, 0x07): 10,  # absolute mouse
    (0x00, 0x05, 0x05): 8,  # relative mouse
    (0x00, 0x0F, 0x00): 3,  # reset
}
INFO_RESPONSE = bytes([0x57, 0xAB, 0x00, 0x81, 0x03, 0x00, 0x00, 0x0F, 0x95])


def take_frame(buf: bytearray) -> bytes | None:
    while len(buf) >= 2:
        if buf[0] != 0x57 or buf[1] != 0xAB:
            del buf[0]
            continue
        if len(buf) < 5:
            return None
        length = FRAME_LENGTHS.get(tuple(buf[2:5]))
        if length is None:
            del buf[0]
            continue
        total = 2 + length + 1
        if len(buf) < total:
            return None
        frame = bytes(buf[:total])
        del buf[:total]
        return frame
    return None


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--link", required=True, help="symlink for the PTY slave")
    parser.add_argument("--log", required=True, help="raw request frame log")
    args = parser.parse_args()

    master, slave = pty.openpty()
    tty.setraw(slave)
    slave_name = os.ttyname(slave)
    try:
        os.unlink(args.link)
    except FileNotFoundError:
        pass
    os.symlink(slave_name, args.link)

    should_stop = False

    def stop(_signum: int, _frame: object) -> None:
        nonlocal should_stop
        should_stop = True

    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)

    print(f"fake CH9329 on {slave_name} -> {args.link}", flush=True)
    buffer = bytearray()
    with open(args.log, "wb", buffering=0) as log:
        while not should_stop:
            readable, _, _ = select.select([master], [], [], 0.2)
            if not readable:
                continue
            try:
                data = os.read(master, 4096)
            except OSError:
                break
            if not data:
                break
            buffer.extend(data)
            while True:
                frame = take_frame(buffer)
                if frame is None:
                    break
                log.write(frame)
                os.write(master, INFO_RESPONSE)

    try:
        os.unlink(args.link)
    except FileNotFoundError:
        pass
    os.close(master)
    os.close(slave)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
