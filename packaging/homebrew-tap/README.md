# Homebrew tap for dmed

`Formula/dmed.rb` installs the prebuilt GitHub Release binary for macOS and
Linux (amd64/arm64), with no Go build dependency.

```sh
brew tap dedomorozoff/tap
brew install dmed
# or in one line:
brew install dedomorozoff/tap/dmed
```

`brew tap dedomorozoff/tap` maps to this repository (Homebrew strips the
`homebrew-` prefix).

## Release checklist (maintainer)

For every new release:

1. Update `version` and the four `url` tags and `sha256` values in
   `Formula/dmed.rb`. The checksums are the release assets
   `dmed-darwin-{amd64,arm64}` and `dmed-linux-{amd64,arm64}`; the GitHub
   release API reports each asset's `digest` as `sha256:…`.
2. Push the formula to `main`.
3. Run `brew audit --strict --online dedomorozoff/tap/dmed` and
   `brew test dedomorozoff/tap/dmed`.
