---
name: publish-windowsagent-release
description: "Validate, tag, publish and check a public WindowsAgent AssistGUI release through the repository's GitHub Actions workflow. Use for an explicitly requested release, tag or public asset verification. Runtime deployment and Rule changes follow separate workflows."
---

# Publish AssistGUI

The [tag workflow](../../../.github/workflows/release.yml) builds a
framework-dependent WinUI package with its sibling Go backend. The two public
assets are `windows-assist-gui.zip` and `SHA256SUMS`. GitHub also generates
source archives. The Harness builds its own runtime from a trusted checkout.
Never attach a separate EXE, runtime catalog, Skill bundle or Rule.

## Confirm scope and identity

Require explicit release authorization. This includes pushing the intended
commit and annotated tag to origin. It does not include force pushes,
rewriting a tag, deleting a release, deploying to a PC or restarting a runtime.
Keep unrelated changes out of the commit. Inspect Git status, remotes,
the exact commit and outgoing range. Check for private material.

Use the user-specified version if supplied. Otherwise choose the next patch
of the highest stable `vMAJOR.MINOR.PATCH` across local and remote tags and
state the proposed tag before publishing. Confirm absence locally, on origin
and in GitHub Releases, including drafts. Never reuse a published tag.

## Validate

Run the repository checks in `AGENTS.md` including cross-build, setup and
installer tests. Also run the packaging and managed contracts.

```bash
go test -race ./internal/bootstrap ./internal/assistbackend ./cmd/windows-runtime
python3 -m unittest scripts/tests/test_package_assist_gui.py scripts/tests/test_deploy_windows_binaries.py
dotnet run --project ui/windows-assist-gui/ContractTests --configuration Release
```

Push the authorized commit. Require the CI build of that exact SHA to pass.
For requested interactive acceptance, download its `assist-gui-candidate`
artifact, verify the checksum and run the extracted ZIP in an isolated
directory on the configured PC. Confirm the actual window, displayed state,
Bonjour discovery, explicit address and withdrawal on cancellation. A UI
test does not authorize confirming installation, entering the user's pairing
code, changing firewall rules, restarting services or enrolling Tailscale.

## Publish and verify

Use `git tag -a "$tag" "$sha" -m "$tag"` and `git push origin "refs/tags/$tag"`.
Find the `release.yml` run matching both tag and SHA, watch it to completion
and inspect failures. Retry a proven transient failure on the same immutable
commit only. A source correction requires a new version. Do not publish a
local archive as a substitute.

Verify the resolved commit, title `AssistGUI <tag>`, published status, URL,
and exact two asset names. Download them into an empty private directory.
Verify the single SHA-256 line and ZIP integrity. Compare both asset bytes
with the exact tag workflow artifact. Require the root apphost, managed DLL,
runtimeconfig, deps, PRI and sibling backend. Verify both executable GUI
subsystems. Report tag, commit, workflow link, release link, digest, actual
Windows acceptance and any unverified steps separately.
