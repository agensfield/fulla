# Distribution

The source version is a development build. Use `go build -o dist/fulla .`
for local evaluation. No Git tag is needed for local packaging.

## Reproduce the packages

From a clean committed checkout with two new output paths, run

```sh
export GOTOOLCHAIN=go1.26.0
go run ./scripts/release --output dist/packages-a
go run ./scripts/release --output dist/packages-b
diff -r dist/packages-a dist/packages-b
python3 scripts/acceptance-release.py dist/packages-a "$(go run . --version)"
```

The tool builds from an isolated source archive. It writes CGO-disabled
Darwin and Linux binaries for arm64 and amd64, a source archive and
checksums. Each binary package includes the README, licenses and
`SOURCE.json`. The smoke test checks all four packages and runs only
the native executable. Use the same Go toolchain for repeatability.

## Publication is separate

The [release workflow](../.github/workflows/release.yml) requires a matching
non-development version, source on main and tracked, nonempty release notes
in `docs/releases/VERSION.md`. The tag and event must resolve to that
source. Tagged CI builds the packages twice and checks them on Linux and
macOS. Publication uses the verified artifacts and checks provenance and
downloaded assets. Versions below 1.0 and prereleases are marked previews.

The [public Go install](../.github/workflows/install-acceptance.yml) and
[Homebrew](../.github/workflows/homebrew-acceptance.yml) workflows are
manual installation drills. Generating a formula locally does not exercise
a Homebrew install. Keep published-install evidence separate from source
builds and [local acceptance](implementation-plan.md).
