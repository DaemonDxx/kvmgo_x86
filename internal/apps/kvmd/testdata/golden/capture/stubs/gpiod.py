"""Stub for the gpiod bindings used by the always-present __gpio__ driver.

kvmd/apps/_scheme.py always mixes in the "__gpio__" driver class even when no
GPIO channels are configured. The class body only references these symbols at
runtime, so an importable stub is enough for the golden slice.
"""


class LineSettings:  # pragma: no cover - never used without GPIO channels
    def __init__(self, *args, **kwargs):
        pass


class LineRequest:  # pragma: no cover
    def set_value(self, *args, **kwargs):
        pass


class _Direction:
    OUTPUT = "output"
    INPUT = "input"


class _Value:
    def __init__(self, value=False):
        self.value = value


class _Line:
    Direction = _Direction()
    Value = _Value


line = _Line()


def request_lines(*args, **kwargs):  # pragma: no cover
    raise RuntimeError("gpiod is not available in the golden capture harness")
