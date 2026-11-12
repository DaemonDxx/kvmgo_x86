#!/usr/bin/env python3
"""Check the raw CH9329 byte stream captured by socat.

The input is a binary file with bytes sent by kvmd to the CH9329 chip. We scan
for valid 0x57 0xAB frames, verify checksums, and assert that the live VNC
input produced keyboard, mouse, wheel, extended-button and clipboard events.
"""

from __future__ import annotations

import sys
from dataclasses import dataclass


FRAME_LENGTHS = {
    (0x00, 0x01, 0x00): 3,  # GET_INFO
    (0x00, 0x02, 0x08): 11,  # keyboard
    (0x00, 0x04, 0x07): 10,  # absolute mouse
    (0x00, 0x05, 0x05): 8,  # relative mouse
    (0x00, 0x0F, 0x00): 3,  # reset
}


@dataclass
class Frame:
    command: tuple[int, int, int]
    payload: bytes

    @property
    def body(self) -> bytes:
        # command (3 bytes) + data, without 57 AB and the checksum
        return self.payload[2:-1]


def parse(data: bytes) -> list[Frame]:
    frames: list[Frame] = []
    i = 0
    while i + 5 < len(data):
        if data[i] != 0x57 or data[i + 1] != 0xAB:
            i += 1
            continue
        command = tuple(data[i + 2 : i + 5])
        length = FRAME_LENGTHS.get(command)
        if length is None:
            i += 1
            continue
        end = i + 2 + length + 1
        if end > len(data):
            break
        frame = data[i:end]
        if sum(frame[:-1]) & 0xFF != frame[-1]:
            i += 1
            continue
        frames.append(Frame(command=command, payload=frame))
        i = end
    return frames


def main() -> int:
    if len(sys.argv) != 2:
        print("usage: check_ch9329.py <hid-down.bin>", file=sys.stderr)
        return 2
    data = open(sys.argv[1], "rb").read()
    frames = parse(data)
    keyboard = [f for f in frames if f.command == (0x00, 0x02, 0x08)]
    absolute = [f for f in frames if f.command == (0x00, 0x04, 0x07)]
    relative = [f for f in frames if f.command == (0x00, 0x05, 0x05)]

    keys: set[int] = set()
    mods: set[int] = set()
    buttons: set[int] = set()
    wheels: set[int] = set()
    xs: list[int] = []
    ys: list[int] = []
    for frame in keyboard:
        body = frame.body
        mods.add(body[3])
        for code in body[5:11]:
            if code:
                keys.add(code)
    for frame in absolute + relative:
        body = frame.body
        # body = command (3 bytes) + data; the fixed command prefix byte is
        # body[3], buttons are body[4].
        buttons.add(body[4])
        if frame.command == (0x00, 0x04, 0x07):
            xs.append(body[5] | body[6] << 8)
            ys.append(body[7] | body[8] << 8)
            wheels.add(body[9])
        else:
            wheels.add(body[7])

    print(f"CH9329 frames: total={len(frames)} keyboard={len(keyboard)} "
          f"mouse_abs={len(absolute)} mouse_rel={len(relative)}")
    print(f"CH9329 mods: {sorted(hex(m) for m in mods)}")
    print(f"CH9329 keys (HID usage): {sorted(hex(k) for k in keys)}")
    print(f"CH9329 buttons: {sorted(hex(b) for b in buttons)}")
    print(f"CH9329 wheel values: {sorted(hex(w) for w in wheels)}")
    print(f"CH9329 x: min={min(xs) if xs else None} max={max(xs) if xs else None}")
    print(f"CH9329 y: min={min(ys) if ys else None} max={max(ys) if ys else None}")

    errors: list[str] = []
    if not keyboard:
        errors.append("no keyboard frames")
    if not absolute:
        errors.append("no absolute mouse frames")
    if 0x01 not in mods:
        errors.append("Ctrl modifier was not observed")
    if 0x02 not in mods:
        errors.append("Shift modifier was not observed")
    if 0x40 not in mods:
        errors.append("AltGr modifier was not observed")
    if 0x04 not in keys:  # KEY_A
        errors.append("key A was not observed")
    if not any(b & 0x01 for b in buttons):
        errors.append("left mouse button was not observed")
    if not any(b & 0x02 for b in buttons):
        errors.append("right mouse button was not observed")
    if not any(b & 0x04 for b in buttons):
        errors.append("middle mouse button was not observed")
    if not any(b & 0x08 for b in buttons):
        errors.append("back mouse button was not observed")
    if not any(b & 0x10 for b in buttons):
        errors.append("forward mouse button was not observed")
    if not any(w not in (0, 0xFF) for w in wheels):
        errors.append("mouse wheel was not observed")
    if xs and (min(xs) > 32 or max(xs) < 4000):
        errors.append(f"mouse corners were not remapped: x={min(xs)}..{max(xs)}")
    if ys and (min(ys) > 32 or max(ys) < 4000):
        errors.append(f"mouse corners were not remapped: y={min(ys)}..{max(ys)}")
    # Clipboard text "acceptance" contains T, N and P, which are not pressed by
    # the other input checks. Their presence proves /hid/print reached CH9329.
    for name, code in (("T", 0x17), ("N", 0x11), ("P", 0x13)):
        if code not in keys:
            errors.append(f"clipboard key {name} was not observed")

    if errors:
        for error in errors:
            print(f"CH9329 CHECK FAILED: {error}")
        return 1
    print("CH9329 CHECK OK")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
