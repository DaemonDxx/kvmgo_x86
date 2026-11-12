# Capture environment for the Python kvmd reference implementation.
#
# The upstream ../kvmd/testenv/Dockerfile carries the full Arch test
# environment (including ustreamer and web tooling). The golden harness only
# needs the Python daemon, so this image stays small and reproducible: the kvmd
# sources are mounted read-only at /src by the Makefile target.
FROM python:3.14-slim

ENV PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1

RUN apt-get update \
    && apt-get install -y --no-install-recommends gcc libc6-dev linux-libc-dev libxkbcommon0 \
    && rm -rf /var/lib/apt/lists/*

RUN mkdir -p /run/kvmd

COPY capture/requirements.txt /tmp/requirements.txt
RUN pip install --no-cache-dir -r /tmp/requirements.txt

# The real ustreamer Python bindings are built from source upstream; the
# offline golden slice only needs the module to be importable. The journal is
# stubbed for the same reason: the slice does not read it.
COPY capture/ustreamer.py /stubs/ustreamer.py
COPY capture/stubs/gpiod.py /stubs/gpiod.py
COPY capture/stubs/systemd /stubs/systemd

COPY capture/capture.py /capture.py
COPY capture/env.py /env.py

WORKDIR /
CMD ["python", "/capture.py"]
