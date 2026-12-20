# Winget manifests

These are the multi-file manifests for `dedomorozoff.dmed`, laid out at the
path a `microsoft/winget-pkgs` pull request expects:

```
manifests/d/dedomorozoff/dmed/<version>/
  dedomorozoff.dmed.yaml
  dedomorozoff.dmed.installer.yaml
  dedomorozoff.dmed.locale.en-US.yaml
```

The installer is the standalone Windows amd64 executable
(`dmed-windows-amd64.exe`), registered as a portable command `dmed`.

## Try without waiting for winget-pkgs

```powershell
winget validate --manifest packaging\winget\manifests\d\dedomorozoff\dmed\0.12.0
winget install --manifest packaging\winget\manifests\d\dedomorozoff\dmed\0.12.0
```

Once the manifest is merged into `microsoft/winget-pkgs`, users install with:

```powershell
winget install --id dedomorozoff.dmed -e
```

## Submitting to winget-pkgs

Use `wingetcreate` (it forks, copies the manifests and opens the PR):

```powershell
wingetcreate submit packaging\winget\manifests\d\dedomorozoff\dmed\0.12.0
```

Or copy the `manifests/d/dedomorozoff/dmed/<version>/` tree into a fork of
`microsoft/winget-pkgs` and open a PR titled
`New package: dedomorozoff.dmed version <version>`. Validate first:

```powershell
winget validate --manifest packaging\winget\manifests\d\dedomorozoff\dmed\0.12.0
```

## Release checklist

For every new release:

1. Create `packaging/winget/manifests/d/dedomorozoff/dmed/<version>/` from the
   previous version.
2. Update `PackageVersion`, `InstallerUrl` and `InstallerSha256` (the release
   asset `dmed-windows-amd64.exe`; the GitHub release API reports its
   `digest`), `ReleaseNotesUrl` and any release notes.
3. Validate with `winget validate --manifest …` and submit with
   `wingetcreate update dedomorozoff.dmed --version <version> --urls
   <installer-url>` or `wingetcreate submit` as above.
