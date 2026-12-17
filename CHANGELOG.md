<!-- markdownlint-disable MD024 -->
# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog][],
and this project adheres to [Semantic Versioning][].

<!--
## Unreleased

### Added
### Changed
### Removed
-->

## [0.2.2][] - 2026-12-17

### Changed

* Go applications can now use `mapstore` without pulling in `zerolog`.

### Fixed

* Versioned asset URLs prevent browsers
  from reusing outdated scripts and styles after a DZMap upgrade.

[0.2.2]: https://github.com/WoozyMasta/dzmap/compare/v0.2.1...v0.2.2

## [0.2.1][] - 2026-12-17

### Added

* Install DZMap as a systemd service with a single command.
* The CLI falls back to `/etc/dzmap/.env`
  when no local `.env` exists on non-Windows systems.

### Fixed

* The map catalog now skips container images in the same repository,
  so `dzmap pull` no longer reports errors after downloading all maps.

[0.2.1]: https://github.com/WoozyMasta/dzmap/compare/v0.2.0...v0.2.1

## [0.2.0][] - 2026-12-17

### Changed

* A single `dzmap` binary replaces `loader` and `server`.
  It builds, publishes, downloads and serves maps from a shared local cache.
* Each map is published as an OCI artifact.
  Topographic tiles, satellite imagery and GeoJSON datasets are separate layers.
  Install only what you need.
  Updates download only the layers that changed.
* The redesigned viewer lets you search for places and objects,
  jump to game coordinates, filter clustered markers,
  measure distances and export drawings.
  The viewer remembers your last map, layers and filters.
* A single container image ships without maps.
  The server can download published maps without a config file
  and serve installed maps offline.
* The new OCI cache is incompatible with the old tile directory.
  Custom maps use a schema 2 catalog in YAML or JSON.
* Tile and location URLs are unchanged. In `/api/maps`,
  per-layer credits in `layer_info` replace `attribution`.

### Added

* The public Go package `mapstore` lets applications list
  and download maps and read tiles and GeoJSON from the CLI cache.
* Install and remove maps from the browser without restarting the server.
  Management is public by default and can be password-protected or disabled.
* The catalog grows from 42 to 48 maps with Nasdara, Channel,
  Chernarus 2035, Deer Isle Experimental, Siberia and Zagoria.
* New GeoJSON overlays include water sources, vehicles, wildlife and zones.
* Map authors can refresh sources from Xam and iZurvive
  and compare the catalog with local and published maps.

### Removed

* The standalone `cfg2json` converter.

[0.2.0]: https://github.com/WoozyMasta/dzmap/compare/v0.1.0...v0.2.0

## [0.1.0][] - 2025-12-07

### Added

* First public release

[0.1.0]: https://github.com/WoozyMasta/dzmap/tree/v0.1.0

<!--links-->
[Keep a Changelog]: https://keepachangelog.com/en/1.1.0/
[Semantic Versioning]: https://semver.org/spec/v2.0.0.html
