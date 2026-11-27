import errno
import json
import os
import socket
import sys

try:
    from mako.template import Template
except ModuleNotFoundError as error:
    if error.name != "mako":
        raise
    sys.exit("kvmd-nginx-mkconf: install Mako for python3 (python3-mako on Debian/Ubuntu)")


def ipv6_enabled():
    if not socket.has_ipv6:
        return False
    try:
        with socket.socket(socket.AF_INET6, socket.SOCK_STREAM) as probe:
            probe.bind(("::1", 0))
        return True
    except OSError as error:
        if error.errno in (errno.EADDRNOTAVAIL, errno.EAFNOSUPPORT):
            return False
        if error.errno == errno.EADDRINUSE:
            return True
        raise


values, input_path, output_path, print_result = sys.argv[1:5]
sys.argv = sys.argv[5:]
with open(input_path, "r") as source:
    template = source.read()
rendered = Template(template).render(**json.loads(values), ipv6_enabled=ipv6_enabled())

if print_result == "true":
    print(rendered)

# Match the original CLI: replace the path (including symlinks) only after
# rendering succeeds. Do not truncate the target if output_path is a symlink.
try:
    os.remove(output_path)
except FileNotFoundError:
    pass
with open(output_path, "w") as output:
    output.write(rendered)
