# Packaging

Install channels for `dmed` live here. The OS package artifacts (`.deb`,
`.rpm`, Arch `.pkg.tar.zst`, Termux `.deb`, Windows `.zip`) are built by the
`Makefile` and attached to every GitHub Release; the directories below hold the
external package-manager definitions and how to publish them.

| Channel | Directory | User command |
| --- | --- | --- |
| Homebrew (macOS/Linux) | [`homebrew-tap/`](homebrew-tap/) | `brew install dedomorozoff/tap/dmed` |
| Scoop (Windows) | [`scoop-bucket/`](scoop-bucket/) | `scoop bucket add dedomorozoff https://github.com/dedomorozoff/scoop-bucket && scoop install dmed` |
| Winget (Windows) | [`winget/`](winget/) | `winget install --id dedomorozoff.dmed -e` |
| AUR (Arch Linux) | [`aur/`](aur/) | `yay -S dmed-bin` (after publishing the AUR repos) |

The Homebrew tap lives at `dedomorozoff/homebrew-tap`, the Scoop bucket at
`dedomorozoff/scoop-bucket`, and the Winget manifests are proposed through a
pull request to `microsoft/winget-pkgs` (currently
[#512308](https://github.com/microsoft/winget-pkgs/pull/512308)). Each
directory's README has the publishing steps and a release checklist (update the
version, URLs and checksums from the GitHub Release assets' `sha256` digests).

Validate before publishing:

```sh
# Winget (Windows)
winget validate --manifest packaging/winget/manifests/d/dedomorozoff/dmed/0.12.0
```
