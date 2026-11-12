"""Stub for systemd.journal used by kvmd.logreader at import time.

The golden slice never reads the journal; only the module import has to work.
"""

LOG_DEBUG = 7


class Reader:  # pragma: no cover - never used by the golden slice
    def __init__(self, *args, **kwargs):
        raise RuntimeError("systemd journal is not available in the golden capture harness")

    def this_boot(self):
        raise RuntimeError("systemd journal is not available in the golden capture harness")
