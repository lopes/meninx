# Security Policy

## Supported Versions

Security fixes are applied to `main` and the latest tagged release.

| Version | Supported |
| :--- | :--- |
| Latest release / `main` | Yes |
| Older releases | No |

## Reporting a Vulnerability

Please **do not** report security vulnerabilities through public GitHub issues.

Instead, report vulnerabilities privately via GitHub Security Advisories:

- https://github.com/lopes/meninx/security/advisories/new

Include a description of the issue, reproduction steps (using synthetic data), and impact. You can expect an initial acknowledgement within 72 hours.

## Security Model & Guardrails

`meninx` is designed as a local, offline-first cortex tool with explicit trust boundaries:

- **Loopback binding by default:** `meninx serve` binds to `127.0.0.1` and validates the HTTP `Host` header against loopback/configured bind hosts to mitigate DNS rebinding.
- **Read-only HTTP surface:** Only `GET` and `HEAD` requests are accepted; all mutating HTTP methods return `405 Method Not Allowed`.
- **Offline Content-Security-Policy:** Every response enforces `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self';`. Served `.svg` files additionally receive `default-src 'none'; style-src 'unsafe-inline'; sandbox`.
- **Path & symlink confinement:** Cortex scanning, local asset/CSS serving, template loading, `build` reads, and `new` target paths reject `..` traversal and resolve symlinks via `filepath.EvalSymlinks` to confine all cortex operations strictly inside the cortex root. Static site writes (`meninx build`, including `--out`) enforce non-symlink confinement inside the validated output directory while refusing the cortex root, ancestors, `.git`, active config, collections, templates, `static_dir`, and stylesheets.
- **Safe Markdown rendering by default:** Raw HTML in Markdown is disabled unless `allow_unsafe_html: true` is explicitly configured globally or per collection.
- **Non-mutation guarantee:** Existing files are never modified; `meninx new` uses `O_CREATE|O_EXCL`.
