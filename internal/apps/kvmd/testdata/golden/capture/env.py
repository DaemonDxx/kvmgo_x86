"""Fake path prefixes for the capture container.

Mounted over /src/kvmd/env.py, like kvmd/testenv/env.py does for the upstream
test environment.
"""

from typing import Final


ETC_PREFIX:    Final[str] = "/golden/fakes"
SYSFS_PREFIX:  Final[str] = "/golden/fakes"
PROCFS_PREFIX: Final[str] = "/golden/fakes"
