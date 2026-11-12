"""Minimal stub for the ustreamer Python bindings.

The golden slice only covers the offline streamer (no ustreamer process), so
the shared memory sink is never used. The real kvmd imports the module
unconditionally, therefore a stub is enough for the capture container.
"""


class Memsink:  # pragma: no cover - never instantiated in the golden slice
    def __init__(self, *args, **kwargs):
        raise RuntimeError("ustreamer Memsink is not available in the golden capture harness")

    def __enter__(self):
        return self

    def __exit__(self, *args):
        return False
