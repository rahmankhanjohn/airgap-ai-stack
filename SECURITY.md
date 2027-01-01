# Security Policy

## Supported Versions

| Version | Supported |
|---------|-----------|
| Latest release | Yes |
| Previous release | Security fixes only |

## Reporting a Vulnerability

Please report security vulnerabilities to **security@rahmankhanjohn.dev** (PGP key available on GitHub profile).

Do **not** open public issues for security vulnerabilities.

### Response Timeline
- **Acknowledgment**: Within 48 hours
- **Initial Assessment**: Within 5 business days
- **Fix Timeline**: Critical: 7 days | High: 30 days | Medium: 90 days

### Disclosure Policy
- Coordinated disclosure preferred
- 90-day disclosure timeline after fix
- Credit given in release notes (unless anonymous requested)

## Security Features

This is an offline CLI that packs, verifies, and serves AI bundles on machines
with no internet egress. The security story is what the code actually does:

### Supply chain
- **Zero external Go dependencies** - the tool builds from the Go standard
  library alone, so the dependency graph is the standard library's.
- Every file in a bundle is **SHA256-hashed at pack time** and recorded in
  `manifest.json`; `verify` and `serve` re-check presence, size, and hash, and
  reject unlisted files.
- **ed25519-signed manifests**: `airgap keygen` creates a signing keypair,
  `airgap pack --signing-key` signs the manifest (detached signature over the
  exact bytes), and `airgap verify --signing-pubkey` checks it. A manifest
  regenerated or edited after signing fails verification - closing the
  tamper-and-repack path that an unsigned manifest allowed.

### Runtime
- Offline by design: the only network operations are the egress probes you
  explicitly request (`airgap check`) and the operator-chosen inference
  endpoint (`airgap eval`, `airgap serve` on loopback).
- No hardcoded secrets; bundle contents are validated (GGUF magic, file
  inventory) before anything is executed.
- The inference runtime is not bundled - it comes from the bundle `bin/`
  directory or the operator's PATH, under the operator's control.

### Known limitations (stated, not hidden)
- The inference endpoint on 127.0.0.1 is unauthenticated; anything local to
  the laptop can call it. Bind considerations are the operator's.
- Runtime binaries are not hash-pinned yet; the manifest records them, but a
  signed-manifest workflow should include the runtime binary in the bundle.

## Security Contacts
- **Primary**: Rahman Khan (security@rahmankhanjohn.dev)
- **PGP**: Available on GitHub profile
- **Emergency**: GitHub Security Advisory (private)

## Acknowledgments
We thank the security community for responsible disclosure.
