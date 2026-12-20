# Scoop bucket for dmed

`bucket/dmed.json` installs the Windows amd64 build from the
`dmed_<version>_windows-amd64.zip` release asset.

```powershell
scoop bucket add dedomorozoff https://github.com/dedomorozoff/scoop-bucket
scoop install dmed
```

Verify the install with `dmed --version`.

## Release checklist (maintainer)

For every new release:

1. Update `version`, the `url` tag and `hash` in `bucket/dmed.json`. `hash` is
   the SHA256 of `dmed_<version>_windows-amd64.zip` (the release API reports
   it as the asset's `digest`; `scoop hash <url>` prints it too).
2. Push the manifest to `main` and run `scoop update` + `scoop update dmed`
   on Windows.
3. `autoupdate` rewrites the URL/version when the hash is updated alongside
   it; `checkver` reports when a new GitHub tag exists.
