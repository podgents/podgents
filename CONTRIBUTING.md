# Contributing to PodGents

[简体中文](CONTRIBUTING.zh-CN.md) · **English**

Thank you for contributing to PodGents! Before opening a Pull Request, please review the licensing, CLA, and commit signing requirements below.

## 1. License & Contributor License Agreement (CLA)

PodGents is licensed under the **Apache License 2.0 with PodGents Additional Conditions** ([LICENSE](LICENSE)).

Every contributor must sign the [PodGents CLA](CLA.md) before a Pull Request can be merged:
1. Open your Pull Request against `main`.
2. The CLA Assistant workflow will post a comment prompting you to review [CLA.md](CLA.md).
3. Reply on the Pull Request with:

```text
I have read the CLA Document and I hereby sign the CLA
```

Your signature is recorded automatically in `.github/cla/signatures.json`.

## 2. Commit Signing (GPG)

To verify authorship and protect repository supply-chain integrity, contributors are recommended to sign Git commits with a GPG key registered on GitHub:

```bash
# 1. Generate a GPG key (Ed25519 / RSA 4096) if you don't have one
gpg --full-generate-key

# 2. List secret keys and copy the key ID
gpg --list-secret-keys --keyid-format=long

# 3. Configure Git to sign all commits with your key (use a GitHub-verified user.email)
git config --global user.signingkey <KEY_ID>
git config --global commit.gpgsign true
git config --global tag.gpgSign true
# On Apple Silicon macOS with Homebrew, point Git to gpg explicitly:
git config --global gpg.program /opt/homebrew/bin/gpg

# 4. Export public key and add it to GitHub (Settings -> SSH and GPG keys, or via gh CLI)
gpg --armor --export <KEY_ID> | gh gpg-key add -
```

Verify locally with `git log --show-signature -n 1`.

## 3. Development & Pull Requests

- Engineering architecture, module boundaries, state machines and test commands are documented in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).
- Keep PRs focused, use English commit messages, and run relevant `contracts`, `server`, `daemon`, `cli`, `web`, or `desktop` tests before pushing.
- CI runs on pull requests only and covers fast static checks (version sync, Go formatting and vet, web and desktop typecheck). It does not run the test suites, so keep your local runs green.

## 4. Community

Participation in issues, pull requests and discussions follows the [Code of Conduct](CODE_OF_CONDUCT.md). Report security problems privately as described in [SECURITY.md](SECURITY.md), never in a public issue.
