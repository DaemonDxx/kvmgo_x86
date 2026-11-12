# Vendored PiKVM frontend and defaults

These files are copied from [`pikvm/kvmd`](https://github.com/pikvm/kvmd) at
tag **v4.234** (commit `fe26d028fc493942e2f951f8cd487cd5163238e3`):

- `web/` — the browser frontend;
- `configs/` — reference configuration, nginx snippets, OS files;
- `extras/` — extra application manifests;
- `keymaps/` — keymap files from `contrib/keymaps/` in the upstream tree;
- `LICENSE` — upstream GPL-3.0 license.

The versions match `internal/version.Version = 4.234`. Do not edit these files
in place: deployment-specific overrides live in `deploy/`.
