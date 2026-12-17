# DZMap

<!-- markdownlint-disable-next-line MD033 -->
<img src="logo.svg" alt="DZMap" align="right" width="300">

DZMap is a self-hosted map viewer and tile server for DayZ server admins.  
Paste coordinates from your server logs to find a location,
measure a route or mark out an event zone.
Use the same maps in [MetricZ][], Grafana dashboards
and your own admin tools through stable WebP tile and GeoJSON URLs.

* Switch between topographic maps and satellite imagery.
  Search for places and filter overlays such as
  water sources, vehicles and wildlife.
* Draw points, routes, circles and polygons.
  Save them in your browser or export them as JSON, CSV or DayZ coordinates.
* Pick from [48 maps](#map-catalog) and download only the layers you need.
  Each map is a separate OCI artifact.
  On restart, DZMap downloads only changed layers.
  Installed maps and the viewer work offline.

<!-- markdownlint-disable-next-line MD033 -->
<br clear="right"/>

![DZMap web viewer](screenshot.png)

## Download

Choose a binary from the [latest release][releases].

Arch/OS | macOS | Linux | Windows
------- | ----- | ----- | -------
**AMD64** | [darwin-amd64][] | [linux-amd64][] | [windows-amd64][]
**ARM64** | [darwin-arm64][] | [linux-arm64][] | [windows-arm64][]

<!-- markdownlint-disable-next-line MD033 -->
<details><summary>Download the latest release with curl in Bash</summary>

```shell
case "$(uname -s)" in
  Linux*) OS=linux;;
  Darwin*) OS=darwin;;
  MINGW*|MSYS*|CYGWIN*) OS=windows; EXT=.exe;;
  *) exit 1;;
esac
case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64;;
  aarch64|arm64) ARCH=arm64;;
  *) exit 1;;
esac
BIN="./dzmap$EXT"

curl -#SfLo "$BIN" \
  "https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-$OS-$ARCH$EXT"
chmod +x "$BIN"
"$BIN" -h && "$BIN" -v
```

</details>

## Quick start

### Binary

Start with Chernarus and Livonia without a config file.

```bash
./dzmap serve --addr 127.0.0.1 chernarusplus enoch
```

Open [127.0.0.1:8080][] once the maps finish downloading.
See the [CLI reference][cli] for commands, options and examples.

### Container

```bash
docker run --rm -p 127.0.0.1:8080:8080 \
  -v dzmap:/maps \
  -e DZMAP_MAPS=chernarusplus,enoch \
  ghcr.io/woozymasta/dzmap:latest
```

> [!IMPORTANT]
> Mount a writable volume at `/maps`
> to keep downloaded maps when the container is replaced.
> Without it, each new container downloads them again.
> Set `DZMAP_MAPS` to a comma-separated list of [map IDs](#map-catalog)
> or omit it and choose maps in [Manage maps][manage].

## Manage maps

Open [Manage maps][manage] to queue downloads
or remove maps without restarting the server.
To remove a map permanently,
also remove its ID from the startup command or `DZMAP_MAPS`.

> [!WARNING]
> Anyone who can reach the server can install and remove maps by default.  
> Before exposing it publicly,
> set both `DZMAP_MANAGE_USER` and `DZMAP_MANAGE_PASSWORD` and serve over HTTPS,
> or disable management with `DZMAP_NO_MANAGE=true`.
> The viewer remains public.

## Integrations

Use these paths with your server URL.
For XYZ tiles, choose `topographic` or `satellite` as the layer.

Resource | URL path
--- | ---
Installed maps and available layers | `/api/maps`
WebP tiles | `/maps/{name}/{layer}/{z}/{x}/{y}.webp`
GeoJSON datasets | `/maps/{name}/{dataset}.geojson`

Go applications can use [mapstore][]
to download maps and read tiles and GeoJSON
from the same cache as the CLI without running a server.

## Build and publish maps

Combine tiles from [Xam][] and [iZurvive][],
slice a local image into tiles or add your own GeoJSON datasets.
Define the layers in a YAML or JSON catalog,
then build locally and publish to your own OCI registry.

```bash
./dzmap build --config maps.yaml mymap
./dzmap push --registry registry.example.com/dayz/maps mymap
```

See the [example catalog][config] and the [CLI reference][cli].

## Map catalog

Use the map ID with `dzmap serve` or `DZMAP_MAPS`.
The `vanilla` shortcut selects Chernarus, Livonia, Sakhal and Nasdara.

Download sizes are approximate and include all available layers.
Run `dzmap ls` for current sizes and layer availability.

Map | ID | Area (km²) | Download (MiB)
--- | --- | ---: | ---:
Alteria | `alteria` | 67.1 | 49.4
Anastara | `anastara` | 104.9 | 20.0
Antoria | `antoria` | 419.4 | 28.2
Arsteinen | `arsteinen` | 235.9 | 29.7
Avalon | `avalon` | 419.4 | 12.5
Azalea | `azalea` | 419.4 | 17.4
Banov | `banov` | 235.9 | 57.4
Bitterroot | `bitterroot` | 151.0 | 61.9
Channel | `channel` | 419.4 | 40.3
Chernarus 2035 | `chernarus2035` | 419.4 | 36.3
Chernarus | `chernarusplus` | 235.9 | 72.9
Chiemsee | `chiemsee` | 104.9 | 42.9
Deadfall | `deadfall` | 104.9 | 33.1
Deer Isle | `deerisle` | 268.4 | 46.2
Deer Isle Experimental | `deerisleexp` | 268.4 | 46.5
Livonia | `enoch` | 163.8 | 65.1
Esseker | `esseker` | 163.8 | 31.0
Green County | `greencounty` | 104.9 | 54.1
Hashima | `hashima` | 26.2 | 13.0
Iztek | `iztek` | 67.1 | 27.5
Lux | `lux` | 235.9 | 20.6
Malvinas | `malvinas` | 151.0 | 4.0
Melkart | `melkart` | 419.4 | 6.4
Namalsk | `namalsk` | 163.8 | 29.0
Nasdara | `nasdara` | 268.4 | 80.0
NH Chernobyl | `nhchernobyl` | 419.4 | 31.0
Novikostok | `novikostok` | 235.9 | 19.6
Nukezzone | `nukezzone` | 235.9 | 30.6
Nyheim | `nyheim` | 235.9 | 18.8
Onforin | `onforin` | 604.0 | 28.2
PNW | `pnw` | 104.9 | 45.1
Pripyat | `pripyat` | 419.4 | 71.2
Raman | `raman` | 1073.7 | 29.1
Ros | `ros` | 419.4 | 16.5
Rostow | `rostow` | 205.5 | 83.4
Sahrani | `sahrani` | 419.4 | 18.2
Sakhal | `sakhal` | 235.9 | 49.5
Siberia | `siberia` | 197.3 | 22.9
Stuart Island | `stuartisland` | 26.2 | 9.4
Swans Island | `swansisland` | 4.2 | 2.0
Takistan Plus | `takistanplus` | 163.8 | 31.1
Utes | `utes` | 26.2 | 2.8
Valning | `valning` | 104.9 | 32.6
Varlind | `varlind` | 163.8 | 11.5
Vela | `vela` | 104.9 | 14.1
Vis Island | `visisland` | 419.4 | 20.2
Yiprit | `yiprit` | 419.4 | 37.6
Zagoria | `zagoria` | 235.9 | 66.6

## Third party

The viewer bundles [Leaflet][]
and uses map symbols from [Maki][] and [Temaki][] (CC0).

[MetricZ]: https://github.com/WoozyMasta/metricz
[releases]: https://github.com/WoozyMasta/dzmap/releases/latest
[darwin-arm64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-darwin-arm64 "MacOS arm64 file"
[darwin-amd64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-darwin-amd64 "MacOS amd64 file"
[linux-amd64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-linux-amd64 "Linux amd64 file"
[linux-arm64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-linux-arm64 "Linux arm64 file"
[windows-amd64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-windows-amd64.exe "Windows amd64 file"
[windows-arm64]: https://github.com/WoozyMasta/dzmap/releases/latest/download/dzmap-windows-arm64.exe "Windows arm64 file"
[127.0.0.1:8080]: http://127.0.0.1:8080/
[manage]: http://127.0.0.1:8080/manage/
[cli]: CLI.md
[mapstore]: https://pkg.go.dev/github.com/woozymasta/dzmap/mapstore
[Xam]: https://dayz.xam.nu
[iZurvive]: https://izurvive.com
[config]: config.yaml
[Leaflet]: https://leafletjs.com/
[Maki]: https://github.com/mapbox/maki
[Temaki]: https://github.com/rapideditor/temaki
