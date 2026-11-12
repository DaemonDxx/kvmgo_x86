#!/usr/bin/env python3
"""PTY <-> real CH9329 serial proxy with raw traffic logging.

This is the real-hardware equivalent of fake_ch9329.py: kvmd opens a PTY,
while this process forwards bytes to /dev/ttyUSB0 and logs both directions.
It does not synthesize responses, so the CH9329 must be powered and answering
GET_INFO for kvmd to come online.
"""

from __future__ import annotations

import argparse
import os
import pty
import select
import signal
import sys
import termios
import tty


def configure_serial(fd: int, baud: int) -> None:
    attrs = termios.tcgetattr(fd)
    attrs[0] = 0  # iflag
    attrs[1] = 0  # oflag
    attrs[2] = termios.CS8 | termios.CREAD | termios.CLOCAL
    attrs[3] = 0  # lflag
    attrs[4] = baud
    attrs[5] = baud
    termios.tcsetattr(fd, termios.TCSANOW, attrs)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--device", default="/dev/ttyUSB0")
    parser.add_argument("--link", required=True, help="symlink for the PTY slave")
    parser.add_argument("--down", required=True, help="kvmd -> CH9329 raw log")
    parser.add_argument("--up", required=True, help="CH9329 -> kvmd raw log")
    parser.add_argument("--baud", type=int, default=termios.B9600)
    args = parser.parse_args()

    device = os.open(args.device, os.O_RDWR | os.O_NOCTTY | os.O_NONBLOCK)
    configure_serial(device, args.baud)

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

    print(f"CH9329 proxy {args.device} <-> {slave_name} ({args.link})", flush=True)
    with open(args.down, "wb", buffering=0) as down, open(args.up, "wb", buffering=0) as up:
        while not should_stop:
            readable, _, _ = select.select([master, device], [], [], 0.2)
            for fd in readable:
                try:
                    data = os.read(fd, 4096)
                except OSError:
                    continue
                if not data:
                    continue
                if fd == master:
                    down.write(data)
                    try:
                        os.write(device, data)
                    except OSError:
                        pass
                else:
                    up.write(data)
                    try:
                        os.write(master, data)
                    except OSError:
                        pass

    try:
        os.unlink(args.link)
    except FileNotFoundError:
        pass
    os.close(master)
    os.close(slave)
    os.close(device)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
